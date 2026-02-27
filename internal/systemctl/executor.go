package systemctl

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

type Result struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

type Executor interface {
	Run(ctx context.Context, name string, args ...string) (Result, error)
}

type CommandExecutor struct{}

func (CommandExecutor) Run(ctx context.Context, name string, args ...string) (Result, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	stdout, err := cmd.Output()
	res := Result{Stdout: string(stdout)}
	if err == nil {
		res.ExitCode = 0
		return res, nil
	}

	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.ExitCode = exitErr.ExitCode()
		res.Stderr = string(exitErr.Stderr)
		return res, err
	}

	if stderr := extractStderr(err); stderr != "" {
		res.Stderr = stderr
	}
	res.ExitCode = -1
	return res, err
}

func extractStderr(err error) string {
	type stderrCarrier interface {
		Stderr() []byte
	}
	if c, ok := err.(stderrCarrier); ok {
		return string(c.Stderr())
	}
	return ""
}

var ErrUnitNotFound = errors.New("unit not found")

type Client struct {
	executor Executor
}

func NewClient(executor Executor) *Client {
	return &Client{executor: executor}
}

func (c *Client) ExecuteAction(ctx context.Context, action string, unit string) (Result, error) {
	return c.executor.Run(ctx, "systemctl", action, unit)
}

func (c *Client) Status(ctx context.Context, unit string) (UnitStatus, error) {
	res, err := c.executor.Run(
		ctx,
		"systemctl",
		"show",
		unit,
		"--no-page",
		"--property",
		"Id,LoadState,ActiveState,SubState,UnitFileState,Description",
	)
	if err != nil {
		if isUnitNotFound(res.Stderr) {
			return UnitStatus{}, ErrUnitNotFound
		}
		return UnitStatus{}, fmt.Errorf("systemctl show failed: %w", err)
	}

	status, parseErr := ParseShowOutput(res.Stdout)
	if parseErr != nil {
		return UnitStatus{}, fmt.Errorf("parse systemctl show output: %w", parseErr)
	}
	if status.ID == "" {
		status.ID = unit
	}
	return status, nil
}

func isUnitNotFound(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "could not be found") || strings.Contains(lower, "not found")
}
