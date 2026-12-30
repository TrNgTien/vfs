package tsparser

import (
	"fmt"
	"strings"
	"sync"

	"github.com/TrNgTien/vfs/internal/parser/sig"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
	tree_sitter_javascript "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	tree_sitter_typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

type Lang int

const (
	LangJS Lang = iota
	LangTS
	LangTSX
)

var (
	tsLangOnce [3]sync.Once
	tsLangs    [3]*tree_sitter.Language
)

func LangForExt(ext string) (Lang, bool) {
	switch ext {
	case ".js", ".mjs", ".cjs":
		return LangJS, true
	case ".ts", ".mts", ".cts":
		return LangTS, true
	case ".jsx", ".tsx":
		return LangTSX, true
	default:
		return 0, false
	}
}

func newLanguage(lang Lang) *tree_sitter.Language {
	tsLangOnce[lang].Do(func() {
		switch lang {
		case LangTS:
			tsLangs[lang] = tree_sitter.NewLanguage(tree_sitter_typescript.LanguageTypescript())
		case LangTSX:
			tsLangs[lang] = tree_sitter.NewLanguage(tree_sitter_typescript.LanguageTSX())
		default:
			tsLangs[lang] = tree_sitter.NewLanguage(tree_sitter_javascript.Language())
		}
	})
	return tsLangs[lang]
}

// ExtractSymbols parses a JS/TS source file and returns signatures of exported
// functions, classes, interfaces, types, and const/let/var declarations.
// Non-exported top-level symbols and the methods of top-level classes are
// included too, marked SearchOnly.
func ExtractSymbols(filePath string, src []byte, lang Lang) ([]sig.Sig, error) {
	parser := tree_sitter.NewParser()
	defer parser.Close()

	if err := parser.SetLanguage(newLanguage(lang)); err != nil {
		return nil, fmt.Errorf("setting language for %s: %w", filePath, err)
	}

	tree := parser.Parse(src, nil)
	if tree == nil {
		return nil, fmt.Errorf("failed to parse %s", filePath)
	}
	defer tree.Close()

	root := tree.RootNode()
	var sigs []sig.Sig
	doc := ""

	for i := uint(0); i < root.ChildCount(); i++ {
		child := root.Child(i)
		if child == nil {
			continue
		}
		if child.Kind() == "comment" {
			doc = commentLine(child.Utf8Text(src))
			continue
		}

		decl := child
		exported := child.Kind() == "export_statement"
		text := ""
		if exported {
			text = extractExportStatement(child, src)
			if d := child.ChildByFieldName("declaration"); d != nil {
				decl = d
			}
		} else {
			text = extractLocal(child, src)
		}
		if text != "" {
			sigs = append(sigs, sig.Sig{
				Line:       int(child.StartPosition().Row) + 1,
				Text:       text,
				Name:       declName(decl, src),
				Doc:        doc,
				SearchOnly: !exported,
			})
		}
		sigs = append(sigs, classMethods(decl, src)...)
		doc = ""
	}

	return sigs, nil
}

// extractLocal formats a non-exported top-level declaration. Variables are
// kept only when they hold a function or look like a constant, which leaves
// out the noise of `const x = require("x")`.
func extractLocal(node *tree_sitter.Node, src []byte) string {
	switch node.Kind() {
	case "function_declaration", "generator_function_declaration":
		return formatFuncDecl(node, src, "")
	case "class_declaration":
		return formatClassDecl(node, src, "")
	case "abstract_class_declaration":
		return formatClassDecl(node, src, "abstract ")
	case "interface_declaration":
		return formatInterfaceDecl(node, src, "")
	case "type_alias_declaration":
		return strings.TrimSpace(firstLine(node.Utf8Text(src)))
	case "enum_declaration":
		return formatEnumDecl(node, src, "")
	case "lexical_declaration", "variable_declaration":
		v := findChild(node, "variable_declarator")
		if v == nil {
			return ""
		}
		if fn := v.ChildByFieldName("value"); isFuncNode(fn) {
			return textBeforeBody(node, fn, src)
		}
		if name := declName(node, src); isUpperSnakeCase(name) {
			// The value is left out on purpose: it may be long or sensitive.
			return node.Child(0).Utf8Text(src) + " " + name
		}
	case "expression_statement":
		// CommonJS: exports.name = function (...) { ... }
		a := findChild(node, "assignment_expression")
		if a == nil {
			return ""
		}
		if fn := a.ChildByFieldName("right"); isFuncNode(fn) {
			return textBeforeBody(a, fn, src)
		}
	}
	return ""
}

// textBeforeBody returns the text of node up to the body of fn, a function
// inside it. The body may be a bare expression, as in `x => x + 1`.
func textBeforeBody(node, fn *tree_sitter.Node, src []byte) string {
	body := fn.ChildByFieldName("body")
	if body == nil {
		return ""
	}
	return strings.TrimSpace(string(src[node.StartByte():body.StartByte()])) + " { ... }"
}

func isFuncNode(n *tree_sitter.Node) bool {
	if n == nil {
		return false
	}
	switch n.Kind() {
	case "arrow_function", "function_expression", "generator_function":
		return true
	}
	return false
}

// declName returns the symbol name introduced by a top-level declaration.
func declName(node *tree_sitter.Node, src []byte) string {
	switch node.Kind() {
	case "lexical_declaration", "variable_declaration":
		if v := findChild(node, "variable_declarator"); v != nil {
			node = v
		}
	case "expression_statement":
		if a := findChild(node, "assignment_expression"); a != nil {
			if left := a.ChildByFieldName("left"); left != nil {
				text := left.Utf8Text(src)
				return text[strings.LastIndexByte(text, '.')+1:]
			}
		}
	}
	if n := node.ChildByFieldName("name"); n != nil {
		return n.Utf8Text(src)
	}
	return ""
}

// classMethods returns the methods of a class declaration, marked SearchOnly.
func classMethods(class *tree_sitter.Node, src []byte) []sig.Sig {
	if class.Kind() != "class_declaration" && class.Kind() != "abstract_class_declaration" {
		return nil
	}
	body := class.ChildByFieldName("body")
	if body == nil {
		return nil
	}
	owner := declName(class, src)
	var sigs []sig.Sig
	doc := ""
	for i := uint(0); i < body.ChildCount(); i++ {
		m := body.Child(i)
		if m == nil {
			continue
		}
		switch m.Kind() {
		case "comment":
			doc = commentLine(m.Utf8Text(src))
			continue
		case "method_definition":
			text := m.Utf8Text(src)
			if b := m.ChildByFieldName("body"); b != nil {
				text = text[:b.StartByte()-m.StartByte()]
			}
			sigs = append(sigs, sig.Sig{
				Line:       int(m.StartPosition().Row) + 1,
				Text:       owner + ": " + strings.TrimSpace(text) + " { ... }",
				Name:       declName(m, src),
				Doc:        doc,
				SearchOnly: true,
			})
		}
		doc = ""
	}
	return sigs
}

// commentLine returns the first line of text inside a // or /* */ comment.
func commentLine(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.Trim(l, " \t\r/*"); l != "" {
			return l
		}
	}
	return ""
}

func isUpperSnakeCase(s string) bool {
	return s != "" && s == strings.ToUpper(s) && s != strings.ToLower(s)
}

func extractExportStatement(node *tree_sitter.Node, src []byte) string {
	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}

		switch child.Kind() {
		case "function_declaration", "generator_function_declaration":
			return formatFuncDecl(child, src, "export ")
		case "class_declaration":
			return formatClassDecl(child, src, "export ")
		case "interface_declaration":
			return formatInterfaceDecl(child, src, "export ")
		case "type_alias_declaration":
			return "export " + strings.TrimSpace(child.Utf8Text(src))
		case "lexical_declaration":
			return formatLexicalDecl(child, src, "export ")
		case "variable_declaration":
			return formatLexicalDecl(child, src, "export ")
		case "abstract_class_declaration":
			return formatClassDecl(child, src, "export abstract ")
		case "enum_declaration":
			return formatEnumDecl(child, src, "export ")
		}
	}

	// "export default ..." or "export { ... }"
	text := node.Utf8Text(src)
	if idx := strings.Index(text, "{"); idx != -1 {
		if end := strings.Index(text, "}"); end > idx {
			return strings.TrimSpace(text[:end+1])
		}
	}

	first := firstLine(text)
	return strings.TrimSpace(first)
}

func formatFuncDecl(node *tree_sitter.Node, src []byte, prefix string) string {
	var name, params, returnType string
	isAsync := false
	isGenerator := node.Kind() == "generator_function_declaration"

	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Kind() {
		case "async":
			isAsync = true
		case "identifier":
			name = child.Utf8Text(src)
		case "formal_parameters":
			params = child.Utf8Text(src)
		case "type_annotation":
			returnType = child.Utf8Text(src)
		}
	}

	var b strings.Builder
	b.WriteString(prefix)
	if isAsync {
		b.WriteString("async ")
	}
	b.WriteString("function")
	if isGenerator {
		b.WriteByte('*')
	}
	if name != "" {
		b.WriteByte(' ')
		b.WriteString(name)
	}

	typeParams := findChild(node, "type_parameters")
	if typeParams != nil {
		b.WriteString(typeParams.Utf8Text(src))
	}

	b.WriteString(params)
	if returnType != "" {
		b.WriteString(returnType)
	}
	return b.String()
}

func formatClassDecl(node *tree_sitter.Node, src []byte, prefix string) string {
	var b strings.Builder
	b.WriteString(prefix)
	b.WriteString("class ")

	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Kind() {
		case "type_identifier", "identifier":
			b.WriteString(child.Utf8Text(src))
		case "type_parameters":
			b.WriteString(child.Utf8Text(src))
		case "class_heritage":
			b.WriteByte(' ')
			b.WriteString(child.Utf8Text(src))
		case "class_body":
			b.WriteString(" { ... }")
			return b.String()
		}
	}
	return b.String()
}

func formatInterfaceDecl(node *tree_sitter.Node, src []byte, prefix string) string {
	var b strings.Builder
	b.WriteString(prefix)
	b.WriteString("interface ")

	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Kind() {
		case "type_identifier", "identifier":
			b.WriteString(child.Utf8Text(src))
		case "type_parameters":
			b.WriteString(child.Utf8Text(src))
		case "extends_type_clause":
			b.WriteByte(' ')
			b.WriteString(child.Utf8Text(src))
		case "object_type", "interface_body":
			b.WriteString(" { ... }")
			return b.String()
		}
	}
	return b.String()
}

func formatEnumDecl(node *tree_sitter.Node, src []byte, prefix string) string {
	var b strings.Builder
	b.WriteString(prefix)
	b.WriteString("enum ")

	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Kind() {
		case "identifier":
			b.WriteString(child.Utf8Text(src))
		case "enum_body":
			b.WriteString(" { ... }")
			return b.String()
		}
	}
	return b.String()
}

func formatLexicalDecl(node *tree_sitter.Node, src []byte, prefix string) string {
	text := node.Utf8Text(src)

	if isArrowOrFuncExpr(text) {
		return prefix + stripFuncBody(text)
	}

	first := firstLine(text)
	if strings.Contains(first, "{") || strings.Contains(first, "[") {
		return prefix + strings.TrimSpace(first) + " ..."
	}
	return prefix + strings.TrimSpace(first)
}

func isArrowOrFuncExpr(text string) bool {
	return strings.Contains(text, "=>") || strings.Contains(text, "function(") || strings.Contains(text, "function (")
}

func stripFuncBody(text string) string {
	depth := 0
	inStr := byte(0)
	for i := 0; i < len(text); i++ {
		c := text[i]
		if inStr != 0 {
			if c == inStr && (i == 0 || text[i-1] != '\\') {
				inStr = 0
			}
			continue
		}
		switch c {
		case '"', '\'', '`':
			inStr = c
		case '{':
			depth++
			if depth == 1 {
				prefix := strings.TrimSpace(text[:i])
				if strings.HasSuffix(prefix, "=>") {
					return prefix + " { ... }"
				}
				return prefix + " { ... }"
			}
		}
	}
	return firstLine(text)
}

func firstLine(s string) string {
	if idx := strings.IndexByte(s, '\n'); idx >= 0 {
		return s[:idx]
	}
	return s
}

func findChild(node *tree_sitter.Node, kind string) *tree_sitter.Node {
	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child != nil && child.Kind() == kind {
			return child
		}
	}
	return nil
}
