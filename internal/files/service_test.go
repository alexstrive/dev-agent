package files_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"dev-agent/internal/files"
)

func TestReadWriteText(t *testing.T) {
	dir := t.TempDir()
	svc, err := files.NewService([]string{dir}, 1024*1024)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	target := filepath.Join(dir, "app.conf")
	write, err := svc.WriteText(target, "hello")
	if err != nil {
		t.Fatalf("write text: %v", err)
	}
	if !write.Created {
		t.Fatalf("expected created=true for new file")
	}

	read, err := svc.ReadText(target)
	if err != nil {
		t.Fatalf("read text: %v", err)
	}
	if read.Content != "hello" {
		t.Fatalf("unexpected content: %q", read.Content)
	}
	if read.SizeBytes != 5 {
		t.Fatalf("unexpected size: %d", read.SizeBytes)
	}
}

func TestRejectOutsideAllowedRoot(t *testing.T) {
	allowed := t.TempDir()
	outside := t.TempDir()
	svc, err := files.NewService([]string{allowed}, 1024)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	target := filepath.Join(outside, "bad.txt")
	if _, err := svc.WriteText(target, "x"); !errors.Is(err, files.ErrPathNotAllowed) {
		t.Fatalf("expected ErrPathNotAllowed, got %v", err)
	}
}

func TestRejectBinaryRead(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "bin.dat")
	if err := os.WriteFile(target, []byte{0xff, 0xfe, 0xfd}, 0o644); err != nil {
		t.Fatalf("write fixture: %v", err)
	}

	svc, err := files.NewService([]string{dir}, 1024)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	if _, err := svc.ReadText(target); !errors.Is(err, files.ErrBinaryFile) {
		t.Fatalf("expected ErrBinaryFile, got %v", err)
	}
}

func TestRejectSymlinkEscape(t *testing.T) {
	allowed := t.TempDir()
	outside := t.TempDir()
	outsideTarget := filepath.Join(outside, "target.txt")
	if err := os.WriteFile(outsideTarget, []byte("x"), 0o644); err != nil {
		t.Fatalf("write outside fixture: %v", err)
	}

	linkPath := filepath.Join(allowed, "link.txt")
	if err := os.Symlink(outsideTarget, linkPath); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	svc, err := files.NewService([]string{allowed}, 1024)
	if err != nil {
		t.Fatalf("new service: %v", err)
	}

	if _, err := svc.ReadText(linkPath); !errors.Is(err, files.ErrPathNotAllowed) {
		t.Fatalf("expected ErrPathNotAllowed, got %v", err)
	}
}
