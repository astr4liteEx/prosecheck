package doc

import (
	"errors"
	"os"
	"strings"

	"github.com/astr4liteEx/report/sdk"
)

// ErrNoFile is an report record that doesn't name its file: one read without
// --lines.
var ErrNoFile = errors.New("the record names no file; read it with --lines")

// FromItem is an report finding or page read with --lines, as a Markdown
// document: the file report names, under path (the record's report-relative
// path), with its title as a piece where the frontmatter holds it. A file
// that's gone since report listed it is an os.ErrNotExist error.
func FromItem(path, id, rev, title string, l *sdk.Lines) (*Doc, error) {
	return FromItemRead(path, id, rev, title, l, os.ReadFile)
}

// FromItemRead is FromItem with read for the file's bytes, so a caller with
// a whole-input limit can refuse an oversized file before reading it. read
// gets the absolute path report named.
func FromItemRead(path, id, rev, title string, l *sdk.Lines, read func(string) ([]byte, error)) (*Doc, error) {
	if l == nil || l.File == "" {
		return nil, ErrNoFile
	}
	b, err := read(l.File)
	if err != nil {
		return nil, err
	}
	d := &Doc{Path: path, File: l.File, ID: id, Rev: rev, Text: b, Markdown: IsMarkdownName(l.File)}
	if pos, ok := l.Keys["title"]; ok && title != "" && pos.Line > 0 {
		line := d.Line(pos.Line)
		d.Pieces = append(d.Pieces, Piece{Text: title, Line: pos.Line, Col: findIn(line, title, strings.Index(line, ":")+1)})
	}
	return d, nil
}

// AddCaptions adds the captions of the document's images, from report evidence
// records (report evidence get), as pieces: each image link in the body with
// text, owned by the document's ID.
func (d *Doc) AddCaptions(ev []sdk.Evidence) {
	for _, e := range ev {
		owner := e.Finding
		if owner == "" {
			owner = e.Page
		}
		if d.ID == "" || owner != d.ID || e.Source != sdk.SourceBody || !e.Image || strings.TrimSpace(e.Text) == "" || e.Line == 0 {
			continue
		}
		col := 0
		if i := strings.Index(d.Line(e.Line), "!["+e.Text+"]("); i >= 0 {
			col = i + 3
		}
		d.Pieces = append(d.Pieces, Piece{Text: e.Text, Line: e.Line, Col: col})
	}
}

// findIn is the 1-based byte column of text in line at or after from, or 0.
func findIn(line, text string, from int) int {
	if from < 0 || from > len(line) {
		return 0
	}
	if i := strings.Index(line[from:], text); i >= 0 {
		return from + i + 1
	}
	return 0
}
