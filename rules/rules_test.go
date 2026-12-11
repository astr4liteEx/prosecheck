package rules

import "testing"

func TestValid(t *testing.T) {
	valid := []string{
		"lint/MD033",
		"spell/SpellCheck",
		"style/report.Terms",
		"secrets/generic-api-key",
		"report-lint/MD033",
		"input",
		"redact/generic-api-key",
		"redact/term",
		"redact/host",
	}
	for _, r := range valid {
		if !Valid(r) {
			t.Errorf("Valid(%q) = false", r)
		}
	}
	invalid := []string{"", "lint/", "/MD033", "lint/MD 033", "lint/MD033/x", "lint\t/MD033", "input/", "redact/"}
	for _, r := range invalid {
		if Valid(r) {
			t.Errorf("Valid(%q) = true", r)
		}
	}
}

func TestSplit(t *testing.T) {
	for _, c := range []struct {
		rule, surface, id string
	}{
		{"lint/MD033", "lint", "MD033"},
		{"redact/term", "redact", "term"},
		{"input", "", "input"},
	} {
		surface, id, ok := Split(c.rule)
		if !ok || surface != c.surface || id != c.id {
			t.Errorf("Split(%q) = %q, %q, %v", c.rule, surface, id, ok)
		}
	}
}

func TestJoin(t *testing.T) {
	for _, c := range []struct{ surface, id, want string }{
		{"lint", "MD033", "lint/MD033"},
		{"lint", "lint/MD033", "lint/MD033"},
		{"", "MD033", "MD033"},
		{"lint", "", ""},
		{"secrets", "input", "input"},
		{"secrets", "redact/term", "redact/term"},
	} {
		if got := Join(c.surface, c.id); got != c.want {
			t.Errorf("Join(%q, %q) = %q, want %q", c.surface, c.id, got, c.want)
		}
	}
}

func TestException(t *testing.T) {
	for r, want := range map[string]bool{
		"input": true, "redact/term": true, "redact/host": true,
		"lint/MD033": false, "secrets/inlineAllow": false,
	} {
		if got := Exception(r); got != want {
			t.Errorf("Exception(%q) = %v, want %v", r, got, want)
		}
	}
}
