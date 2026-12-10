package problems

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/astr4liteEx/report/sdk"
)

func TestByteColumn(t *testing.T) {
	line := "héllo wörld"
	cases := []struct{ col, want int }{
		{1, 1},
		{2, 2},   // é starts at byte 2
		{3, 4},   // l after the two-byte é
		{8, 9},   // ö
		{9, 11},  // r after ö
		{12, 14}, // one past the end
		{13, 15},
	}
	for _, c := range cases {
		if got := ByteColumn(line, c.col); got != c.want {
			t.Errorf("ByteColumn(%q, %d) = %d, want %d", line, c.col, got, c.want)
		}
	}
}

func TestUTF16Column(t *testing.T) {
	line := "a😀b" // 😀 is two UTF-16 units and four bytes
	if got := UTF16Column(line, 4); got != 6 {
		t.Errorf("UTF16Column = %d, want 6 (b)", got)
	}
}

func TestOutRecordsAndText(t *testing.T) {
	var out, errOut bytes.Buffer
	o := New("report-lint", "lint", &out, &errOut)
	o.Add(sdk.Problem{Path: "findings/a.md", Line: 3, Column: 2, Rule: "lint/MD025", Level: sdk.Warning, Message: "two titles", Rev: "r1"})
	if code := o.Flush(); code != ExitOK {
		t.Fatalf("warnings only: exit %d, want 0", code)
	}
	want := `{"kind":"problem","path":"findings/a.md","line":3,"column":2,"rule":"lint/MD025","level":"warning","message":"two titles","command":"lint","rev":"r1","schema_version":1}` + "\n"
	if out.String() != want {
		t.Errorf("stdout\n got %s\nwant %s", out.String(), want)
	}
	if got := errOut.String(); got != "report-lint: findings/a.md:3:2: warning: two titles [lint/MD025]\n" {
		t.Errorf("stderr = %q", got)
	}
}

func TestExitCodes(t *testing.T) {
	warn := sdk.Problem{Path: "a", Rule: "x/y", Level: sdk.Warning, Message: "m"}
	errP := sdk.Problem{Path: "a", Rule: "x/y", Level: sdk.Error, Message: "m"}
	for _, c := range []struct {
		name   string
		strict bool
		ps     []sdk.Problem
		want   int
	}{
		{"none", false, nil, 0},
		{"warning", false, []sdk.Problem{warn}, 0},
		{"strict warning", true, []sdk.Problem{warn}, 1},
		{"error", false, []sdk.Problem{errP}, 1},
	} {
		o := New("x", "x", &bytes.Buffer{}, &bytes.Buffer{})
		o.Strict = c.strict
		for _, p := range c.ps {
			o.Add(p)
		}
		if got := o.Flush(); got != c.want {
			t.Errorf("%s: exit %d, want %d", c.name, got, c.want)
		}
	}
}

func TestPassKeepsCommand(t *testing.T) {
	var out bytes.Buffer
	o := New("report-lint", "lint", &out, &bytes.Buffer{})
	o.Pass(sdk.Problem{Path: "", Rule: "exists", Level: sdk.Error, Message: "no F-009", Command: "finding"})
	if !strings.Contains(out.String(), `"command":"finding"`) {
		t.Errorf("command changed: %s", out.String())
	}
}

func TestFail(t *testing.T) {
	var errOut bytes.Buffer
	o := New("report-spag", "spag", &bytes.Buffer{}, &errOut)
	if code := o.Fail("harper-cli not found; run report plugins-setup backends"); code != 3 {
		t.Errorf("Fail = %d", code)
	}
	if errOut.String() != "report-spag: harper-cli not found; run report plugins-setup backends\n" {
		t.Errorf("stderr = %q", errOut.String())
	}
}

// /dev/null is a character device but not a terminal: output sent there
// must stay records, so stderr still gets its lines.
func TestDevNullIsNotATerminal(t *testing.T) {
	f, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if IsTerminal(f) {
		t.Error("/dev/null taken for a terminal")
	}
}

// The terminal view is report's: level[rule] message, the place, the source
// line with a caret under the span, and totals.
func TestWriteDiagnostics(t *testing.T) {
	var b strings.Builder
	src := func(path string, n int) (string, bool) { return "The client recieved it.", path == "-" && n == 1 }
	WriteDiagnostics(Styled(&b), []sdk.Problem{
		{Path: "-", Line: 1, Column: 12, EndColumn: 19, Rule: "spell/SpellCheck", Level: sdk.Warning, Message: "Did you mean `received`?"},
		{Path: "log", Line: 2, Column: 3, Rule: "secrets/x", Level: sdk.Error, Message: "possible secret\x1b[31m"},
	}, src)
	want := "warning[spell/SpellCheck] Did you mean `received`?\n" +
		"  --> -:1:12\n" +
		"   |\n" +
		" 1 | The client recieved it.\n" +
		"   |            ^^^^^^^^\n\n" +
		"error[secrets/x] possible secret\\x1b[31m\n" +
		"  --> log:2:3\n\n" +
		"1 error, 1 warning\n"
	if b.String() != want {
		t.Errorf("got\n%s\nwant\n%s", b.String(), want)
	}
}
