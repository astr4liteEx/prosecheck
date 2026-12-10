// Package doc is what every prosecheck check reads: a document, which is a
// text and the name its problems carry, and is either Markdown or plain
// text. Documents come from files, from stdin, or from report records (a
// finding or page read with --lines, which names its file).
//
// A check never reads a document's file itself: it stages each document's
// text under a neutral name in the backend's throwaway folder, so nothing
// near the original (a .rumdl.toml, a .vale.ini, a .gitleaksignore) can
// change what it reports.
package doc

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Doc is one document to check.
type Doc struct {
	// Path is what problems name: the path as given, a report-relative
	// path from an report record, or "-" for stdin.
	Path string
	// Text is the whole content.
	Text []byte
	// Markdown is set for Markdown; plain text otherwise. lint treats every
	// document as Markdown.
	Markdown bool
	// Rev is copied onto every problem in the document: an report record's
	// rev, so the problem can be acted on with --if-rev. Empty for files.
	Rev string
	// File is the document's file on disk, absolute, when it has one. A
	// check whose rules look at the file's surroundings (lint's relative
	// link check) passes it instead of a staged copy.
	File string
	// ID is the report finding or page ID, when the document is one.
	ID string
	// Pieces are prose a Markdown check would skip but a reader sees: an
	// report finding's title and its image captions. spell checks them.
	Pieces []Piece

	// lines is Text split, made once on first use; checks may share a
	// document across goroutines (prosecheck all).
	lines     []string
	linesOnce sync.Once
}

// Piece is a span of prose outside a document's body, and where it sits in
// it: a 1-based line, and the 1-based byte column the text starts at (0
// when unknown, so problems in it get the line only).
type Piece struct {
	Text      string
	Line, Col int
}

// Line is the document's nth line (1-based) without its line ending, or ""
// when it has none.
func (d *Doc) Line(n int) string {
	d.linesOnce.Do(func() { d.lines = strings.Split(string(d.Text), "\n") })
	if n < 1 || n > len(d.lines) {
		return ""
	}
	return strings.TrimSuffix(d.lines[n-1], "\r")
}

// Span is the text a problem at line, column and end column points at (the
// whole line when the columns don't fit it).
func (d *Doc) Span(line, col, end int) string {
	l := d.Line(line)
	if col > 0 && end >= col && end <= len(l) {
		return l[col-1 : end]
	}
	return l
}

// IsMarkdownName reports whether a file name says Markdown.
func IsMarkdownName(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	}
	return false
}

// Read reads a file as a document named path, Markdown by its extension.
func Read(path string) (*Doc, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	abs, _ := filepath.Abs(path)
	return &Doc{Path: path, File: abs, Text: b, Markdown: IsMarkdownName(path)}, nil
}

// StageName is the neutral name document i gets in a backend's working
// folder: in/<i>.md or in/<i>.txt.
func StageName(i int, d *Doc) string {
	ext := ".txt"
	if d.Markdown {
		ext = ".md"
	}
	return filepath.Join("in", strconv.Itoa(i)+ext)
}

// Stage writes every document into dir under its StageName.
func Stage(dir string, docs []*Doc) error {
	if err := os.MkdirAll(filepath.Join(dir, "in"), 0o700); err != nil {
		return err
	}
	for i, d := range docs {
		if err := os.WriteFile(filepath.Join(dir, StageName(i, d)), d.Text, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// Index is the document a staged path names (as a backend reports it,
// absolute or relative), or -1.
func Index(staged string, docs int) int {
	base := filepath.Base(staged)
	name := strings.TrimSuffix(strings.TrimSuffix(base, ".md"), ".txt")
	i, err := strconv.Atoi(name)
	if err != nil || i < 0 || i >= docs || filepath.Base(filepath.Dir(staged)) != "in" {
		return -1
	}
	return i
}

// Bad is a setting a check can't work with: an unknown rule, a style with
// no folder, an option the backend rejects. Key is its path below the
// check's own settings ([options MD007 indent]); the caller names the file
// and the section it came from.
type Bad struct {
	Key     []string
	Problem string
}

func (e *Bad) Error() string {
	return fmt.Sprintf("%s: %s", strings.Join(e.Key, "."), e.Problem)
}

// ByteColumn turns a 1-based column counted in code points, as most
// backends give it, into the 1-based byte column problems use. A column
// past the end of the line maps past its last byte.
func ByteColumn(line string, col int) int {
	if col <= 1 {
		return col
	}
	b, n := 0, 1
	for b < len(line) && n < col {
		_, size := utf8.DecodeRuneInString(line[b:])
		b += size
		n++
	}
	return b + 1 + (col - n)
}

// FirstLine is the first non-blank line of b, trimmed, or "no output".
// Lines starting with one of skip are passed over.
func FirstLine(b []byte, skip ...string) string {
next:
	for l := range strings.Lines(string(b)) {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		for _, s := range skip {
			if strings.HasPrefix(l, s) {
				continue next
			}
		}
		return l
	}
	return "no output"
}
