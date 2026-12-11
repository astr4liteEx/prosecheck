package main

import (
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/astr4liteEx/chainkit/cli"
	"github.com/astr4liteEx/chainkit/record"

	root "github.com/astr4liteEx/prosecheck"
	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/problems"
	runnerpkg "github.com/astr4liteEx/prosecheck/runner"
)

// newTool builds the command tree. Commands are made afresh for every run,
// as chainkit's cli.Tool expects.
func newTool() *cli.Tool {
	commands := make([]*cobra.Command, 0, len(cmds)+4)
	for _, c := range cmds {
		commands = append(commands, checkCommand(c))
	}
	commands = append(commands, checkCommand(allCmd), checkCommand(redactCmd), setupCommand(), versionCommand())
	return &cli.Tool{
		Name:           prog,
		Summary:        "Check writing before it goes out: lint, spelling, style and secrets",
		Long:           "prosecheck checks writing before it goes out: Markdown lint, spelling and grammar,\nhouse style, and secrets, each by a pinned offline backend.\n\nEach check reads the files given, else stdin, and writes problem records;\non a terminal it shows the problems with their source lines.\nprosecheck <check> --help gives its flags.",
		Version:        root.Version(),
		SchemaVersions: map[string]int{"problem": 1},
		Commands:       commands,
	}
}

// checkCommand is one checking entry: its flags, its description and the
// check it runs.
func checkCommand(c check) *cobra.Command {
	specs := specsFor(c)
	cmd := &cobra.Command{
		Use:         c.use,
		Short:       c.summary,
		Example:     c.usage,
		Annotations: annotations(c),
		RunE: func(cmd *cobra.Command, args []string) error {
			r, err := newRunner(c, args, readFlags(cmd, specs), cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr())
			if err != nil {
				return cli.Usagef("%v", err)
			}
			if jsonFlag(cmd) {
				r.out.JSON()
			}
			return exitAs(c.run(cmd.Context(), r))
		},
	}
	addFlags(cmd, specs)
	return cmd
}

// annotations are a command's pipeline metadata for --describe, help --json
// and the version advertisement.
func annotations(c check) map[string]string {
	if c.name == redactCmd.name {
		return map[string]string{cli.InputAnnotation: "text", cli.OutputAnnotation: "text"}
	}
	a := map[string]string{
		cli.InputAnnotation:  "records",
		cli.OutputAnnotation: "records",
		cli.EmitsAnnotation:  "problem",
	}
	// all runs the other checks itself; report-tui would otherwise run each
	// check twice by treating it as a checker.
	if c.name != allCmd.name {
		a[cli.RolesAnnotation] = record.RoleChecker
	}
	return a
}

// specsFor is a check's flags: the common ones, which redact narrows, and
// its own.
func specsFor(c check) []flagSpec {
	common := commonFlags
	if c.name == redactCmd.name {
		common = []flagSpec{{"name", true}, {"config", true}}
	}
	return append(slices.Clone(common), c.flags...)
}

// addFlags registers a check's flags on its cobra command.
func addFlags(cmd *cobra.Command, specs []flagSpec) {
	f := cmd.Flags()
	for _, s := range specs {
		if s.value {
			f.StringArray(s.name, nil, flagHelp(s.name))
		} else {
			f.Bool(s.name, false, flagHelp(s.name))
		}
	}
}

// readFlags collects the values given on the command line. Only flags the
// check declares are read, so a shared runner never sees another entry's.
func readFlags(cmd *cobra.Command, specs []flagSpec) map[string][]string {
	flags := map[string][]string{}
	for _, s := range specs {
		if s.value {
			if vs, err := cmd.Flags().GetStringArray(s.name); err == nil && len(vs) > 0 {
				flags[s.name] = vs
			}
			continue
		}
		if on, err := cmd.Flags().GetBool(s.name); err == nil && on {
			flags[s.name] = []string{""}
		}
	}
	return flags
}

// jsonFlag reports whether --json was given. It is the root's persistent
// flag; records are written even when stdout is a terminal.
func jsonFlag(cmd *cobra.Command) bool {
	on, err := cmd.Root().PersistentFlags().GetBool("json")
	return err == nil && on
}

// exitAs carries a check's exit code through cobra.
func exitAs(code int) error {
	switch code {
	case problems.ExitOK:
		return nil
	case problems.ExitProblems:
		return cli.ErrProblems
	default:
		return cli.Exit(code, nil)
	}
}

// setupCommand installs every pinned backend. It is the only entry that uses
// the network.
func setupCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "setup",
		Short: "Download the pinned backends",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return exitAs(setup(cmd.Context(), &http.Client{Timeout: 5 * time.Minute}, root.Pins(), cmd.OutOrStdout(), cmd.ErrOrStderr()))
		},
	}
}

// versionCommand prints the tool's version and pinned backends as one
// version record.
func versionCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version and the pinned backends",
		Args:  cobra.NoArgs,
		Annotations: map[string]string{
			cli.OutputAnnotation: "records",
			cli.RolesAnnotation:  record.RoleSource,
		},
		RunE: func(cmd *cobra.Command, _ []string) error {
			return emitVersion(cmd.OutOrStdout())
		},
	}
}

// backendStatus is one backend's actual state for `version`: the pin, what
// was found, and where. A missing backend is an error string, not a failed
// version command.
type backendStatus struct {
	Pinned     string `json:"pinned"`
	Found      string `json:"found,omitempty"`
	Path       string `json:"path,omitempty"`
	PinnedCopy bool   `json:"pinned_copy,omitempty"`
	Error      string `json:"error,omitempty"`
}

func emitVersion(w io.Writer) error {
	pins := root.Pins()
	versions := map[string]string{}
	status := map[string]backendStatus{}
	for name, pin := range pins.Backends {
		versions[name] = pin.Version
		st := backendStatus{Pinned: pin.Version}
		b, err := backend.Find(name)
		if err != nil {
			st.Error = err.Error()
			status[name] = st
			continue
		}
		st.Path = b.Path
		st.PinnedCopy = b.Pinned
		found, err := b.FoundVersion(context.Background(), runnerpkg.VersionArg(name))
		if err != nil {
			st.Error = err.Error()
		} else {
			st.Found = found
			if strings.TrimPrefix(pin.Version, "v") != found {
				st.Error = fmt.Sprintf("found %s, tested with %s", found, pin.Version)
			}
		}
		status[name] = st
	}
	backends, err := json.Marshal(versions)
	if err != nil {
		return fmt.Errorf("version: %w", err)
	}
	backendStatuses, err := json.Marshal(status)
	if err != nil {
		return fmt.Errorf("version: %w", err)
	}
	return record.Emit(w, record.VersionInfo{
		Kind:          record.KindVersion,
		SchemaVersion: 1,
		Version:       pins.Prosecheck,
		SchemaVersions: map[string]int{
			"version": 1,
			"command": 1,
			"problem": 1,
		},
		Extra: map[string]jsontext.Value{"backends": backends, "backend_status": backendStatuses},
	})
}

// flagHelp is the one-line help for a flag.
func flagHelp(name string) string {
	switch name {
	case "diff":
		return "print the fixes rumdl would propose, as a diff"
	case "input":
		return "input format: auto, text, markdown or records"
	case "name":
		return "the path to report for stdin"
	case "config":
		return "a settings file, over the user's config.yaml"
	case "disable":
		return "a rule to turn off (repeatable)"
	case "enable":
		return "a rule to turn on (repeatable)"
	case "strict":
		return "fail on warnings too"
	case "dialect":
		return "spelling dialect: gb, us, au, ca or in"
	case "word":
		return "a word to accept (repeatable)"
	case "words":
		return "a file of words to accept (repeatable)"
	case "style":
		return "a style to use, replacing the settings' list (repeatable)"
	case "all":
		return "include style suggestions"
	case "hash":
		return "print each secret's SHA-256 instead of checking"
	case "no-evidence":
		return "do not scan the text evidence records name"
	case "only":
		return "run only these checks, comma-separated"
	case "skip":
		return "skip these checks, comma-separated"
	case "term":
		return "a term to mask (repeatable)"
	case "terms":
		return "a file of terms to mask (repeatable)"
	case "host":
		return "a host or domain to mask (repeatable)"
	case "dry-run":
		return "report what would change instead of writing the text"
	}
	return ""
}
