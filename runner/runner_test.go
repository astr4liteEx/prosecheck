package runner

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/astr4liteEx/report/sdk"

	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/problems"
	"github.com/astr4liteEx/prosecheck/rules"
)

// fake writes an executable named name into dir.
func fake(t *testing.T, dir, name, script string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestBeginPinWarning(t *testing.T) {
	dir := t.TempDir()
	p := fake(t, dir, "harper-cli", `[ "$1" = --version ] && { echo "harper-cli 9.9.9"; exit 0; }
printf '%s\n' '[{"file":"0.txt","lints":[]}]'`)
	t.Setenv(backend.EnvDir, dir)
	t.Setenv("PATH", "")
	var notice bytes.Buffer
	r, err := Begin(context.Background(), Check{Name: "spell", Backend: "harper-cli"}, func(format string, args ...any) {
		notice.WriteString(fmt.Sprintf(format, args...))
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Backend.Path != p || r.Warning == nil || r.Warning.Rule != "spell/backendVersion" || r.Warning.Level != sdk.Warning {
		t.Fatalf("run = %+v", r)
	}
	if !strings.Contains(r.Warning.Message, "9.9.9") || !strings.Contains(r.Warning.Message, p) || !strings.Contains(r.Warning.Message, "3.3.0") {
		t.Errorf("warning message = %q", r.Warning.Message)
	}
	if notice.String() != "harper-cli 9.9.9 found, tested with 3.3.0" {
		t.Errorf("notice = %q", notice.String())
	}
	if got := r.Name([]sdk.Problem{{Rule: "SpellCheck", Message: "x"}}); len(got) != 2 || got[1].Rule != "spell/SpellCheck" {
		t.Errorf("Name = %+v", got)
	}
	if !rules.Valid(r.Warning.Rule) || !rules.Valid("spell/SpellCheck") {
		t.Errorf("emitted rules are outside the grammar")
	}
}

func TestBeginPinnedNoWarning(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(backend.EnvDir, "")
	t.Setenv("XDG_DATA_HOME", dir)
	p := filepath.Join(dir, "prosecheck", "backends", "harper-cli-3.3.0", "harper-cli")
	fake(t, filepath.Dir(p), "harper-cli", `echo "harper-cli 3.3.0"`)
	r, err := Begin(context.Background(), Check{Name: "spell", Backend: "harper-cli"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if r.Backend.Path != p || !r.Backend.Pinned || r.Warning != nil {
		t.Errorf("pinned run = %+v", r)
	}
}

func TestBeginMissing(t *testing.T) {
	t.Setenv(backend.EnvDir, t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("PATH", "")
	if _, err := Begin(context.Background(), Check{Name: "spell", Backend: "harper-cli"}, nil); err == nil {
		t.Error("missing backend did not fail")
	}
}

func TestReport(t *testing.T) {
	var out, errOut bytes.Buffer
	o := problems.New("prosecheck", "prosecheck", &out, &errOut)
	r := &Run{Check: Check{Name: "lint"}, Warning: &sdk.Problem{Rule: "lint/backendVersion", Level: sdk.Warning, Message: "w"}}
	code := r.Report(o, []sdk.Problem{{Rule: "MD033", Level: sdk.Warning, Message: "m"}})
	if code != problems.ExitOK || !strings.Contains(out.String(), `"rule":"lint/backendVersion"`) || !strings.Contains(out.String(), `"rule":"lint/MD033"`) {
		t.Errorf("code %d\n%s%s", code, out.String(), errOut.String())
	}
	o = problems.New("prosecheck", "prosecheck", &out, &errOut)
	o.Strict = true
	code = r.Report(o, nil)
	if code != problems.ExitProblems {
		t.Errorf("strict warning exit = %d", code)
	}
}

func TestLimit(t *testing.T) {
	l := NewLimit(10)
	if b, err := l.ReadAll(strings.NewReader("12345"), "-"); err != nil || string(b) != "12345" {
		t.Fatalf("under: %q %v", b, err)
	}
	if _, err := l.ReadAll(strings.NewReader("123456"), "-"); err == nil {
		t.Fatal("over: no error")
	} else if e, ok := err.(*TooLarge); !ok || e.Limit != 10 {
		t.Errorf("over: %v", err)
	}
	l = NewLimit(10)
	path := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(path, []byte("12345678901"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := l.ReadFile(path); err == nil || !strings.Contains(err.Error(), "11 bytes") {
		t.Errorf("file over: %v", err)
	}
	if _, err := l.ReadFile(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("missing file")
	}
}
