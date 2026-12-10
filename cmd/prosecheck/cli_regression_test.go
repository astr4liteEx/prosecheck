package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/astr4liteEx/prosecheck/internal/testenv"
)

// buildCLI exercises the actual executable, not its current command parser.
// These tests can therefore guard a change of CLI framework.
func buildCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "prosecheck")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build prosecheck: %v\n%s", err, out)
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
		t.Fatalf("prosecheck %v: %v", args, ctx.Err())
	}
	code := 0
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else {
			t.Fatalf("prosecheck %v: %v", args, err)
		}
	}
	return cliResult{code: code, stdout: out.String(), stderr: errOut.String()}
}

func TestCLIHelpHint(t *testing.T) {
	bin := buildCLI(t)
	r := runCLI(t, bin, "", "--help")
	if r.code != 0 || !strings.Contains(r.stdout, "prosecheck <check> --help") {
		t.Fatalf("help should point to prosecheck <check> --help: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	r = runCLI(t, bin, "", "lint", "--help")
	if r.code != 0 || !strings.Contains(r.stdout, "lint") {
		t.Fatalf("lint help is not available: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
}

// The checks and all must keep the stream contract when their command
// dispatch, record reader and problem writer move to shared packages.
func TestCLIRecordStreams(t *testing.T) {
	bin := buildCLI(t)
	cases := []struct {
		command  string
		backends []string
	}{
		{"lint", []string{"rumdl"}},
		{"spell", []string{"harper-cli"}},
		{"style", []string{"vale"}},
		{"secrets", []string{"betterleaks"}},
		{"all", []string{"rumdl", "harper-cli", "vale", "betterleaks"}},
	}
	const unknown = ` { "kind": "future-record", "nested": {"kept": [1,{"v":true}]} } `
	const upstream = `{"kind":"problem","path":"in.md","line":7,"level":"error","rule":"upstream","message":"previous failure","command":"other","extra":{"kept":true}}`
	const noKind = `{"future":{"extra":[1,2,3]}}`
	for _, tc := range cases {
		t.Run(tc.command, func(t *testing.T) {
			for _, backend := range tc.backends {
				testenv.Backend(t, backend)
			}
			t.Run("pass-through", func(t *testing.T) {
				// CRLF, blank lines, an error from upstream, an unknown kind,
				// and a final line without LF. Forward raw objects unchanged.
				input := unknown + "\r\n\r\n" + upstream + "\n" + noKind
				r := runCLI(t, bin, input, tc.command, "--input", "records")
				want := unknown + "\n" + upstream + "\n" + noKind + "\n"
				if r.code != 0 || r.stdout != want {
					t.Fatalf("upstream error must pass unchanged and not determine exit: exit %d\nstdout: %q\nstderr: %s", r.code, r.stdout, r.stderr)
				}
			})
			t.Run("malformed", func(t *testing.T) {
				// Keep reading after each bad line; report both with their
				// original line numbers, without dropping the good records.
				input := unknown + "\nnot json\n" + noKind + "\n[]\n"
				r := runCLI(t, bin, input, tc.command, "--input", "records")
				if r.code != 1 {
					t.Fatalf("malformed input: exit %d, want 1\nstdout: %s\nstderr: %s", r.code, r.stdout, r.stderr)
				}
				good := []string{}
				badLines := map[int]bool{}
				for line := range strings.Lines(r.stdout) {
					line = strings.TrimSuffix(line, "\n")
					if line == unknown || line == noKind {
						good = append(good, line)
						continue
					}
					var p struct {
						Kind    string `json:"kind"`
						Rule    string `json:"rule"`
						Level   string `json:"level"`
						Command string `json:"command"`
						Line    int    `json:"line"`
					}
					if err := json.Unmarshal([]byte(line), &p); err != nil {
						t.Fatalf("invalid output line %q: %v", line, err)
					}
					if p.Kind != "problem" || p.Rule != "input" || p.Level != "error" || p.Command != "prosecheck" || (p.Line != 2 && p.Line != 4) || badLines[p.Line] {
						t.Fatalf("unexpected input problem: %+v", p)
					}
					badLines[p.Line] = true
				}
				if len(good) != 2 || good[0] != unknown || good[1] != noKind || len(badLines) != 2 {
					t.Fatalf("lost or duplicated records: good %q, problems %v\nstdout: %s", good, badLines, r.stdout)
				}
				for _, line := range []int{2, 4} {
					if !strings.Contains(r.stderr, fmt.Sprintf("-:%d:", line)) {
						t.Errorf("no diagnostic for line %d: %s", line, r.stderr)
					}
				}
			})
		})
	}
}

// These options are consumed by different checkers and must survive the CLI
// conversion, including flags after operands and repeated value flags.
func TestCLIOptions(t *testing.T) {
	testenv.Backend(t, "rumdl")
	testenv.Backend(t, "harper-cli")
	bin := buildCLI(t)
	md := filepath.Join(t.TempDir(), "notes.md")
	if err := os.WriteFile(md, []byte("# Title\n\nSome text.\n\n\nMore <b>bold</b>.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := runCLI(t, bin, "", "lint", md, "--disable", "MD033", "--strict")
	if r.code != 1 || !strings.Contains(r.stdout, `"lint/MD012"`) || strings.Contains(r.stdout, `"lint/MD033"`) {
		t.Fatalf("lint flags after file: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}

	text := "The client recieved the pasword.\n"
	r = runCLI(t, bin, text, "spell", "--name", "notes.txt")
	if r.code != 0 || !strings.Contains(r.stdout, "recieved") || !strings.Contains(r.stdout, "pasword") || !strings.Contains(r.stdout, `"path":"notes.txt"`) {
		t.Fatalf("spell baseline: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	r = runCLI(t, bin, text, "spell", "--word=recieved", "--word", "pasword", "--name", "notes.txt")
	if r.code != 0 || strings.Contains(r.stdout, "recieved") || strings.Contains(r.stdout, "pasword") {
		t.Fatalf("repeatable spell flags: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
}

// Redaction must stay a plain-text operation, and neither normal nor dry-run
// diagnostics may leak the synthetic value after the framework switch.
func TestCLIRedaction(t *testing.T) {
	testenv.Backend(t, "betterleaks")
	bin := buildCLI(t)
	const key = "q7Rz2Xv9Lm4Tk8Wb3Np6Hd1Yc5Fj0Gs"
	input := "Acme at 10.0.0.5 logged api_key = \"" + key + "\".\n"
	for _, dry := range []bool{false, true} {
		args := []string{"redact", "--term", "Acme", "--host", "10.0.0.5"}
		if dry {
			args = append(args, "--dry-run")
		}
		r := runCLI(t, bin, input, args...)
		if strings.Contains(r.stdout+r.stderr, key) {
			t.Fatalf("dry-run %t: secret was printed", dry)
		}
		if r.code != 0 {
			t.Fatalf("dry-run %t: exit %d\n%s\n%s", dry, r.code, r.stdout, r.stderr)
		}
		if !dry {
			want := "[CLIENT] at ip-1 logged api_key = \"[REDACTED:generic-api-key]\".\n"
			if r.stdout != want {
				t.Fatalf("redacted text: got %q, want %q", r.stdout, want)
			}
		} else if !strings.Contains(r.stdout, `"redact/generic-api-key"`) {
			t.Fatalf("dry-run did not report the secret: %s", r.stdout)
		}
	}
}
