// Package rules defines prosecheck's public rule-name grammar.
//
// A rule is <surface>/<id>: the surface names the host command or check
// (prosecheck, lint, report-lint) and the id is the backend's rule name or
// an id prosecheck owns. Two exceptions are part of the grammar and stay
// valid:
//
//	input          a malformed input line, which has no check surface
//	redact/<name>  a redact --dry-run change: a secret rule, term or host
//
// Settings filters may use the full name or the short id, as they always
// have; exporting the grammar does not rename an existing rule.
package rules

import "strings"

// Input is the unprefixed rule a malformed input line gets.
const Input = "input"

// Redact is the surface redact --dry-run uses.
const Redact = "redact"

// Split splits a valid rule into its surface and id. For the unprefixed
// input exception the surface is empty. It reports false for a name that
// isn't in the grammar.
func Split(rule string) (surface, id string, ok bool) {
	if rule == Input {
		return "", Input, true
	}
	surface, id, found := strings.Cut(rule, "/")
	if !found || surface == "" || id == "" || strings.ContainsAny(rule, " \t\r\n") || strings.Contains(id, "/") {
		return "", "", false
	}
	return surface, id, true
}

// Valid reports whether rule is in the grammar: a <surface>/<id> name, or
// one of the two documented exceptions.
func Valid(rule string) bool {
	_, _, ok := Split(rule)
	return ok
}

// Exception reports whether rule is one of the two unprefixed or
// redact-prefixed exceptions rather than a check rule.
func Exception(rule string) bool {
	return rule == Input || strings.HasPrefix(rule, Redact+"/")
}

// Join prefixes id with surface, unless it already carries that surface or
// is one of the documented exceptions. Prefixing is idempotent.
func Join(surface, id string) string {
	if surface == "" || id == "" || Exception(id) {
		return id
	}
	if strings.HasPrefix(id, surface+"/") {
		return id
	}
	return surface + "/" + id
}
