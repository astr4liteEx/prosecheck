// Package backend finds a wrapped tool (a backend),
// checks its version against the versions file, and runs it isolated: a
// throwaway HOME, XDG_* and working folder, and an environment with nothing
// but what the run needs, so no setting the user, the report or the
// environment holds can change what it reports.
package backend

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/astr4liteEx/prosecheck"
)

// Timeout is how long one backend call may run unless the caller says
// otherwise; past it, the check couldn't run (exit 3).
const Timeout = 120 * time.Second

// SetupCommand is what a user runs to fetch the pinned backends. A program
// that embeds prosecheck (report's plugins) may point it at its own setup.
var SetupCommand = "prosecheck setup"

// EnvDir names a folder of backends to use before any other, for tests and
// sandboxes.
const EnvDir = "PROSECHECK_BACKENDS"

// Backend is a backend found on this machine.
type Backend struct {
	Name    string // its executable's name, as the versions file keys it
	Version string // the pinned version
	Path    string // the executable found
	// Pinned is true when Path is in the tool's own backends folder,
	// which holds only the pinned version.
	Pinned bool
}

// Missing is a backend that isn't installed: exit 3 with its message.
type Missing struct{ Name string }

func (e *Missing) Error() string {
	return fmt.Sprintf("%s not found; run %s", e.Name, SetupCommand)
}

// TimedOut is a backend call that ran past its time and was stopped.
type TimedOut struct {
	Name  string
	After time.Duration
}

func (e *TimedOut) Error() string {
	return fmt.Sprintf("%s took longer than %s and was stopped", e.Name, e.After)
}

// Crashed is a backend that died on a signal or couldn't be started.
type Crashed struct {
	Name   string
	Err    error
	Stderr string
}

func (e *Crashed) Unwrap() error { return e.Err }

func (e *Crashed) Error() string {
	msg := fmt.Sprintf("%s failed: %v", e.Name, e.Err)
	if l := firstLine(e.Stderr); l != "" {
		msg += ": " + l
	}
	return msg
}

// Find looks for the backend name pinned in the versions file.
func Find(name string) (*Backend, error) {
	pin, ok := prosecheck.Pins().Backends[name]
	if !ok {
		return nil, fmt.Errorf("backend %s isn't pinned in the versions file", name)
	}
	return Lookup(name, pin.Version)
}

// Lookup looks for backend name at version, in order:
// $PROSECHECK_BACKENDS/<name>, then the tool's backends folder
// (<data>/prosecheck/backends/<name>-<version>/<name>, where data is
// $XDG_DATA_HOME or ~/.local/share), then PATH.
func Lookup(name, version string) (*Backend, error) {
	b := &Backend{Name: name, Version: version}
	if dir := os.Getenv(EnvDir); dir != "" {
		if p := filepath.Join(dir, name); isExecutable(p) {
			b.Path = p
			return b, nil
		}
	}
	if DataDir() != "" {
		if p := PrivatePath(name, version); isExecutable(p) {
			b.Path, b.Pinned = p, true
			return b, nil
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		b.Path = p
		return b, nil
	}
	return nil, &Missing{Name: name}
}

// DataDir is $XDG_DATA_HOME, else ~/.local/share, or "" with neither.
func DataDir() string {
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		return d
	}
	if h, err := os.UserHomeDir(); err == nil {
		return filepath.Join(h, ".local", "share")
	}
	return ""
}

func isExecutable(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular() && st.Mode()&0o111 != 0
}

var versionRE = regexp.MustCompile(`\d+\.\d+(\.\d+)?`)

// Mismatch is a backend found outside the pinned copy whose version differs
// from the pin, or whose version can't be read. It never stops a check by
// itself: callers turn it into a warning problem, and strict mode can fail
// on that warning.
type Mismatch struct {
	Name   string // executable name, as the versions file keys it
	Path   string // where the executable was found
	Pinned string // the version in the versions file
	Found  string // the version it printed, empty when unknown
	Err    error  // why the version couldn't be read, if it couldn't
}

// Error is the warning for people; ProblemMessage adds the executable's
// path for the machine-readable warning.
func (e *Mismatch) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: couldn't read its version (%v), tested with %s", e.Name, e.Err, e.Pinned)
	}
	if e.Found == "" {
		return fmt.Sprintf("%s: couldn't read its version, tested with %s", e.Name, e.Pinned)
	}
	return fmt.Sprintf("%s %s found, tested with %s", e.Name, e.Found, e.Pinned)
}

// ProblemMessage is the warning problem's message: the actual path and
// version, so a result can be reproduced and a gate can see what ran.
func (e *Mismatch) ProblemMessage() string {
	if e.Err != nil {
		return fmt.Sprintf("%s from %s: couldn't read its version (%v), tested with %s", e.Name, e.Path, e.Err, e.Pinned)
	}
	if e.Found == "" {
		return fmt.Sprintf("%s from %s: couldn't read its version, tested with %s", e.Name, e.Path, e.Pinned)
	}
	return fmt.Sprintf("%s %s from %s, tested with %s", e.Name, e.Found, e.Path, e.Pinned)
}

// FoundVersion runs the backend with args (such as --version) and returns
// the first version number it prints. It runs even for the pinned copy, so
// `prosecheck version` can report what is installed.
func (b *Backend) FoundVersion(ctx context.Context, args ...string) (string, error) {
	res, err := b.Run(ctx, Opts{Args: args, Timeout: 10 * time.Second})
	if err != nil {
		return "", err
	}
	found := versionRE.FindString(string(res.Stdout) + " " + string(res.Stderr))
	if found == "" {
		return "", fmt.Errorf("%s printed no version number", b.Name)
	}
	return found, nil
}

// VersionMismatch compares the found backend with the pin. It returns nil
// when the backend is the pinned copy or its version matches. A mismatch
// never stops a check.
func (b *Backend) VersionMismatch(ctx context.Context, args ...string) *Mismatch {
	if b.Pinned {
		return nil
	}
	found, err := b.FoundVersion(ctx, args...)
	if err != nil {
		return &Mismatch{Name: b.Name, Path: b.Path, Pinned: b.Version, Err: err}
	}
	if found == strings.TrimPrefix(b.Version, "v") {
		return nil
	}
	return &Mismatch{Name: b.Name, Path: b.Path, Pinned: b.Version, Found: found}
}

// CheckVersion returns the warning for people, or "" when the version
// matches or the backend is the pinned copy. It keeps the original string
// API for callers that only print the warning; VersionMismatch carries the
// actual path and version.
func (b *Backend) CheckVersion(ctx context.Context, args ...string) string {
	if m := b.VersionMismatch(ctx, args...); m != nil {
		return m.Error()
	}
	return ""
}

// Opts is one backend call.
type Opts struct {
	Args  []string
	Stdin io.Reader
	// Env adds NAME=value entries to the scrubbed environment.
	Env []string
	// Stage, when set, is called with the working folder before the
	// backend starts, to write the config, word list or staged files the
	// call passes explicitly. Run returns its error unchanged.
	Stage func(dir string) error
	// Timeout overrides the package Timeout.
	Timeout time.Duration
}

// Result is how a backend call ended. A non-zero Code is not an error:
// most backends exit 1 when they find something.
type Result struct {
	Stdout, Stderr []byte
	Code           int
}

// Run calls the backend isolated: in a fresh working folder, with a
// throwaway HOME and XDG_* folders, TMPDIR inside it, and an environment
// holding only PATH, LANG, NO_COLOR and opts.Env. Everything is removed
// afterwards. A signal, a start failure or the timeout is an error; any
// exit code is a Result.
func (b *Backend) Run(ctx context.Context, opts Opts) (Result, error) {
	tmp, err := os.MkdirTemp("", "prosecheck-"+b.Name+"-")
	if err != nil {
		return Result{}, &Crashed{Name: b.Name, Err: err}
	}
	defer os.RemoveAll(tmp)
	dirs := map[string]string{
		"HOME":            filepath.Join(tmp, "home"),
		"XDG_CONFIG_HOME": filepath.Join(tmp, "home", ".config"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "home", ".cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "home", ".local", "share"),
		"XDG_STATE_HOME":  filepath.Join(tmp, "home", ".local", "state"),
		"TMPDIR":          filepath.Join(tmp, "tmp"),
	}
	work := filepath.Join(tmp, "work")
	env := []string{"PATH=" + os.Getenv("PATH"), "LANG=C.UTF-8", "LC_ALL=C.UTF-8", "NO_COLOR=1"}
	for k, d := range dirs {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return Result{}, &Crashed{Name: b.Name, Err: err}
		}
		env = append(env, k+"="+d)
	}
	if err := os.MkdirAll(work, 0o700); err != nil {
		return Result{}, &Crashed{Name: b.Name, Err: err}
	}
	if opts.Stage != nil {
		if err := opts.Stage(work); err != nil {
			return Result{}, err // the caller's own error, as it gave it
		}
	}
	timeout := cmp(opts.Timeout, Timeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, b.Path, opts.Args...)
	cmd.Dir, cmd.Env, cmd.Stdin = work, append(env, opts.Env...), opts.Stdin
	cmd.WaitDelay = 2 * time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	res := Result{Stdout: out.Bytes(), Stderr: errOut.Bytes()}
	if ctx.Err() == context.DeadlineExceeded {
		return res, &TimedOut{Name: b.Name, After: timeout}
	}
	if err != nil {
		if ee, ok := errors.AsType[*exec.ExitError](err); ok && ee.Exited() {
			res.Code = ee.ExitCode()
			return res, nil
		}
		return res, &Crashed{Name: b.Name, Err: err, Stderr: errOut.String()}
	}
	return res, nil
}

func cmp(d, fallback time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return fallback
}

func firstLine(s string) string {
	for l := range strings.Lines(s) {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}
