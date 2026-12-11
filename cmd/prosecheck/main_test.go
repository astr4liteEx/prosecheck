package main

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/astr4liteEx/report/sdk"

	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/doc"
	"github.com/astr4liteEx/prosecheck/internal/testenv"
	"github.com/astr4liteEx/prosecheck/rules"
	"github.com/astr4liteEx/prosecheck/secrets"
)

// result is one run of the command.
type result struct {
	code           int
	stdout, stderr string
	problems       []sdk.Problem
}

// prosecheck runs the command with stdin, in a fresh config folder.
func prosecheck(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	return again(t, stdin, args...)
}

// again runs it again, keeping the config folder.
func again(t *testing.T, stdin string, args ...string) result {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(context.Background(), args, strings.NewReader(stdin), &out, &errOut)
	r := result{code: code, stdout: out.String(), stderr: errOut.String()}
	for l := range bytes.Lines(out.Bytes()) {
		var p sdk.Problem
		if json.Unmarshal(l, &p) == nil && p.Kind == sdk.KindProblem {
			r.problems = append(r.problems, p)
		}
	}
	return r
}

func (r result) has(rule string) *sdk.Problem {
	for i := range r.problems {
		if r.problems[i].Rule == rule {
			return &r.problems[i]
		}
	}
	return nil
}

func write(t *testing.T, name, text string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"bogus"}, {"lint", "--fix"}, {"spell", "--input", "pdf"}, {"spell", "--dialect", "fr", "-"}, {"setup", "x"}} {
		if r := prosecheck(t, "", args...); r.code != 2 {
			t.Errorf("%v: exit %d, want 2: %s", args, r.code, r.stderr)
		}
	}
	r := prosecheck(t, "", "lint", "--describe")
	var d describe
	if err := json.Unmarshal([]byte(r.stdout), &d); err != nil || r.code != 0 || d.Summary == "" || d.Roles[0] != "checker" || strings.Count(r.stdout, "\n") != 1 {
		t.Errorf("--describe: %q %v", r.stdout, err)
	}
	if r := prosecheck(t, "", "version", "--json"); r.code != 0 || !strings.Contains(r.stdout, `"rumdl":"0.3.5"`) {
		t.Errorf("version: %s", r.stdout)
	}
}

func TestSpellText(t *testing.T) {
	testenv.Backend(t, "harper-cli")
	r := prosecheck(t, "The client recieved a reset email at acme-web01.acme.local.\n", "spell")
	p := r.has("spell/SpellCheck")
	if r.code != 0 || p == nil || p.Path != "-" || p.Line != 1 || p.Column != 12 || p.EndColumn != 19 || p.Command != "prosecheck" {
		t.Fatalf("exit %d, %+v\n%s", r.code, r.problems, r.stderr)
	}
	if r.has("spell/backendVersion") != nil {
		t.Errorf("pinned backend warned: %+v", r.problems)
	}
	if len(r.problems) != 1 {
		t.Errorf("hostname flagged: %+v", r.problems)
	}
	if !strings.Contains(r.stderr, "prosecheck: -:1:12: warning: ") {
		t.Errorf("stderr: %s", r.stderr)
	}
	// Markdown: code is skipped; --name labels stdin and says Markdown.
	r = prosecheck(t, "Fine text.\n\n```\nrecieved\n```\n", "spell", "--name", "notes.md")
	if len(r.problems) != 0 {
		t.Errorf("code checked in Markdown: %+v", r.problems)
	}
	if r = prosecheck(t, "Our recieved list.\n", "spell", "--word", "recieved"); len(r.problems) != 0 {
		t.Errorf("--word: %+v", r.problems)
	}
}

// A finding record read with --lines: its file is checked, its title too,
// problems carry its path and rev, and every record passes through.
func TestRecords(t *testing.T) {
	testenv.Backend(t, "harper-cli")
	file := write(t, "findings/F-001-x.md", "---\nid: F-001\ntitle: Weak pasword policy\nseverity: low\n---\n\n## Description\n\nThe portal accepts any pasword.\n")
	finding := `{"kind":"finding","id":"F-001","title":"Weak pasword policy","severity":"low","targets":[],"path":"findings/F-001-x.md","rev":"r1","lines":{"file":"` + file + `","keys":{"title":{"line":3,"column":1}}}}`
	scope := `{"kind":"scope","id":"S-1","host":"10.0.0.5","extra":"kept"}`
	r := prosecheck(t, finding+"\n"+scope+"\n", "spell")
	if !strings.HasPrefix(r.stdout, finding+"\n"+scope+"\n") {
		t.Errorf("records not passed through first, byte for byte:\n%s", r.stdout)
	}
	lines := map[int]bool{}
	for _, p := range r.problems {
		if p.Path != "findings/F-001-x.md" || p.Rev != "r1" {
			t.Errorf("problem not on the record's path and rev: %+v", p)
		}
		lines[p.Line] = true
	}
	if !lines[3] || !lines[9] {
		t.Errorf("want the title (line 3) and body (line 9): %+v", r.problems)
	}

	// Without --lines there is no file: skipped, with a notice.
	r = prosecheck(t, `{"kind":"finding","id":"F-002","title":"x","severity":"low","targets":[]}`+"\n", "spell")
	if r.code != 0 || !strings.Contains(r.stderr, "skipped F-002") {
		t.Errorf("exit %d: %s", r.code, r.stderr)
	}
	// A line that isn't a record: reported, dropped, exit 1.
	r = prosecheck(t, scope+"\nnot json\n", "spell", "--input", "records")
	if r.code != 1 || !strings.Contains(r.stderr, "-:2: not a record") || !strings.Contains(r.stdout, scope) {
		t.Errorf("exit %d: %s", r.code, r.stderr)
	}
}

func TestLint(t *testing.T) {
	testenv.Backend(t, "rumdl")
	md := write(t, "a.md", "# Title\n\nSome text.  \n\n\nMore <b>bold</b>.\n")
	r := prosecheck(t, "", "lint", md)
	if r.code != 0 || r.has("lint/MD012") == nil || r.has("lint/MD033") == nil || r.problems[0].Path != md {
		t.Errorf("exit %d: %+v\n%s", r.code, r.problems, r.stderr)
	}
	r = prosecheck(t, "", "lint", "--disable", "MD033", "--strict", md)
	if r.code != 1 || r.has("lint/MD033") != nil {
		t.Errorf("--disable, --strict: exit %d %+v", r.code, r.problems)
	}
	r = prosecheck(t, "", "lint", "--diff", md)
	if r.code != 0 || !strings.Contains(r.stdout, "--- a/"+md+"\n+++ b/"+md+"\n@@") {
		t.Errorf("--diff: %s", r.stdout)
	}
	if b, _ := os.ReadFile(md); !bytes.Contains(b, []byte("text.  \n")) {
		t.Errorf("--diff changed the file")
	}
	// An option rumdl doesn't have is a setting error.
	cfg := write(t, "c.yaml", "lint:\n  options:\n    MD007: {indnet: 4}\n")
	if r = prosecheck(t, "", "lint", "--config", cfg, md); r.code != 3 || !strings.Contains(r.stderr, "settings: lint.options.MD007.indnet") {
		t.Errorf("bad option: exit %d %s", r.code, r.stderr)
	}
}

func TestStyleText(t *testing.T) {
	testenv.Backend(t, "vale")
	r := prosecheck(t, "During the pen test, click here for details.\n", "style", "--input", "text")
	if r.code != 0 || r.has("style/report.Terms") == nil {
		t.Errorf("exit %d: %+v\n%s", r.code, r.problems, r.stderr)
	}
	if r = prosecheck(t, "x\n", "style", "--disable", "report.Nope"); r.code != 3 || !strings.Contains(r.stderr, "settings: style.disable: not a rule of the styles in use: report.Nope") {
		t.Errorf("unknown rule: exit %d %s", r.code, r.stderr)
	}
	if r = prosecheck(t, "x\n", "style", "--style", "Acme"); r.code != 3 || !strings.Contains(r.stderr, "no style Acme") {
		t.Errorf("missing style: exit %d %s", r.code, r.stderr)
	}
}

func TestSecrets(t *testing.T) {
	testenv.Backend(t, "betterleaks")
	const key = "q7Rz2Xv9Lm4Tk8Wb3Np6Hd1Yc5Fj0Gs"
	text := "The log held api_key = \"" + key + "\".\nAnother line <!-- gitleaks:allow -->\n"
	r := prosecheck(t, text, "secrets")
	p := r.has("secrets/generic-api-key")
	if r.code != 1 || p == nil || p.Level != sdk.Error || p.Line != 1 || r.has("secrets/inlineAllow") == nil {
		t.Fatalf("exit %d: %+v\n%s", r.code, r.problems, r.stderr)
	}
	if strings.Contains(r.stdout+r.stderr, key) {
		t.Errorf("printed the secret")
	}
	// The prefixed and short forms of an own rule both filter it, so the
	// exported own-rule set does not break existing settings.
	if r = prosecheck(t, text, "secrets", "--disable", "secrets/inlineAllow"); r.has("secrets/inlineAllow") != nil {
		t.Errorf("prefixed own rule not disabled: %+v", r.problems)
	}
	r = again(t, text, "secrets", "--hash")
	if r.code != 0 || !strings.HasPrefix(r.stdout, secrets.Hash(key)+"  -:1:") || strings.Contains(r.stdout, key) {
		t.Errorf("--hash: %s", r.stdout)
	}
	os.MkdirAll(configDir(), 0o755)
	os.WriteFile(filepath.Join(configDir(), "config.yaml"), []byte("secrets:\n  allow:\n    - {sha256: "+secrets.Hash(key)+", note: test key}\n  disable: [inlineAllow]\n"), 0o644)
	if r = again(t, text, "secrets"); r.code != 0 || len(r.problems) != 0 || !strings.Contains(r.stderr, "1 secret allowed") {
		t.Errorf("allowed: exit %d %+v %s", r.code, r.problems, r.stderr)
	}
	if r = prosecheck(t, text, "secrets", "--disable", "generic-api-kee"); r.code != 3 || !strings.Contains(r.stderr, "settings: secrets.disable: no secret rule generic-api-kee") {
		t.Errorf("unknown rule: exit %d %s", r.code, r.stderr)
	}
}

// Text evidence named by evidence records is scanned; images aren't.
func TestSecretsEvidence(t *testing.T) {
	testenv.Backend(t, "betterleaks")
	file := write(t, "findings/F-001.md", "---\nid: F-001\ntitle: x\nseverity: low\n---\n\n## Description\n\nSee the capture.\n")
	capture := write(t, "findings/evidence/cap.txt", "Administrator:500:aad3b435b51404eeaad3b435b51404ee:8846f7eaee8fb117ad06bdd830b7586c:::\n")
	img := write(t, "findings/evidence/shot.png", "\x89PNG\r\n\x1a\n\x00\x00")
	recs := `{"kind":"finding","id":"F-001","title":"x","severity":"low","targets":[],"path":"findings/F-001.md","lines":{"file":"` + file + `"}}
{"kind":"evidence","finding":"F-001","ref":"evidence/cap.txt","path":"findings/evidence/cap.txt","file":"` + capture + `","exists":true,"media_type":"text/plain"}
{"kind":"evidence","finding":"F-001","ref":"evidence/shot.png","path":"findings/evidence/shot.png","file":"` + img + `","exists":true,"media_type":"image/png","image":true}
`
	r := prosecheck(t, recs, "secrets")
	p := r.has("secrets/ntlm-hash")
	if r.code != 1 || p == nil || p.Path != "findings/evidence/cap.txt" || !strings.Contains(r.stderr, "1 image not scanned") {
		t.Errorf("exit %d: %+v\n%s", r.code, r.problems, r.stderr)
	}
	if r = prosecheck(t, recs, "secrets", "--no-evidence"); r.has("secrets/ntlm-hash") != nil {
		t.Errorf("--no-evidence scanned evidence")
	}
}

func TestBadConfig(t *testing.T) {
	cfg := write(t, "c.yaml", "spel:\n  words: [x]\n")
	if r := prosecheck(t, "x\n", "spell", "--config", cfg); r.code != 3 || !strings.Contains(r.stderr, "field spel not found") {
		t.Errorf("exit %d: %s", r.code, r.stderr)
	}
}

// prosecheck all runs every check on one read of the input, in the checks'
// order, rules named with their check.
func TestAll(t *testing.T) {
	for _, b := range []string{"rumdl", "harper-cli", "vale", "betterleaks"} {
		testenv.Backend(t, b)
	}
	md := write(t, "notes.md", "# Findings Summary\n\nDuring the pen test we recieved a key: api_key = \"q7Rz2Xv9Lm4Tk8Wb3Np6Hd1Yc5Fj0Gs\".\nClick [here](https://wiki.example) for more.\n")
	r := prosecheck(t, "", "all", md)
	for _, rule := range []string{"lint/MD059", "spell/SpellCheck", "style/report.Terms", "style/report.Headings", "secrets/generic-api-key"} {
		if r.has(rule) == nil {
			t.Errorf("no %s: %+v\n%s", rule, r.problems, r.stderr)
		}
	}
	if r.code != 1 {
		t.Errorf("exit %d, want 1 (a secret is an error)", r.code)
	}
	// The key is printed nowhere: not by secrets, nor echoed by spell.
	if strings.Contains(r.stdout+r.stderr, "q7Rz2Xv9Lm4Tk8Wb3Np6Hd1Yc5Fj0Gs") {
		t.Errorf("secret printed:\n%s", r.stderr)
	}
	order := []string{}
	for _, p := range r.problems {
		if !rules.Valid(p.Rule) {
			t.Errorf("rule %q is outside the grammar", p.Rule)
		}
		c, _, _ := strings.Cut(p.Rule, "/")
		if len(order) == 0 || order[len(order)-1] != c {
			order = append(order, c)
		}
	}
	if strings.Join(order, ",") != "lint,spell,style,secrets" {
		t.Errorf("order %v", order)
	}

	r = prosecheck(t, "", "all", "--only", "spell,style", "--skip", "style", "--disable", "spell/SpellCheck", md)
	for _, p := range r.problems {
		if !strings.HasPrefix(p.Rule, "spell/") || p.Rule == "spell/SpellCheck" {
			t.Errorf("--only/--skip/--disable let through %s", p.Rule)
		}
	}
	for _, args := range [][]string{{"all", "--disable", "SpellCheck", md}, {"all", "--only", "grammar", md}, {"all", "--diff", md}} {
		if r := prosecheck(t, "", args...); r.code != 2 {
			t.Errorf("%v: exit %d, want 2: %s", args, r.code, r.stderr)
		}
	}
	// Records chain through all as through one check.
	rec := `{"kind":"scope","id":"S-1","host":"10.0.0.5"}`
	if r := prosecheck(t, rec+"\n", "all"); !strings.HasPrefix(r.stdout, rec+"\n") {
		t.Errorf("records not passed through: %s", r.stdout)
	}
	var d describe
	if r := prosecheck(t, "", "all", "--describe"); json.Unmarshal([]byte(r.stdout), &d) != nil || d.Roles != nil {
		t.Errorf("all --describe: %s", r.stdout)
	}
}

// A check that can't run doesn't stop the others; the exit is 3.
func TestAllOneCheckFails(t *testing.T) {
	testenv.Backend(t, "harper-cli")
	dir := t.TempDir()
	harper, _ := backend.Find("harper-cli")
	os.Symlink(harper.Path, filepath.Join(dir, "harper-cli"))
	t.Setenv(backend.EnvDir, dir)
	t.Setenv("PATH", "")
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	r := prosecheck(t, "Teh client recieved it.\n", "all")
	if r.code != 3 || r.has("spell/SpellCheck") == nil || !strings.Contains(r.stderr, "prosecheck: lint: couldn't check: rumdl not found") {
		t.Errorf("exit %d: %+v\n%s", r.code, r.problems, r.stderr)
	}
}

// Problem records alone (a chain of plain files) give a check nothing to
// check, and it says so.
func TestNothingToCheck(t *testing.T) {
	testenv.Backend(t, "harper-cli")
	p := `{"kind":"problem","path":"a.md","line":1,"rule":"lint/MD001","level":"warning","message":"x","command":"prosecheck"}`
	r := prosecheck(t, p+"\n", "spell")
	if r.code != 0 || !strings.Contains(r.stderr, "nothing to check") || !strings.HasPrefix(r.stdout, p+"\n") {
		t.Errorf("exit %d: %s", r.code, r.stderr)
	}
}

// The terminal view's source lines never show a secret: its bytes are *.
func TestSourcesMask(t *testing.T) {
	s := &sources{docs: map[string]*doc.Doc{}, masks: map[string][][2]int{}}
	text := "first\r\nkey = abc123 end\nlast"
	s.add(&doc.Doc{Path: "a", Text: []byte(text)})
	start := strings.Index(text, "abc123")
	s.mask("a", start, start+6)
	if l, ok := s.line("a", 2); !ok || l != "key = ****** end" {
		t.Errorf("line 2: %q", l)
	}
	if l, _ := s.line("a", 1); l != "first" {
		t.Errorf("line 1: %q", l)
	}
	if _, ok := s.line("a", 4); ok {
		t.Error("line 4 exists")
	}
	on := func(col, end int) bool {
		return s.onSecret(sdk.Problem{Path: "a", Line: 2, Column: col, EndColumn: end})
	}
	if !on(7, 12) || !on(1, 7) || on(1, 5) || on(14, 16) {
		t.Error("onSecret")
	}
}

// spell never echoes a token-shaped word: Harper would quote it in "Did
// you mean to spell ...".
func TestSpellNoEcho(t *testing.T) {
	testenv.Backend(t, "harper-cli")
	const key = "q7Rz2Xv9Lm4Tk8Wb3Np6Hd1Yc5Fj0Gs"
	r := prosecheck(t, "The key was "+key+" and we recieved it.\n", "spell")
	if strings.Contains(r.stdout+r.stderr, key) || r.has("spell/SpellCheck") == nil {
		t.Errorf("%s\n%s", r.stdout, r.stderr)
	}
}

func TestRedact(t *testing.T) {
	testenv.Backend(t, "betterleaks")
	const key = "q7Rz2Xv9Lm4Tk8Wb3Np6Hd1Yc5Fj0Gs"
	in := "Acme's host web01.acme.local (10.0.0.5) logged api_key = \"" + key + "\".\n"
	r := prosecheck(t, in, "redact", "--term", "acme", "--host", "acme.local", "--host", "10.0.0.5")
	want := "[CLIENT]'s host web01.host-1 (ip-1) logged api_key = \"[REDACTED:generic-api-key]\".\n"
	if r.code != 0 || r.stdout != want || !strings.Contains(r.stderr, "masked 1 secret, 1 term, 2 hosts") {
		t.Errorf("exit %d\n%q\n%s", r.code, r.stdout, r.stderr)
	}
	r = prosecheck(t, in, "redact", "--dry-run")
	p := r.has("redact/generic-api-key")
	if r.code != 0 || p == nil || p.Column != 59 || strings.Contains(r.stdout+r.stderr, key) || strings.Contains(r.stdout, "web01") {
		t.Errorf("--dry-run: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	// The documented exception: a host is shown in full in dry-run, while a
	// term is only its length; the secret stays a preview.
	r = prosecheck(t, in, "redact", "--dry-run", "--term", "Acme", "--host", "acme.local", "--host", "10.0.0.5")
	host := r.has("redact/host")
	term := r.has("redact/term")
	if r.code != 0 || host == nil || !strings.Contains(host.Message, "acme.local") || term == nil || !strings.Contains(term.Message, "4 chars") || strings.Contains(r.stdout+r.stderr, key) {
		t.Errorf("dry-run host/term: exit %d %+v\n%s\n%s", r.code, r.problems, r.stdout, r.stderr)
	}
	for _, rule := range []string{"redact/generic-api-key", "redact/term", "redact/host"} {
		if !rules.Valid(rule) {
			t.Errorf("dry-run rule %q is outside the grammar", rule)
		}
	}
	cfg := write(t, "c.yaml", "redact:\n  terms: [acme, {term: web01, label: SERVER}]\n")
	if r = prosecheck(t, in, "redact", "--config", cfg); !strings.HasPrefix(r.stdout, "[CLIENT]'s host SERVER.[CLIENT].local") {
		t.Errorf("config terms: %q %s", r.stdout, r.stderr)
	}
	if r = prosecheck(t, in, "redact", "--disable", "x"); r.code != 2 {
		t.Errorf("--disable accepted: %d", r.code)
	}
}

// A backend found on PATH with another version is a warning problem, not a
// hard failure; --strict can fail it. `version` reports where it was found
// and what it printed.
func TestBackendPinWarning(t *testing.T) {
	dir := t.TempDir()
	fake := filepath.Join(dir, "harper-cli")
	script := `#!/bin/sh
if [ "$1" = "--version" ]; then echo "harper-cli 9.9.9"; exit 0; fi
printf '%s\n' '[{"file":"0.txt","lints":[]}]'
`
	if err := os.WriteFile(fake, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(backend.EnvDir, dir)
	t.Setenv("PATH", "")
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	r := prosecheck(t, "Fine text.\n", "spell")
	p := r.has("spell/backendVersion")
	if r.code != 0 || p == nil || p.Level != sdk.Warning {
		t.Fatalf("exit %d: %+v\n%s", r.code, r.problems, r.stderr)
	}
	if !strings.Contains(p.Message, "9.9.9") || !strings.Contains(p.Message, fake) || !strings.Contains(p.Message, "3.3.0") {
		t.Errorf("warning does not name the actual path/version: %+v", p)
	}
	if !strings.Contains(r.stderr, "harper-cli 9.9.9 found, tested with 3.3.0") {
		t.Errorf("stderr: %s", r.stderr)
	}
	if r = prosecheck(t, "Fine text.\n", "spell", "--strict"); r.code != 1 {
		t.Errorf("--strict exit %d, want 1", r.code)
	}
	r = prosecheck(t, "", "version", "--json")
	if r.code != 0 || !strings.Contains(r.stdout, `"backend_status"`) ||
		!strings.Contains(r.stdout, `"harper-cli"`) || !strings.Contains(r.stdout, `"found":"9.9.9"`) ||
		!strings.Contains(r.stdout, fake) {
		t.Errorf("version: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
}

// Whole input is read, with a documented total limit: too much is a clean
// exit 3, never an OOM or a truncated document.
func TestInputLimit(t *testing.T) {
	testenv.Backend(t, "harper-cli")
	cfg := write(t, "c.yaml", "limits:\n  max_input: 1024\n")
	at := strings.Repeat("x", 1024)
	if r := prosecheck(t, at, "spell", "--config", cfg); r.code == 3 || strings.Contains(r.stderr, "input limit") {
		t.Errorf("input at the limit: exit %d: %s", r.code, r.stderr)
	}
	over := strings.Repeat("x", 1025)
	r := prosecheck(t, over, "spell", "--config", cfg)
	if r.code != 3 || !strings.Contains(r.stderr, "input limit") || strings.Contains(r.stdout, `"rule"`) {
		t.Errorf("input over the limit: exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	f := write(t, "big.txt", strings.Repeat("y", 2048))
	r = prosecheck(t, "", "spell", "--config", cfg, f)
	if r.code != 3 || !strings.Contains(r.stderr, "2 KiB") || !strings.Contains(r.stderr, "input limit") {
		t.Errorf("file over the limit: exit %d: %s", r.code, r.stderr)
	}
	// A finding's file is input too: the same guard applies after the
	// record stream is read, rather than skipping it as a stale file.
	file := write(t, "finding.md", strings.Repeat("z", 2048))
	rec := `{"kind":"finding","id":"F-1","title":"x","severity":"low","targets":[],"path":"finding.md","lines":{"file":"` + file + `"}}`
	r = prosecheck(t, rec+"\n", "spell", "--config", cfg)
	if r.code != 3 || !strings.Contains(r.stderr, "input limit") || strings.Contains(r.stderr, "skipped") {
		t.Errorf("finding file over the limit: exit %d: %s", r.code, r.stderr)
	}
}
