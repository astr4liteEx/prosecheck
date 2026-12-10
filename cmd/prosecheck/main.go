// Command prosecheck reviews writing before it goes out: Markdown lint,
// spelling and grammar, house style, and secrets, each by a pinned offline
// backend. It reads plain text, Markdown, or report records, and writes
// problem records (on a terminal, compiler-style problems, as report shows
// them):
//
//	prosecheck lint|spell|style|secrets|all [<file>...] [flags]
//	prosecheck setup
//	prosecheck version
//
// See README.md.
package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/astr4liteEx/chainkit/cli"

	root "github.com/astr4liteEx/prosecheck"
	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/lint"
	"github.com/astr4liteEx/prosecheck/problems"
	"github.com/astr4liteEx/prosecheck/secrets"
	"github.com/astr4liteEx/prosecheck/spell"
	"github.com/astr4liteEx/prosecheck/style"
)

const prog = "prosecheck"

// describe is a command's --describe answer as the older command line wrote
// it; tests read it to check the roles a command advertises.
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
	name, summary, use, usage string
	flags                     []flagSpec // its own, besides the common ones
	run                       func(ctx context.Context, r *runner) int
	backend                   string
	check                     checkFunc
	evidence                  bool // it reads text evidence (secrets)
}

// cmds are the checks, in the order prosecheck all reports them.
var cmds = []check{
	{name: "lint", summary: "Lint Markdown with rumdl", use: "lint [<file>...]", usage: "prosecheck lint [<file>...] [--diff] " + commonUsage, flags: lintFlags, run: runLint, backend: lint.Backend, check: checkLint},
	{name: "spell", summary: "Check spelling and grammar with Harper", use: "spell [<file>...]", usage: "prosecheck spell [<file>...] [--dialect gb|us|au|ca|in] [--word <w>]... [--words <file>]... " + commonUsage, flags: spellFlags, run: runCheck, backend: spell.Backend, check: checkSpell},
	{name: "style", summary: "Check wording and house style with Vale", use: "style [<file>...]", usage: "prosecheck style [<file>...] [--style <name>]... [--all] " + commonUsage, flags: styleFlags, run: runCheck, backend: style.Backend, check: checkStyle},
	{name: "secrets", summary: "Find secrets with betterleaks", use: "secrets [<file>...]", usage: "prosecheck secrets [<file>...] [--hash] [--no-evidence] " + commonUsage, flags: secretsFlags, run: runSecrets, backend: secrets.Backend, check: checkSecrets, evidence: true},
}

// allCmd runs every check at once. It isn't in cmds, which are what it runs.
var allCmd = check{
	name: "all", summary: "Run every check: lint, spell, style and secrets", use: "all [<file>...]",
	usage: "prosecheck all [<file>...] [--only <check>,...] [--skip <check>,...] [--dialect gb|us|au|ca|in] [--word <w>]... [--words <file>]... [--style <name>]... [--no-evidence] " + commonUsage,
	flags: allFlags, run: runAll, evidence: true,
}

const commonUsage = "[--input auto|text|markdown|records] [--name <path>] [--config <file>] [--disable <rule>]... [--enable <rule>]... [--strict]"

func main() {
	os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return cli.Run(ctx, newTool(), args, stdin, stdout, stderr)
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
			fmt.Fprintf(stderr, "%s: no %s %s build for %s; prosecheck supports linux and darwin on amd64 and arm64\n", prog, name, pin.Version, platform)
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
