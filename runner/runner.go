// Package runner is the one path from a check's documents to its problems:
// find the backend, compare its version with the pin, run the check, name
// the rules after the check, and report through problems. prosecheck's
// command and host plugins use it so their rule names, pin warnings and
// output cannot drift.
package runner

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/astr4liteEx/report/sdk"

	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/doc"
	"github.com/astr4liteEx/prosecheck/problems"
	"github.com/astr4liteEx/prosecheck/rules"
)

// Check names one check and its backend. The name is the rule surface
// (lint, spell, style, secrets); the backend is keyed in the versions file.
type Check struct {
	Name    string
	Backend string
}

// Call runs one check on documents. The check's options and any extra
// input (secrets' evidence) are closed over by the caller.
type Call func(context.Context, *backend.Backend, []*doc.Doc) ([]sdk.Problem, error)

// Run is one started check: the found backend and the pin warning, if any.
type Run struct {
	Check   Check
	Backend *backend.Backend
	// Warning is <check>/backendVersion when the found backend isn't the
	// pinned copy and its version differs or can't be read. Nil otherwise.
	Warning *sdk.Problem
}

// Begin finds the check's backend and checks its version against the pin.
// A mismatch is a warning problem on the Run and a line for people through
// notice; it never stops the check. A missing backend is an error.
func Begin(ctx context.Context, c Check, notice func(string, ...any)) (*Run, error) {
	b, err := backend.Find(c.Backend)
	if err != nil {
		return nil, err
	}
	r := &Run{Check: c, Backend: b}
	if m := b.VersionMismatch(ctx, VersionArg(c.Backend)); m != nil {
		if notice != nil {
			notice("%s", m.Error())
		}
		r.Warning = &sdk.Problem{
			Rule:    rules.Join(c.Name, "backendVersion"),
			Level:   sdk.Warning,
			Message: m.ProblemMessage(),
		}
	}
	return r, nil
}

// Name puts the check's name in front of every rule (lint/MD033), prepends
// the pin warning, and returns the problems to report. It is idempotent:
// a rule that already carries the surface is left alone.
func (r *Run) Name(ps []sdk.Problem) []sdk.Problem {
	out := make([]sdk.Problem, 0, len(ps)+1)
	if r.Warning != nil {
		out = append(out, *r.Warning)
	}
	for _, p := range ps {
		p.Rule = rules.Join(r.Check.Name, p.Rule)
		out = append(out, p)
	}
	return out
}

// Report adds the named problems to out and returns its exit code. The
// caller keeps any reading-error state and may raise the code further.
func (r *Run) Report(out *problems.Out, ps []sdk.Problem) int {
	for _, p := range r.Name(ps) {
		out.Add(p)
	}
	return out.Flush()
}

// Execute is Begin + Call + Name: the whole path for a library caller that
// has documents and a check function. It does not report; the caller can
// pass the result to Report or its own Out.
func Execute(ctx context.Context, c Check, docs []*doc.Doc, call Call, notice func(string, ...any)) ([]sdk.Problem, error) {
	r, err := Begin(ctx, c, notice)
	if err != nil {
		return nil, err
	}
	ps, err := call(ctx, r.Backend, docs)
	if err != nil {
		return nil, err
	}
	return r.Name(ps), nil
}

// VersionArg is the argument a backend's version command takes.
func VersionArg(name string) string {
	if name == "betterleaks" {
		return "version"
	}
	return "--version"
}

// DefaultMaxInput is the most input one run reads whole: 64 MiB. A larger
// file or stream is refused with TooLarge; nothing is truncated.
const DefaultMaxInput = 64 << 20

// TooLarge is input over the run's whole-input limit. Size is the actual
// size when it is known (a file), else 0.
type TooLarge struct {
	Name  string
	Size  int64
	Limit int64
}

func (e *TooLarge) Error() string {
	if e.Size > 0 {
		return fmt.Sprintf("%s is %s, over the %s input limit; raise limits.max_input or split the input", e.Name, size(e.Size), size(e.Limit))
	}
	return fmt.Sprintf("%s is over the %s input limit; raise limits.max_input or split the input", e.Name, size(e.Limit))
}

func size(n int64) string {
	if n >= 1<<20 && n%(1<<20) == 0 {
		return fmt.Sprintf("%d MiB", n>>20)
	}
	if n >= 1<<10 && n%(1<<10) == 0 {
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// Limit reads a run's input whole, up to a total. It never truncates: a
// source that would cross the limit is a TooLarge error.
type Limit struct {
	Total int64
	Used  int64
}

// NewLimit is a limit of total bytes.
func NewLimit(total int64) *Limit {
	if total <= 0 {
		total = DefaultMaxInput
	}
	return &Limit{Total: total}
}

// ReadAll reads rd whole, named name, under the limit.
func (l *Limit) ReadAll(rd io.Reader, name string) ([]byte, error) {
	remaining := l.Total - l.Used
	if remaining <= 0 {
		return nil, &TooLarge{Name: name, Limit: l.Total}
	}
	b, err := io.ReadAll(io.LimitReader(rd, remaining+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > remaining {
		return nil, &TooLarge{Name: name, Limit: l.Total, Size: l.Used + int64(len(b))}
	}
	l.Used += int64(len(b))
	return b, nil
}

// ReadFile reads a file whole under the limit, using its size when it is
// known to name the real overflow in the error.
func (l *Limit) ReadFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > l.Total-l.Used {
		return nil, &TooLarge{Name: path, Limit: l.Total, Size: l.Used + st.Size()}
	}
	return l.ReadAll(f, path)
}
