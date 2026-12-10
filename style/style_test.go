package style

import (
	"io/fs"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The shipped style is warnings only (a team's style may block; ours
// doesn't), every rule parses, and none checks spelling (spell does).
func TestShippedStyle(t *testing.T) {
	rules, _ := fs.Glob(ShippedFS(), "*.yml")
	if len(rules) < 5 {
		t.Fatalf("rules: %v", rules)
	}
	for _, r := range rules {
		b, _ := fs.ReadFile(ShippedFS(), r)
		var rule struct {
			Extends string `yaml:"extends"`
			Level   string `yaml:"level"`
			Message string `yaml:"message"`
		}
		if err := yaml.Unmarshal(b, &rule); err != nil {
			t.Errorf("%s: %v", r, err)
			continue
		}
		if rule.Level != "warning" || rule.Message == "" || rule.Extends == "" || rule.Extends == "spelling" {
			t.Errorf("%s: %+v", r, rule)
		}
	}
}

func TestValeINI(t *testing.T) {
	got := INI(Options{Styles: []string{"report", "Acme"}, Disable: []string{"style/report.Terms", "report.SQLi", "Acme.Tone"}, Enable: []string{"report.SQLi", "Acme.Passive"}})
	for _, want := range []string{
		"StylesPath = styles\n",
		"MinAlertLevel = warning\n",
		"IgnoredScopes = ~text.frontmatter.title, code, tt\n\n[*.{md,txt}]\n",
		"BasedOnStyles = report, Acme\n",
		"Acme.Passive = YES\nAcme.Tone = NO\nreport.SQLi = YES\nreport.Terms = NO\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ini lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "report.SQLi = NO") {
		t.Errorf("enable didn't win:\n%s", got)
	}
}

func TestUnknownRules(t *testing.T) {
	rules := map[string][]string{"report": {"report.Terms", "report.SQLi"}}
	if key, bad := unknownRules(Options{Disable: []string{"report.Terms", "style/report.Term"}}, rules); key != "disable" || strings.Join(bad, ",") != "report.Term" {
		t.Errorf("%s %v", key, bad)
	}
	if key, bad := unknownRules(Options{Enable: []string{"Acme.Tone"}}, rules); key != "enable" || len(bad) != 1 {
		t.Errorf("%s %v", key, bad)
	}
	if _, bad := unknownRules(Options{Disable: []string{"style/report.SQLi"}}, rules); bad != nil {
		t.Errorf("full name rejected: %v", bad)
	}
}

func TestValeFailure(t *testing.T) {
	got := valeFailure([]byte(`{"Line":6,"Path":".vale.ini","Text":"Style 'Acme' isn't on the StylesPath.","Code":"E201","Span":22}`))
	if got != "E201 Style 'Acme' isn't on the StylesPath." {
		t.Errorf("%q", got)
	}
}
