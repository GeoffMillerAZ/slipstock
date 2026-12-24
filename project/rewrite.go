package project

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path"
	"strconv"
	"strings"
)

// style is how the kit's bytes were turned into the copy. slipstock itself writes sorted copies with a header.
// Copies that existed before slipstock can have another style, and they keep it.
type style struct {
	header bool // the copy starts with the line that says where it comes from
	sorted bool // the imports were sorted again after the change
	raw    bool // nothing was changed, as in test data and embedded files
}

var styles = []style{{header: true, sorted: true}, {header: true}, {sorted: true}, {}, {raw: true}}

// keeps reports whether an update writes the file in this style again. A Go file without any change was data
// before. When it is part of a copied package now, it needs its imports changed.
func (s style) keeps(file string) bool { return !s.raw || !strings.HasSuffix(file, ".go") }

func header(kit string) string {
	return "// Copied from " + kit + ". Return a fix with: slipstock back " + kit + "\n\n"
}

type rename func(importPath string) (string, bool)

// render turns a kit's file into the project's copy. It proves that the change can be undone exactly.
func render(kitName, name string, original []byte, want style, forward, back rename) ([]byte, error) {
	sorted := want.sorted && canSort(name, original)
	body, err := substitute(name, original, forward)
	if err != nil {
		return nil, err
	}
	if sorted {
		tidy, ok := sortImports(body)
		if undone, err := revertBody(name, tidy, true, back); ok && err == nil && bytes.Equal(undone, original) {
			body = tidy
		} else {
			sorted = false
		}
	}
	if undone, err := revertBody(name, body, sorted, back); err != nil {
		return nil, err
	} else if !bytes.Equal(undone, original) {
		return nil, fmt.Errorf("%s cannot be copied, because changing its imports back does not give the kit's file again", name)
	}
	if want.header && canHead(name, original) {
		body = append([]byte(header(kitName)), body...)
	}
	return body, nil
}

// revert turns a copy, edited or not, into the form it has in the kit. original is the kit's file, or nil
// when the project added the file.
func revert(kitName, name string, original, copied []byte, back rename) ([]byte, error) {
	if strings.HasSuffix(name, ".go") {
		copied = bytes.TrimPrefix(copied, []byte(header(kitName)))
	}
	reference := original
	if reference == nil {
		reference = copied
	}
	return revertBody(name, copied, canSort(name, reference), back)
}

func revertBody(name string, body []byte, sorted bool, back rename) ([]byte, error) {
	undone, err := substitute(name, body, back)
	if err != nil || !sorted || bytes.Equal(undone, body) {
		return undone, err
	}
	if tidy, ok := sortImports(undone); ok {
		return tidy, nil
	}
	return undone, nil
}

func canHead(name string, original []byte) bool {
	return strings.HasSuffix(name, ".go") && !bytes.HasPrefix(original, []byte("\xef\xbb\xbf"))
}

// canSort reports whether the file is Go and its imports are formatted, so formatting them again only
// moves lines that a changed path put in the wrong place.
func canSort(name string, original []byte) bool {
	if !strings.HasSuffix(name, ".go") {
		return false
	}
	tidy, ok := sortImports(original)
	return ok && bytes.Equal(tidy, original)
}

// sortImports formats each group of imports and touches nothing else.
func sortImports(source []byte) ([]byte, bool) {
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, "", source, parser.ImportsOnly|parser.ParseComments)
	if err != nil {
		return nil, false
	}
	const lead = "package p\n\n"
	out := bytes.Clone(source)
	for i := len(f.Decls) - 1; i >= 0; i-- {
		decl, ok := f.Decls[i].(*ast.GenDecl)
		if !ok || !decl.Lparen.IsValid() {
			continue
		}
		start, end := set.PositionFor(decl.Pos(), false).Offset, set.PositionFor(decl.End(), false).Offset
		tidy, err := format.Source([]byte(lead + string(source[start:end]) + "\n"))
		if err != nil {
			return nil, false
		}
		tidy = bytes.TrimSuffix(bytes.TrimPrefix(tidy, []byte(lead)), []byte("\n"))
		out = append(append(bytes.Clone(out[:start]), tidy...), out[end:]...)
	}
	return out, true
}

type span struct {
	start, end int // the path, without its quotes
	path       string
}

// substitute changes import paths and nothing else.
func substitute(name string, source []byte, change rename) ([]byte, error) {
	var spans []span
	var err error
	switch path.Ext(name) {
	case ".go":
		spans, err = goImports(name, source)
	case ".cue":
		spans = cueImports(source)
	default:
		return source, nil
	}
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	last := 0
	for _, s := range spans {
		to, ok := change(s.path)
		if !ok {
			continue
		}
		out.Write(source[last:s.start])
		out.WriteString(to)
		last = s.end
	}
	if last == 0 {
		return source, nil
	}
	out.Write(source[last:])
	return out.Bytes(), nil
}

func goImports(name string, source []byte) ([]span, error) {
	set := token.NewFileSet()
	f, err := parser.ParseFile(set, name, source, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	spans := []span{}
	for _, spec := range f.Imports {
		importPath, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return nil, err
		}
		if importPath != spec.Path.Value[1:len(spec.Path.Value)-1] {
			return nil, errors.New(name + " writes an import path with escapes")
		}
		start := set.PositionFor(spec.Path.Pos(), false).Offset + 1
		spans = append(spans, span{start, start + len(importPath), importPath})
	}
	return spans, nil
}

// cueImports finds the import paths at the top of a CUE file. A path can end in a version and a package
// name, as in "example.com/kit/schema@v0:schema", and the span leaves those out.
func cueImports(source []byte) []span {
	spans := []span{}
	at := 0
	token := func() string {
		for at < len(source) {
			switch c := source[at]; {
			case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ',':
				at++
			case bytes.HasPrefix(source[at:], []byte("//")):
				if end := bytes.IndexByte(source[at:], '\n'); end >= 0 {
					at += end
				} else {
					at = len(source)
				}
			case c == '"':
				start := at
				for at++; at < len(source) && source[at] != '"' && source[at] != '\n'; at++ {
				}
				if at < len(source) {
					at++
				}
				return string(source[start:at])
			case c == '(' || c == ')':
				at++
				return string(c)
			case c == '@':
				// An attribute such as @if(tag) can come before the package line.
				for at < len(source) && source[at] != '\n' {
					at++
				}
			default:
				start := at
				for at < len(source) && !bytes.ContainsRune([]byte(" \t\r\n,\"()"), rune(source[at])) {
					at++
				}
				return string(source[start:at])
			}
		}
		return ""
	}
	add := func(literal string) {
		if len(literal) < 2 || literal[len(literal)-1] != '"' {
			return
		}
		body := literal[1 : len(literal)-1]
		if cut := strings.IndexAny(body, "@:"); cut >= 0 {
			body = body[:cut]
		}
		start := at - len(literal) + 1
		spans = append(spans, span{start, start + len(body), body})
	}
	word := token()
	if word == "package" {
		token()
		word = token()
	}
	for ; word == "import"; word = token() {
		word = token()
		if word != "(" {
			if !strings.HasPrefix(word, `"`) {
				word = token()
			}
			add(word)
			continue
		}
		for word = token(); word != ")" && word != ""; word = token() {
			if strings.HasPrefix(word, `"`) {
				add(word)
			}
		}
	}
	return spans
}
