package lint

import (
	"strings"
	"testing"

	"github.com/astr4liteEx/prosecheck/doc"
)

func TestDisabledRules(t *testing.T) {
	c := Options{Disable: []string{"md033", "lint/MD034", "MD013"}, Enable: []string{"MD040", "lint/MD033"}}
	got := strings.Join(Disabled(c), ",")
	if got != "MD013,MD014,MD034,MD036,MD041,MD043" {
		t.Errorf("disabled = %s", got)
	}
}

func TestRumdlConfig(t *testing.T) {
	c := Options{Options: map[string]map[string]any{
		"MD007": {"indent": 4.0},
		"MD044": {"names": []any{"report", "Burp Suite"}, "code-blocks": false, "odd key": 1.5},
		"MD003": {"style": `a"b`, "nested": map[string]any{"x": 1.0}},
	}}
	got, err := Config(c)
	if err != nil {
		t.Fatal(err)
	}
	want := `# Written by prosecheck for one run.
[global]
disable = ["MD013", "MD014", "MD036", "MD040", "MD041", "MD043"]

[MD003]
nested = {x = 1}
style = "a\"b"

[MD007]
indent = 4

[MD044]
code-blocks = false
names = ["report", "Burp Suite"]
"odd key" = 1.5
`
	if got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
	_, err = Config(Options{Options: map[string]map[string]any{"MD007": {"indent": nil}}})
	if u, ok := err.(*doc.Bad); !ok || strings.Join(u.Key, ".") != "options.MD007.indent" {
		t.Errorf("null option: %v", err)
	}
}

func TestConfigProblem(t *testing.T) {
	for stderr, key := range map[string]string{
		"[config warning] Unknown option for rule MD007: bogus\n":                               "options.MD007.bogus",
		"[config warning] Type mismatch for MD007.indent: expected integer, got string\nmore\n": "options.MD007.indent",
		"[config warning] Unknown rule in rumdl.toml: MD999 (did you mean: MD009?)\n":           "options.MD999",
		"[config warning] Unknown rule in global.disable: MD999 (did you mean: MD009?)\n":       "disable",
		"[config warning] Something new\n":                                                      "options",
	} {
		u := configProblem([]byte(stderr))
		if u == nil || strings.Join(u.Key, ".") != key {
			t.Errorf("%q: %+v, want key %s", stderr, u, key)
		}
	}
	if u := configProblem([]byte("Success: No issues found\n")); u != nil {
		t.Errorf("no warning: %+v", u)
	}
}

func TestDiffBlocks(t *testing.T) {
	out := "--- /r/a.md\n+++ /r/a.md\n@@ -1,2 +1,2 @@\n x\n-y \n+y\n \n/r/b.md:6:1: [MD033] Inline HTML found: <b>\n--- /r/b.md\n+++ /r/b.md\n@@ -1 +1 @@\n-<http\n+<http>\n\nIssues: Found 2\n"
	got := diffBlocks([]byte(out))
	if len(got) != 2 || strings.Join(got["/r/a.md"], "|") != "@@ -1,2 +1,2 @@| x|-y |+y| " || len(got["/r/b.md"]) != 3 {
		t.Errorf("blocks: %q", got)
	}
}
