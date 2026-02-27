package files

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

var (
	ErrInvalidPath    = errors.New("invalid path")
	ErrPathNotAllowed = errors.New("path not allowed")
	ErrFileNotFound   = errors.New("file not found")
	ErrNotRegularFile = errors.New("not a regular file")
	ErrFileTooLarge   = errors.New("file too large")
	ErrBinaryFile     = errors.New("binary file not supported")
)

type ReadResult struct {
	Path      string
	Content   string
	SizeBytes int64
	SHA256    string
	MTime     time.Time
	Mode      fs.FileMode
}

type WriteResult struct {
	Path      string
	Created   bool
	SizeBytes int64
	SHA256    string
	MTime     time.Time
	Mode      fs.FileMode
}

type Service struct {
	allowedRoots []string
	maxFileSize  int64
}

func NewService(allowedRoots []string, maxFileSize int64) (*Service, error) {
	if maxFileSize <= 0 {
		return nil, fmt.Errorf("max file size must be > 0")
	}
	if len(allowedRoots) == 0 {
		return nil, fmt.Errorf("allowed roots must not be empty")
	}

	roots := make([]string, 0, len(allowedRoots))
	for _, raw := range allowedRoots {
		root := strings.TrimSpace(raw)
		if root == "" {
			return nil, fmt.Errorf("allowed root must not be empty")
		}
		if !filepath.IsAbs(root) {
			return nil, fmt.Errorf("allowed root %q must be absolute", root)
		}
		cleanRoot := filepath.Clean(root)
		resolvedRoot, err := maybeEvalSymlinks(cleanRoot)
		if err != nil {
			return nil, fmt.Errorf("resolve root %q: %w", root, err)
		}
		roots = append(roots, resolvedRoot)
	}

	return &Service{
		allowedRoots: uniq(roots),
		maxFileSize:  maxFileSize,
	}, nil
}

func (s *Service) ReadText(path string) (ReadResult, error) {
	resolved, info, err := s.resolveExisting(path)
	if err != nil {
		return ReadResult{}, err
	}
	if info.Size() > s.maxFileSize {
		return ReadResult{}, ErrFileTooLarge
	}

	b, err := os.ReadFile(resolved)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ReadResult{}, ErrFileNotFound
		}
		return ReadResult{}, err
	}
	if int64(len(b)) > s.maxFileSize {
		return ReadResult{}, ErrFileTooLarge
	}
	if !utf8.Valid(b) {
		return ReadResult{}, ErrBinaryFile
	}

	sum := sha256.Sum256(b)
	return ReadResult{
		Path:      resolved,
		Content:   string(b),
		SizeBytes: int64(len(b)),
		SHA256:    hex.EncodeToString(sum[:]),
		MTime:     info.ModTime().UTC(),
		Mode:      info.Mode().Perm(),
	}, nil
}

func (s *Service) WriteText(path string, content string) (WriteResult, error) {
	b := []byte(content)
	if int64(len(b)) > s.maxFileSize {
		return WriteResult{}, ErrFileTooLarge
	}

	targetPath, info, created, err := s.resolveWriteTarget(path)
	if err != nil {
		return WriteResult{}, err
	}

	targetMode := defaultFileModeFromParent(filepath.Dir(targetPath))
	if !created {
		targetMode = info.Mode().Perm()
	}

	tmp, err := os.CreateTemp(filepath.Dir(targetPath), ".dev-agent-*")
	if err != nil {
		return WriteResult{}, err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	if err := tmp.Chmod(targetMode); err != nil {
		return WriteResult{}, err
	}
	if _, err := tmp.Write(b); err != nil {
		return WriteResult{}, err
	}
	if err := tmp.Sync(); err != nil {
		return WriteResult{}, err
	}
	if err := tmp.Close(); err != nil {
		return WriteResult{}, err
	}
	if err := os.Rename(tmpPath, targetPath); err != nil {
		return WriteResult{}, err
	}

	writtenInfo, err := os.Stat(targetPath)
	if err != nil {
		return WriteResult{}, err
	}
	sum := sha256.Sum256(b)
	return WriteResult{
		Path:      targetPath,
		Created:   created,
		SizeBytes: int64(len(b)),
		SHA256:    hex.EncodeToString(sum[:]),
		MTime:     writtenInfo.ModTime().UTC(),
		Mode:      writtenInfo.Mode().Perm(),
	}, nil
}

func (s *Service) resolveExisting(path string) (string, fs.FileInfo, error) {
	cleanPath, err := normalizePath(path)
	if err != nil {
		return "", nil, err
	}
	resolvedPath, err := filepath.EvalSymlinks(cleanPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, ErrFileNotFound
		}
		return "", nil, err
	}
	if !s.isAllowed(resolvedPath) {
		return "", nil, ErrPathNotAllowed
	}
	info, err := os.Stat(resolvedPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, ErrFileNotFound
		}
		return "", nil, err
	}
	if !info.Mode().IsRegular() {
		return "", nil, ErrNotRegularFile
	}
	return resolvedPath, info, nil
}

func (s *Service) resolveWriteTarget(path string) (targetPath string, info fs.FileInfo, created bool, err error) {
	cleanPath, err := normalizePath(path)
	if err != nil {
		return "", nil, false, err
	}

	resolvedPath, evalErr := filepath.EvalSymlinks(cleanPath)
	if evalErr == nil {
		if !s.isAllowed(resolvedPath) {
			return "", nil, false, ErrPathNotAllowed
		}
		stat, statErr := os.Stat(resolvedPath)
		if statErr != nil {
			if errors.Is(statErr, os.ErrNotExist) {
				return "", nil, false, ErrFileNotFound
			}
			return "", nil, false, statErr
		}
		if !stat.Mode().IsRegular() {
			return "", nil, false, ErrNotRegularFile
		}
		return resolvedPath, stat, false, nil
	}
	if !errors.Is(evalErr, os.ErrNotExist) {
		return "", nil, false, evalErr
	}

	resolvedParent, err := filepath.EvalSymlinks(filepath.Dir(cleanPath))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, false, ErrFileNotFound
		}
		return "", nil, false, err
	}
	parentInfo, err := os.Stat(resolvedParent)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", nil, false, ErrFileNotFound
		}
		return "", nil, false, err
	}
	if !parentInfo.IsDir() {
		return "", nil, false, ErrInvalidPath
	}

	targetPath = filepath.Join(resolvedParent, filepath.Base(cleanPath))
	if !s.isAllowed(targetPath) {
		return "", nil, false, ErrPathNotAllowed
	}
	return targetPath, nil, true, nil
}

func normalizePath(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", ErrInvalidPath
	}
	if !filepath.IsAbs(path) {
		return "", ErrInvalidPath
	}
	cleanPath := filepath.Clean(path)
	if cleanPath == "/" {
		return "", ErrInvalidPath
	}
	return cleanPath, nil
}

func (s *Service) isAllowed(path string) bool {
	cleanPath := filepath.Clean(path)
	for _, root := range s.allowedRoots {
		if isWithinRoot(cleanPath, root) {
			return true
		}
	}
	return false
}

func isWithinRoot(path string, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != "..")
}

func maybeEvalSymlinks(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err == nil {
		return resolved, nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return path, nil
	}
	return "", err
}

func defaultFileModeFromParent(parentDir string) fs.FileMode {
	info, err := os.Stat(parentDir)
	if err != nil {
		return 0o644
	}
	mode := info.Mode().Perm() & 0o666
	if mode == 0 {
		return 0o644
	}
	return mode
}

func uniq(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, item := range items {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}
