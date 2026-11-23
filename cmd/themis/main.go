// Command themis reviews writing before it goes out: Markdown lint,
// spelling and grammar, house style, and secrets, each by a pinned offline
// backend. It reads plain text, Markdown, or rpt records, and writes
// problem records (on a terminal, compiler-style problems, as rpt shows
// them):
//
//	themis lint|spell|style|secrets|all [<file>...] [flags]
//	themis setup
//	themis version [--json]
//
// See README.md.
package main

import (
	"context"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	root "github.com/astr4liteEx/themis"
	"github.com/astr4liteEx/themis/backend"
	"github.com/astr4liteEx/themis/lint"
	"github.com/astr4liteEx/themis/problems"
	"github.com/astr4liteEx/themis/secrets"
	"github.com/astr4liteEx/themis/spell"
	"github.com/astr4liteEx/themis/style"
)

const prog = "themis"

// describe is a command's --describe answer (the chainable-tools form,
// which rpt reads too).
type describe struct {
	Summary string   `json:"summary"`
	Usage   string   `json:"usage"`
	Version string   `json:"version"`
	Input   string   `json:"input,omitzero"`
	Output  string   `json:"output,omitzero"`
	Roles   []string `json:"roles,omitzero"`
}

// check is one checking subcommand.
type check struct {
	name, summary, usage string
	flags                []flagSpec // its own, besides the common ones
	run                  func(ctx context.Context, r *runner) int
	backend              string
	check                checkFunc
	evidence             bool // it reads text evidence (secrets)
}

// cmds are the checks, in the order themis all reports them.
var cmds = []check{
	{name: "lint", summary: "Lint Markdown with rumdl", usage: "themis lint [<file>...] [--diff] " + commonUsage, flags: lintFlags, run: runLint, backend: lint.Backend, check: checkLint},
	{name: "spell", summary: "Check spelling and grammar with Harper", usage: "themis spell [<file>...] [--dialect gb|us|au|ca|in] [--word <w>]... [--words <file>]... " + commonUsage, flags: spellFlags, run: runCheck, backend: spell.Backend, check: checkSpell},
	{name: "style", summary: "Check wording and house style with Vale", usage: "themis style [<file>...] [--style <name>]... [--all] " + commonUsage, flags: styleFlags, run: runCheck, backend: style.Backend, check: checkStyle},
	{name: "secrets", summary: "Find secrets with betterleaks", usage: "themis secrets [<file>...] [--hash] [--no-evidence] " + commonUsage, flags: secretsFlags, run: runSecrets, backend: secrets.Backend, check: checkSecrets, evidence: true},
}

// allCmd runs every check at once. It isn't in cmds, which are what it runs.
var allCmd = check{
	name: "all", summary: "Run every check: lint, spell, style and secrets",
	usage: "themis all [<file>...] [--only <check>,...] [--skip <check>,...] [--dialect gb|us|au|ca|in] [--word <w>]... [--words <file>]... [--style <name>]... [--no-evidence] " + commonUsage,
	flags: allFlags, run: runAll, evidence: true,
}

const commonUsage = "[--input auto|text|markdown|records] [--name <path>] [--config <file>] [--disable <rule>]... [--enable <rule>]... [--strict]"

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		usage(stderr)
		return problems.ExitUsage
	}
	switch args[0] {
	case "--describe":
		return printJSON(stdout, describe{Summary: "Check writing before it goes out: lint, spelling, style and secrets", Usage: "themis <check> [<file>...]", Version: root.Version()})
	case "help", "--help", "-h":
		usage(stdout)
		return problems.ExitOK
	case "version", "--version":
		return version(stdout, args[1:])
	case "setup":
		if len(args) > 1 {
			fmt.Fprintf(stderr, "%s: setup takes no arguments\n", prog)
			return problems.ExitUsage
		}
		return setup(ctx, &http.Client{Timeout: 5 * time.Minute}, root.Pins(), stdout, stderr)
	}
	all := append(slices.Clone(cmds), allCmd, redactCmd)
	i := slices.IndexFunc(all, func(c check) bool { return c.name == args[0] })
	if i < 0 {
		fmt.Fprintf(stderr, "%s: unknown command %q\n", prog, args[0])
		usage(stderr)
		return problems.ExitUsage
	}
	c := all[i]
	if len(args) == 2 && args[1] == "--describe" {
		d := describe{Summary: c.summary, Usage: c.usage, Version: root.Version(), Input: "records", Output: "records", Roles: []string{"checker"}}
		if c.name == redactCmd.name {
			d = describe{Summary: c.summary, Usage: c.usage, Version: root.Version(), Input: "text", Output: "text"}
		}
		if c.name == allCmd.name {
			// No checker role: a tool running every checker (rpt-tui's c)
			// would otherwise run each check twice.
			d.Roles = nil
		}
		return printJSON(stdout, d)
	}
	if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
		fmt.Fprintf(stdout, "%s\nusage: %s\n", c.summary, c.usage)
		return problems.ExitOK
	}
	r, err := newRunner(c, args[1:], stdin, stdout, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\nusage: %s\n", prog, err, c.usage)
		return problems.ExitUsage
	}
	return c.run(ctx, r)
}

func usage(w io.Writer) {
	fmt.Fprintf(w, "themis %s: check writing before it goes out\n\nusage:\n", root.Version())
	for _, c := range append(slices.Clone(cmds), allCmd, redactCmd) {
		fmt.Fprintf(w, "  %-8s %s\n", c.name, c.summary)
	}
	fmt.Fprintf(w, "  %-8s %s\n  %-8s %s\n\n", "setup", "Download the pinned backends", "version", "Print the version and the pinned backends")
	fmt.Fprintf(w, "Each check reads the files given, else stdin, and writes problem records;\non a terminal it shows the problems with their source lines.\nchecks <check> --help gives its flags.\n")
}

func printJSON(w io.Writer, v any) int {
	b, err := json.Marshal(v)
	if err != nil {
		return problems.ExitFailed
	}
	fmt.Fprintf(w, "%s\n", b)
	return problems.ExitOK
}

// version prints the tool's version and its pinned backends.
func version(w io.Writer, args []string) int {
	pins := root.Pins()
	names := slices.Sorted(func(yield func(string) bool) {
		for n := range pins.Backends {
			if !yield(n) {
				return
			}
		}
	})
	if len(args) == 1 && args[0] == "--json" {
		bs := map[string]string{}
		for _, n := range names {
			bs[n] = pins.Backends[n].Version
		}
		return printJSON(w, struct {
			Version  string            `json:"version"`
			Backends map[string]string `json:"backends"`
		}{pins.Themis, bs})
	}
	fmt.Fprintf(w, "themis %s\n", pins.Themis)
	for _, n := range names {
		fmt.Fprintf(w, "  %s %s\n", n, pins.Backends[n].Version)
	}
	return problems.ExitOK
}

// setup installs every pinned backend for this OS and arch, in name order,
// into the tool's backends folder. It is the only command that uses the
// network.
func setup(ctx context.Context, client *http.Client, pins root.Versions, stdout, stderr io.Writer) int {
	platform := runtime.GOOS + "/" + runtime.GOARCH
	names := slices.Sorted(func(yield func(string) bool) {
		for n := range pins.Backends {
			if !yield(n) {
				return
			}
		}
	})
	for _, name := range names {
		pin := pins.Backends[name]
		a, ok := pin.Assets[platform]
		if !ok {
			fmt.Fprintf(stderr, "%s: no %s %s build for %s; themis supports linux and darwin on amd64 and arm64\n", prog, name, pin.Version, platform)
			return problems.ExitFailed
		}
		path, fresh, err := backend.Install(ctx, client, name, pin.Version, a)
		if err != nil {
			fmt.Fprintf(stderr, "%s: %v\n", prog, err)
			return problems.ExitFailed
		}
		state := "already installed"
		if fresh {
			state = "installed"
		}
		fmt.Fprintf(stdout, "%s %s: %s at %s\n", name, pin.Version, state, path)
	}
	return problems.ExitOK
}

// plural is "1 word" or "n words".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// joinKey is a setting's name for messages: lint.options.MD007.indent.
func joinKey(check string, key []string) string {
	return strings.Join(append([]string{check}, key...), ".")
}
