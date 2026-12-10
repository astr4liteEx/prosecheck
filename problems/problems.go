// Package problems is how a check reports, the way report does: problem
// records (report's kind, which any tool may emit) on stdout unless it is a
// terminal; on stderr, one line each, or on a terminal the problems
// compiler-style with their source lines; and the exit code that follows
// from them. prosecheck and the report plugins built on it share it; each names
// itself in the stderr prefix.
package problems

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/astr4liteEx/report/sdk"

	"github.com/astr4liteEx/prosecheck/doc"
)

// The exit codes a check uses (report's protocol, which prosecheck follows).
const (
	ExitOK       = 0 // no errors (warnings alone don't fail, unless strict)
	ExitProblems = 1 // an error-level problem, or a warning under --strict
	ExitUsage    = 2 // a usage error, and only that
	ExitFailed   = 3 // the check couldn't run; the output says nothing about the report
)

// Out collects one run's problems. Each goes to stdout as a record as it
// comes, unless stdout is a terminal. On stderr each is one line as it
// comes, or, when stderr is a terminal, all of them compiler-style at
// Flush, sorted, with their source lines and totals.
type Out struct {
	prog, command  string
	stdout, stderr io.Writer
	records, diag  bool
	// Source gives a problem's source line for the terminal view; the
	// view leaves the line out without it.
	Source Source
	// Strict makes a warning fail the run too (--strict, strict: true). The
	// problems keep their levels.
	Strict bool

	seen   []sdk.Problem
	errors bool
	warns  bool
	err    error
}

// New starts the output of program prog (its stderr prefix: "prosecheck",
// "report-lint"), whose problems carry command (their command member).
func New(prog, command string, stdout, stderr io.Writer) *Out {
	return &Out{prog: prog, command: command, stdout: stdout, stderr: stderr, records: !IsTerminal(stdout), diag: IsTerminal(stderr)}
}

// Add reports a problem this program found: it sets Kind and Command.
func (o *Out) Add(p sdk.Problem) {
	p.Kind = sdk.KindProblem
	p.Command = o.command
	o.emit(p)
}

// Pass reports a problem another command found (report's exists, say),
// unchanged: a problem's command is never changed downstream.
func (o *Out) Pass(p sdk.Problem) {
	p.Kind = sdk.KindProblem
	o.emit(p)
}

// Seen counts a problem another command printed, which the caller has
// passed on itself (its record and stderr line): it counts toward the exit
// code and shows in the terminal view, and nothing else is written.
func (o *Out) Seen(p sdk.Problem) {
	o.level(p)
	if o.diag {
		o.seen = append(o.seen, p)
	}
}

// Diag reports whether problems show in the terminal view at Flush rather
// than as stderr lines.
func (o *Out) Diag() bool { return o.diag }

func (o *Out) level(p sdk.Problem) {
	switch p.Level {
	case sdk.Error:
		o.errors = true
	default:
		o.warns = true
	}
}

func (o *Out) emit(p sdk.Problem) {
	o.level(p)
	if o.records {
		if err := sdk.Emit(o.stdout, p); err != nil && o.err == nil {
			o.err = err
		}
	}
	if o.diag {
		o.seen = append(o.seen, p)
		return
	}
	fmt.Fprintln(o.stderr, Text(o.prog, p))
}

// Notice writes one line for people on stderr, prefixed with the program.
func (o *Out) Notice(format string, args ...any) {
	fmt.Fprintf(o.stderr, "%s: %s\n", o.prog, fmt.Sprintf(format, args...))
}

// Fail writes why the check couldn't run and returns ExitFailed, for
// `return out.Fail(...)`.
func (o *Out) Fail(format string, args ...any) int {
	o.Notice(format, args...)
	return ExitFailed
}

// Flush writes the terminal view, when stderr is a terminal, and returns
// the exit code: ExitProblems for an error (or a warning under Strict), else
// ExitOK. A failed write to stdout is ExitFailed.
func (o *Out) Flush() int {
	if o.diag && len(o.seen) > 0 {
		slices.SortStableFunc(o.seen, Compare)
		WriteDiagnostics(Styled(o.stderr), o.seen, o.Source)
		o.seen = nil
	}
	if o.err != nil {
		fmt.Fprintf(o.stderr, "%s: writing output: %v\n", o.prog, o.err)
		return ExitFailed
	}
	if o.errors || (o.Strict && o.warns) {
		return ExitProblems
	}
	return ExitOK
}

// Records reports whether stdout gets records: it isn't a terminal. A
// check passes its input records through only then, as report does.
func (o *Out) Records() bool { return o.records }

// JSON makes records go to stdout even when it is a terminal, as --json
// asks.
func (o *Out) JSON() { o.records = true }

// Compare orders problems by path, line, column and rule.
func Compare(a, b sdk.Problem) int {
	return cmp.Or(
		cmp.Compare(a.Path, b.Path),
		cmp.Compare(a.Line, b.Line),
		cmp.Compare(a.Column, b.Column),
		cmp.Compare(a.Rule, b.Rule),
		cmp.Compare(a.Message, b.Message),
	)
}

// Where is path[:line[:column]].
func Where(p sdk.Problem) string {
	var b strings.Builder
	b.WriteString(p.Path)
	if p.Line > 0 {
		fmt.Fprintf(&b, ":%d", p.Line)
		if p.Column > 0 {
			fmt.Fprintf(&b, ":%d", p.Column)
		}
	}
	return b.String()
}

// Text is a problem as one stderr line, in the protocol's form:
// <prog>: <path>:<line>:<column>: [warning: ]<message> [<rule>].
func Text(prog string, p sdk.Problem) string {
	level := ""
	if p.Level != sdk.Error {
		level = "warning: "
	}
	if p.Path == "" {
		// A problem about no file, such as a checker that failed.
		return fmt.Sprintf("%s: %s%s [%s]", prog, level, p.Message, p.Rule)
	}
	return fmt.Sprintf("%s: %s: %s%s [%s]", prog, Where(p), level, p.Message, p.Rule)
}

// ByteColumn turns a 1-based column counted in code points into the 1-based
// byte column report uses; see doc.ByteColumn.
func ByteColumn(line string, col int) int { return doc.ByteColumn(line, col) }

// UTF16Column turns a 1-based column counted in UTF-16 code units (some
// JavaScript and LSP tools) into a 1-based byte column.
func UTF16Column(line string, col int) int {
	if col <= 1 {
		return col
	}
	b, n := 0, 1
	for b < len(line) && n < col {
		r, size := utf8.DecodeRuneInString(line[b:])
		b += size
		n++
		if r >= 0x10000 {
			n++
		}
	}
	return b + 1 + (col - n)
}
