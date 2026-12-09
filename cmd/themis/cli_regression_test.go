package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// buildCLI exercises the actual executable, not its current command parser.
// These tests can therefore guard a change of CLI framework.
func buildCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "themis")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build themis: %v\n%s", err, out)
	}
	return bin
}

type cliResult struct {
	code           int
	stdout, stderr string
}

func runCLI(t *testing.T, bin, input string, args ...string) cliResult {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+t.TempDir())
	cmd.Stdin = strings.NewReader(input)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("themis %v: %v", args, ctx.Err())
	}
	code := 0
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else {
			t.Fatalf("themis %v: %v", args, err)
		}
	}
	return cliResult{code: code, stdout: out.String(), stderr: errOut.String()}
}

func TestCLIHelpHint(t *testing.T) {
	bin := buildCLI(t)
	r := runCLI(t, bin, "", "--help")
	if r.code != 0 || !strings.Contains(r.stdout, "themis <check> --help") {
		t.Fatalf("help should point to themis <check> --help: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	r = runCLI(t, bin, "", "lint", "--help")
	if r.code != 0 || !strings.Contains(r.stdout, "lint") {
		t.Fatalf("lint help is not available: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
}
