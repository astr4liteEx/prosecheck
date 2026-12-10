// Package redact masks what a document shouldn't share: secrets (found by
// the secrets check's betterleaks rules), and on request client terms and
// hosts. It works on a batch of texts at once, with one betterleaks call,
// and returns the texts with every change and where it was made.
//
// Every change is placed against the original bytes and applied in one
// pass, so a mask never shifts another. Where changes overlap, a secret
// wins over a term or host, then the earlier and longer one.
package redact

import (
	"bytes"
	"context"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/astr4liteEx/prosecheck/backend"
	"github.com/astr4liteEx/prosecheck/secrets"
)

// Kinds of change.
const (
	KindSecret = "secret"
	KindTerm   = "term"
	KindHost   = "host"
)

// ClientLabel replaces a term given without a label.
const ClientLabel = "[CLIENT]"

// Term is a word or phrase to replace, matched whole and in any case.
type Term struct {
	Term  string
	Label string // ClientLabel when empty
}

// Options say what to mask besides secrets.
type Options struct {
	Terms []Term
	// Hosts are host names, IPs and CIDR ranges to pseudonymise. A name
	// covers its subdomains (web.acme.local for acme.local), and an IP
	// literal in a range is renamed too.
	Hosts []string
	// Keep are substrings never changed, such as file paths a document
	// links to: masking a client name inside one would break the link.
	Keep []string
}

// Change is one replacement.
type Change struct {
	Input      int    // the index of the text it's in
	Kind       string // KindSecret, KindTerm or KindHost
	Rule       string // the betterleaks rule, for a secret
	Start, End int    // bytes of the original text replaced, End exclusive
	// Line, Column and EndColumn place it in the original text: 1-based,
	// columns in bytes, EndColumn inclusive and on Line's line only.
	Line, Column, EndColumn int
	With                    string // the replacement
	// Was is what was replaced, for a host (not secret), else a masked
	// preview: never print a secret or a client term in full.
	Was string
}

// Mask is a secret's replacement: identical for every copy of it.
func Mask(rule string) string { return "[REDACTED:" + rule + "]" }

// Redact returns texts with secrets masked, and terms and hosts replaced
// as o asks, and the changes made, by input then position. Each text's
// host and IP names are consistent across the whole batch: the first host
// in o.Hosts is host-1 (or ip-1, net-1) everywhere.
func Redact(ctx context.Context, b *backend.Backend, texts [][]byte, o Options) ([][]byte, []Change, error) {
	leaks, err := secrets.Scan(ctx, b, texts, nil)
	if err != nil {
		return nil, nil, err
	}
	out, changes := plan(texts, leaks, o)
	return out, changes, nil
}

// plan places every change against the original texts and applies them.
func plan(texts [][]byte, leaks []secrets.Leak, o Options) ([][]byte, []Change) {
	var all []Change
	for _, l := range leaks {
		t := texts[l.Input]
		start, end := l.Start, l.End
		// The match can be wider than the secret (a whole header line);
		// mask only the secret, unless it was decoded and so isn't there.
		if i := bytes.Index(t[start:end], []byte(l.Secret)); !l.Encoded && l.Secret != "" && i >= 0 {
			start, end = start+i, start+i+len(l.Secret)
		}
		all = append(all, Change{Input: l.Input, Kind: KindSecret, Rule: l.Rule, Start: start, End: end, With: Mask(l.Rule), Was: secrets.Preview(string(t[start:end]))})
	}
	hosts := NewHosts(o.Hosts)
	for i, t := range texts {
		all = append(all, terms(i, t, o.Terms)...)
		all = append(all, hosts.find(i, t)...)
	}

	out := make([][]byte, len(texts))
	var kept []Change
	for i, t := range texts {
		var mine []Change
		for _, c := range all {
			if c.Input == i {
				mine = append(mine, c)
			}
		}
		mine = settle(mine, keepRanges(t, o.Keep))
		var b []byte
		at := 0
		for _, c := range mine {
			b = append(append(b, t[at:c.Start]...), c.With...)
			at = c.End
			c.Line, c.Column = secrets.LineCol(t, c.Start)
			if el, ec := secrets.LineCol(t, c.End-1); el == c.Line {
				c.EndColumn = ec
			}
			kept = append(kept, c)
		}
		if at == 0 {
			out[i] = t
		} else {
			out[i] = append(b, t[at:]...)
		}
	}
	return out, kept
}

// settle orders changes and drops those that overlap a better one or a
// kept range: a secret over anything else, then the earlier, then the
// longer.
func settle(cs []Change, keep [][2]int) []Change {
	rank := func(c Change) int {
		if c.Kind == KindSecret {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(cs, func(a, b Change) int {
		if r := rank(a) - rank(b); r != 0 {
			return r
		}
		if a.Start != b.Start {
			return a.Start - b.Start
		}
		return (b.End - b.Start) - (a.End - a.Start)
	})
	var taken [][2]int
	overlaps := func(c Change, rs [][2]int) bool {
		for _, r := range rs {
			if c.Start < r[1] && r[0] < c.End {
				return true
			}
		}
		return false
	}
	var out []Change
	for _, c := range cs {
		if overlaps(c, taken) || (c.Kind != KindSecret && overlaps(c, keep)) {
			continue
		}
		taken = append(taken, [2]int{c.Start, c.End})
		out = append(out, c)
	}
	slices.SortFunc(out, func(a, b Change) int { return a.Start - b.Start })
	return out
}

// keepRanges are where the kept substrings sit in t.
func keepRanges(t []byte, keep []string) [][2]int {
	var rs [][2]int
	for _, k := range keep {
		if k == "" {
			continue
		}
		for at := 0; ; {
			i := bytes.Index(t[at:], []byte(k))
			if i < 0 {
				break
			}
			rs = append(rs, [2]int{at + i, at + i + len(k)})
			at += i + len(k)
		}
	}
	return rs
}

// terms finds each term in t, whole and in any case.
func terms(input int, t []byte, ts []Term) []Change {
	lower := asciiLower(t)
	var out []Change
	for _, term := range ts {
		w := asciiLower([]byte(strings.TrimSpace(term.Term)))
		if len(w) == 0 {
			continue
		}
		label := term.Label
		if label == "" {
			label = ClientLabel
		}
		for at := 0; ; {
			i := bytes.Index(lower[at:], w)
			if i < 0 {
				break
			}
			s, e := at+i, at+i+len(w)
			at = s + 1
			if wordByte(t, s-1, true) || wordByte(t, e, false) {
				continue
			}
			out = append(out, Change{Input: input, Kind: KindTerm, Start: s, End: e, With: label, Was: fmt.Sprintf("a term (%d chars)", utf8.RuneCount(t[s:e]))})
		}
	}
	return out
}

// wordByte reports whether the rune ending (before) or starting at i is a
// letter or digit, so a match there isn't a whole word.
func wordByte(t []byte, i int, before bool) bool {
	if i < 0 || i >= len(t) {
		return false
	}
	var r rune
	if before {
		r, _ = utf8.DecodeLastRune(t[:i+1])
	} else {
		r, _ = utf8.DecodeRune(t[i:])
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_'
}

// asciiLower lowercases ASCII letters only, so byte offsets stay put.
func asciiLower(t []byte) []byte {
	b := slices.Clone(t)
	for i, c := range b {
		if 'A' <= c && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return b
}

// Hosts names hosts consistently: host-1, ip-1, net-1, in the order first
// seen.
type Hosts struct {
	names  map[string]string // lowercased original to pseudonym
	order  []string          // originals, longest first, for finding
	ranges []netip.Prefix
	counts map[string]int
}

// NewHosts names the hosts given, in order.
func NewHosts(hosts []string) *Hosts {
	h := &Hosts{names: map[string]string{}, counts: map[string]int{}}
	for _, s := range hosts {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if p, err := netip.ParsePrefix(s); err == nil {
			h.ranges = append(h.ranges, p.Masked())
		}
		h.Name(s)
	}
	return h
}

// Name is the pseudonym for host, given one if it has none yet.
func (h *Hosts) Name(host string) string {
	key := strings.ToLower(host)
	if n, ok := h.names[key]; ok {
		return n
	}
	kind := "host"
	if _, err := netip.ParseAddr(host); err == nil {
		kind = "ip"
	} else if _, err := netip.ParsePrefix(host); err == nil {
		kind = "net"
	}
	h.counts[kind]++
	n := fmt.Sprintf("%s-%d", kind, h.counts[kind])
	h.names[key] = n
	h.order = append(h.order, key)
	slices.SortStableFunc(h.order, func(a, b string) int { return len(b) - len(a) })
	return n
}

// Known reports host's pseudonym, if it has one.
func (h *Hosts) Known(host string) (string, bool) {
	n, ok := h.names[strings.ToLower(host)]
	return n, ok
}

var ipLiteral = regexp.MustCompile(`[0-9]{1,3}(?:\.[0-9]{1,3}){3}|[0-9A-Fa-f]{0,4}(?::[0-9A-Fa-f]{0,4}){2,7}`)

// find finds the named hosts in t, and IP literals inside a named range
// (named as they're found).
func (h *Hosts) find(input int, t []byte) []Change {
	if len(h.names) == 0 {
		return nil
	}
	var out []Change
	for _, m := range ipLiteral.FindAllIndex(t, -1) {
		s, e := m[0], m[1]
		a, err := netip.ParseAddr(string(t[s:e]))
		if err != nil || hostByte(t, s-1, true, true) || hostByte(t, e, false, true) {
			continue
		}
		if _, ok := h.Known(a.String()); ok || slices.ContainsFunc(h.ranges, func(p netip.Prefix) bool { return p.Contains(a) }) {
			out = append(out, Change{Input: input, Kind: KindHost, Start: s, End: e, With: h.Name(string(t[s:e])), Was: string(t[s:e])})
		}
	}
	lower := asciiLower(t)
	for _, key := range slices.Clone(h.order) {
		_, isIP := netip.ParseAddr(key)
		if isIP == nil {
			continue // IP literals are found above
		}
		for at := 0; ; {
			i := bytes.Index(lower[at:], []byte(key))
			if i < 0 {
				break
			}
			s, e := at+i, at+i+len(key)
			at = s + 1
			if hostByte(t, s-1, true, false) || hostByte(t, e, false, false) {
				continue
			}
			out = append(out, Change{Input: input, Kind: KindHost, Start: s, End: e, With: h.names[key], Was: string(t[s:e])})
		}
	}
	return out
}

// hostByte reports whether the byte at i continues a host name or IP, so
// a match there isn't the whole host. A dot before a name is a subdomain,
// which is renamed with it; a dot after one ends a sentence unless a name
// character follows.
func hostByte(t []byte, i int, before, ip bool) bool {
	if i < 0 || i >= len(t) {
		return false
	}
	name := func(c byte) bool {
		return c == '-' || c == '_' || '0' <= c && c <= '9' || 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
	}
	c := t[i]
	if c == '.' {
		if before {
			return ip
		}
		return i+1 < len(t) && name(t[i+1])
	}
	if ip && c == ':' {
		// 10.0.0.5:443 is a port, but 2001:db8:: runs on.
		return i+1 < len(t) && strings.ContainsRune("abcdefABCDEF", rune(t[i+1]))
	}
	return name(c)
}
