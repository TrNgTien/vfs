package goparser

import (
	"bytes"
	"fmt"
	"go/ast"
	goparser "go/parser"
	"go/printer"
	"go/token"
	"strings"

	"github.com/TrNgTien/vfs/internal/parser/sig"
)

// ExtractSymbols parses a Go source file and returns the signatures of its
// functions, methods and types with bodies stripped, plus constants and
// exported variables by name. Non-exported symbols, constants and variables
// are marked SearchOnly.
func ExtractSymbols(filePath string, src []byte) ([]sig.Sig, error) {
	fset := token.NewFileSet()
	file, err := goparser.ParseFile(fset, filePath, src, goparser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", filePath, err)
	}

	var sigs []sig.Sig
	for _, decl := range file.Decls {
		switch d := decl.(type) {
		case *ast.FuncDecl:
			line := fset.Position(d.Pos()).Line
			doc := firstDocLine(d.Doc)
			d.Body, d.Doc = nil, nil
			text, err := printNode(fset, d)
			if err != nil {
				return nil, fmt.Errorf("printing func %s: %w", d.Name.Name, err)
			}
			sigs = append(sigs, sig.Sig{
				Line: line, Text: text, Name: d.Name.Name, Doc: doc,
				SearchOnly: !d.Name.IsExported(),
			})
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				s, err := specSigs(fset, d, spec)
				if err != nil {
					return nil, err
				}
				sigs = append(sigs, s...)
			}
		}
	}

	return sigs, nil
}

func specSigs(fset *token.FileSet, d *ast.GenDecl, spec ast.Spec) ([]sig.Sig, error) {
	switch s := spec.(type) {
	case *ast.TypeSpec:
		text, err := typeText(fset, s)
		if err != nil {
			return nil, fmt.Errorf("printing type %s: %w", s.Name.Name, err)
		}
		return []sig.Sig{{
			Line: fset.Position(s.Name.Pos()).Line, Text: text, Name: s.Name.Name,
			Doc: firstDocLine(s.Doc, d.Doc), SearchOnly: !s.Name.IsExported(),
		}}, nil
	case *ast.ValueSpec:
		var sigs []sig.Sig
		for _, n := range s.Names {
			if n.Name == "_" || (d.Tok == token.VAR && !n.IsExported()) {
				continue
			}
			// The value is left out on purpose: it may be long or sensitive,
			// and the line number already leads to it.
			text := d.Tok.String() + " " + n.Name
			if s.Type != nil {
				typ, err := printNode(fset, s.Type)
				if err != nil {
					return nil, fmt.Errorf("printing %s: %w", n.Name, err)
				}
				text += " " + firstLine(typ)
			}
			sigs = append(sigs, sig.Sig{
				Line: fset.Position(n.Pos()).Line, Text: text, Name: n.Name,
				Doc: firstDocLine(s.Doc, d.Doc), SearchOnly: true,
			})
		}
		return sigs, nil
	}
	return nil, nil
}

func typeText(fset *token.FileSet, s *ast.TypeSpec) (string, error) {
	params := ""
	if s.TypeParams != nil {
		var parts []string
		for _, f := range s.TypeParams.List {
			var names []string
			for _, n := range f.Names {
				names = append(names, n.Name)
			}
			c, err := printNode(fset, f.Type)
			if err != nil {
				return "", err
			}
			parts = append(parts, strings.Join(names, ", ")+" "+c)
		}
		params = "[" + strings.Join(parts, ", ") + "]"
	}
	head := "type " + s.Name.Name + params + " "
	if s.Assign.IsValid() {
		head += "= "
	}
	switch s.Type.(type) {
	case *ast.StructType:
		return head + "struct { ... }", nil
	case *ast.InterfaceType:
		return head + "interface { ... }", nil
	}
	body, err := printNode(fset, s.Type)
	return head + firstLine(body), err
}

func printNode(fset *token.FileSet, node any) (string, error) {
	var buf bytes.Buffer
	err := printer.Fprint(&buf, fset, node)
	return strings.TrimSpace(buf.String()), err
}

func firstDocLine(groups ...*ast.CommentGroup) string {
	for _, g := range groups {
		if t := firstLine(strings.TrimSpace(g.Text())); t != "" {
			return t
		}
	}
	return ""
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}
