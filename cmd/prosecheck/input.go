package main

import (
	"bytes"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/astr4liteEx/report/sdk"

	"github.com/astr4liteEx/prosecheck/doc"
	"github.com/astr4liteEx/prosecheck/problems"
	runnerpkg "github.com/astr4liteEx/prosecheck/runner"
)

// input is everything a run reads.
type input struct {
	docs []*doc.Doc
	// evidence are the report evidence records read, for captions and (in
	// secrets) text evidence.
	evidence []sdk.Evidence
	// records is set when any source was report records.
	records bool
}

// read reads the files given, else stdin. In records mode every record is
// passed through to stdout as read (unless pass is false or the output is
// a table), so a check sits in a chain like any filter. A non-negative code
// means stop with it.
func (r *runner) read(pass bool) (*input, int) {
	in := &input{}
	sources := r.files
	if len(sources) == 0 {
		if f, ok := r.stdin.(*os.File); ok && isTerminal(f) {
			r.out.Notice("no input: give files, or pipe text, Markdown or report records\nusage: %s", r.check.usage)
			return nil, problems.ExitUsage
		}
		sources = []string{"-"}
	}
	pass = pass && r.out.Records()
	limit := runnerpkg.NewLimit(r.maxInput())
	for _, src := range sources {
		name := src
		if src == "-" {
			if name = r.get("name"); name == "" {
				name = "-"
			}
		}
		var b []byte
		var err error
		if src == "-" {
			b, err = limit.ReadAll(r.stdin, name)
		} else {
			b, err = limit.ReadFile(src)
		}
		if err != nil {
			return nil, r.out.Fail("%v", err)
		}
		file := ""
		if src != "-" {
			file, _ = filepath.Abs(src)
		}
		switch r.format(src, name, b) {
		case inRecords:
			in.records = true
			if code := r.readRecords(in, name, b, pass, limit); code >= 0 {
				return nil, code
			}
		case inMarkdown:
			in.docs = append(in.docs, &doc.Doc{Path: name, File: file, Text: b, Markdown: true})
		default:
			in.docs = append(in.docs, &doc.Doc{Path: name, File: file, Text: b})
		}
	}
	for _, d := range in.docs {
		d.AddCaptions(in.evidence)
	}
	r.src.add(in.docs...)
	// A chain of plain files (prosecheck lint a.md | prosecheck spell) hands the
	// next check only problem records: say so rather than pass silently.
	if in.records && len(in.docs) == 0 && (len(in.evidence) == 0 || !r.check.evidence) {
		r.out.Notice("nothing to check: the records hold no finding or page read with --lines (only report records chain; check plain files with prosecheck all)")
	}
	return in, -1
}

// format is how to read a source: --input, else by the file's extension
// (.md and the like are Markdown, .jsonl records), else, for stdin, records
// when it starts with a JSON object, else by --name's extension, else text.
func (r *runner) format(src, name string, b []byte) string {
	if in := r.get("input"); in != "" && in != inAuto {
		return in
	}
	ext := strings.ToLower(filepath.Ext(name))
	switch {
	case ext == ".jsonl" || ext == ".ndjson":
		return inRecords
	case doc.IsMarkdownName(name):
		return inMarkdown
	case src == "-" && bytes.HasPrefix(bytes.TrimLeft(b, " \t\r\n"), []byte("{")):
		return inRecords
	}
	return inText
}

// readRecords reads an report record stream: finding and page records read
// with --lines become Markdown documents from the files they name (their
// path and rev carried onto problems), and evidence records give captions
// and text evidence. Every record is passed through when pass is set; a
// line that isn't a record is reported and dropped, and the run exits 1.
func (r *runner) readRecords(in *input, name string, b []byte, pass bool, limit *runnerpkg.Limit) int {
	for rec, err := range sdk.Records(bytes.NewReader(b)) {
		if le, ok := errors.AsType[*sdk.LineError](err); ok {
			// report's form: an error problem at the line (exit 1).
			r.out.Add(sdk.Problem{Path: name, Line: le.Line, Rule: "input", Level: sdk.Error, Message: fmt.Sprintf("not a record: %v", le.Err)})
			continue
		}
		if err != nil {
			r.out.Notice("%s: %v", name, err)
			r.failed++
			return -1
		}
		if pass {
			r.stdout.Write(append(rec.Raw, '\n'))
		}
		switch rec.Kind {
		case sdk.KindFinding:
			var f sdk.Finding
			if json.Unmarshal(rec.Raw, &f) != nil {
				r.badRecord(name, rec)
				continue
			}
			if code := r.addItem(in, f.ID, f.Path, f.Rev, f.Title, f.Lines, limit); code >= 0 {
				return code
			}
		case sdk.KindPage:
			var p sdk.Page
			if json.Unmarshal(rec.Raw, &p) != nil {
				r.badRecord(name, rec)
				continue
			}
			if code := r.addItem(in, p.ID, p.Path, p.Rev, p.Title, p.Lines, limit); code >= 0 {
				return code
			}
		case sdk.KindEvidence:
			var e sdk.Evidence
			if json.Unmarshal(rec.Raw, &e) != nil {
				r.badRecord(name, rec)
				continue
			}
			in.evidence = append(in.evidence, e)
		}
	}
	return -1
}

func (r *runner) badRecord(name string, rec sdk.Rec) {
	r.out.Notice("%s:%d: a %s record prosecheck can't read", name, rec.Line, rec.Kind)
	r.failed++
}

// addItem adds a finding or page as the document its file holds.
func (r *runner) addItem(in *input, id, path, rev, title string, l *sdk.Lines, limit *runnerpkg.Limit) int {
	label := id
	if label == "" {
		label = path
	}
	if path == "" && l != nil {
		path = l.File
	}
	d, err := doc.FromItemRead(path, id, rev, title, l, limit.ReadFile)
	switch {
	case errors.Is(err, doc.ErrNoFile):
		r.out.Notice("skipped %s: %v (report finding get --json --lines)", label, err)
	case errors.Is(err, os.ErrNotExist):
		r.out.Notice("skipped %s: %s is gone", label, l.File)
	case err != nil:
		if _, tooLarge := errors.AsType[*runnerpkg.TooLarge](err); tooLarge {
			return r.out.Fail("%v", err)
		}
		r.out.Notice("skipped %s: %v", label, err)
		r.failed++
	default:
		in.docs = append(in.docs, d)
	}
	return -1
}

func isTerminal(f *os.File) bool { return problems.IsTerminal(f) }
