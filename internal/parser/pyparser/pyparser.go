package pyparser

import (
	"fmt"
	"strings"
	"sync"
	"unicode"

	"github.com/TrNgTien/vfs/internal/parser/sig"
	tree_sitter "github.com/tree-sitter/go-tree-sitter"
	tree_sitter_python "github.com/tree-sitter/tree-sitter-python/bindings/go"
)

var (
	pyLangOnce sync.Once
	pyLang     *tree_sitter.Language
)

func language() *tree_sitter.Language {
	pyLangOnce.Do(func() {
		pyLang = tree_sitter.NewLanguage(tree_sitter_python.Language())
	})
	return pyLang
}

// ExtractSymbols parses a Python source file and returns signatures of
// top-level functions, classes, and module-level UPPER_CASE constants, plus
// the methods of top-level classes. Methods and private names (leading
// underscore) are marked SearchOnly.
func ExtractSymbols(filePath string, src []byte) ([]sig.Sig, error) {
	parser := tree_sitter.NewParser()
	defer parser.Close()

	if err := parser.SetLanguage(language()); err != nil {
		return nil, fmt.Errorf("setting Python language for %s: %w", filePath, err)
	}

	tree := parser.Parse(src, nil)
	if tree == nil {
		return nil, fmt.Errorf("failed to parse %s", filePath)
	}
	defer tree.Close()

	root := tree.RootNode()
	var sigs []sig.Sig

	for i := uint(0); i < root.ChildCount(); i++ {
		child := root.Child(i)
		if child == nil {
			continue
		}
		extracted := extractTopLevel(child, src)
		sigs = append(sigs, extracted...)
	}

	return sigs, nil
}

func extractTopLevel(node *tree_sitter.Node, src []byte) []sig.Sig {
	switch node.Kind() {
	case "function_definition", "class_definition":
		return extractDefinition(node, node, src, "")
	case "decorated_definition":
		return extractDecorated(node, src, "")
	case "expression_statement":
		if name, text := extractConstAssignment(node, src); text != "" {
			return []sig.Sig{{
				Line: int(node.StartPosition().Row) + 1, Text: text, Name: name,
				SearchOnly: strings.HasPrefix(name, "_"),
			}}
		}
	}
	return nil
}

// extractDefinition returns the signature of a function or class, followed by
// the methods of a class. outer is the node whose line is reported: the
// decorated definition when there are decorators, def itself otherwise.
// owner is the enclosing class name, empty at module level.
func extractDefinition(def, outer *tree_sitter.Node, src []byte, owner string) []sig.Sig {
	nameNode := def.ChildByFieldName("name")
	if nameNode == nil {
		return nil
	}
	name := nameNode.Utf8Text(src)
	s := sig.Sig{
		Line:       int(outer.StartPosition().Row) + 1,
		Name:       name,
		Doc:        docstring(def, src),
		SearchOnly: owner != "" || strings.HasPrefix(name, "_"),
	}
	if def.Kind() == "function_definition" {
		s.Text = formatFuncDef(def, src, owner)
		return []sig.Sig{s}
	}

	s.Text = formatClassDef(def, src)
	sigs := []sig.Sig{s}
	body := def.ChildByFieldName("body")
	if owner != "" || body == nil {
		return sigs
	}
	for i := uint(0); i < body.ChildCount(); i++ {
		child := body.Child(i)
		if child == nil {
			continue
		}
		switch child.Kind() {
		case "function_definition":
			sigs = append(sigs, extractDefinition(child, child, src, name)...)
		case "decorated_definition":
			sigs = append(sigs, extractDecorated(child, src, name)...)
		}
	}
	return sigs
}

// docstring returns the first line of the docstring of a function or class.
func docstring(def *tree_sitter.Node, src []byte) string {
	body := def.ChildByFieldName("body")
	if body == nil || body.NamedChildCount() == 0 {
		return ""
	}
	stmt := body.NamedChild(0)
	if stmt == nil || stmt.Kind() != "expression_statement" || stmt.NamedChildCount() == 0 {
		return ""
	}
	str := stmt.NamedChild(0)
	if str == nil || str.Kind() != "string" {
		return ""
	}
	text := strings.TrimSpace(strings.Trim(str.Utf8Text(src), "\"'rRuU"))
	line, _, _ := strings.Cut(text, "\n")
	return strings.TrimSpace(line)
}

func formatFuncDef(node *tree_sitter.Node, src []byte, owner string) string {
	var name, params, returnType string

	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Kind() {
		case "identifier":
			name = child.Utf8Text(src)
		case "parameters":
			params = child.Utf8Text(src)
		case "type":
			returnType = child.Utf8Text(src)
		}
	}

	// tree-sitter-python: "async def foo():" is parsed as a function_definition
	// whose source text starts with "async". Check the raw text prefix.
	fullText := node.Utf8Text(src)
	isAsync := strings.HasPrefix(strings.TrimSpace(fullText), "async ")

	var b strings.Builder
	if isAsync {
		b.WriteString("async ")
	}
	b.WriteString("def ")
	if owner != "" {
		b.WriteString(owner + ".")
	}
	b.WriteString(name)
	b.WriteString(params)
	if returnType != "" {
		b.WriteString(" -> ")
		b.WriteString(returnType)
	}
	return b.String()
}

func formatClassDef(node *tree_sitter.Node, src []byte) string {
	var name string
	var argList string

	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Kind() {
		case "identifier":
			name = child.Utf8Text(src)
		case "argument_list":
			argList = child.Utf8Text(src)
		}
	}

	var b strings.Builder
	b.WriteString("class ")
	b.WriteString(name)
	if argList != "" {
		b.WriteString(argList)
	}
	return b.String()
}

func extractDecorated(node *tree_sitter.Node, src []byte, owner string) []sig.Sig {
	var decorators []string
	var sigs []sig.Sig

	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child == nil {
			continue
		}
		switch child.Kind() {
		case "decorator":
			decorators = append(decorators, strings.TrimSpace(child.Utf8Text(src)))
		case "function_definition", "class_definition":
			sigs = extractDefinition(child, node, src, owner)
		}
	}

	if len(sigs) > 0 {
		sigs[0].Text = strings.Join(decorators, " ") + " " + sigs[0].Text
	}
	return sigs
}

func extractConstAssignment(node *tree_sitter.Node, src []byte) (name, text string) {
	for i := uint(0); i < node.ChildCount(); i++ {
		child := node.Child(i)
		if child == nil || child.Kind() != "assignment" {
			continue
		}

		lhs := child.ChildByFieldName("left")
		if lhs == nil {
			continue
		}
		name := lhs.Utf8Text(src)
		if !isUpperSnakeCase(name) || strings.Trim(name, "_") == "" {
			continue
		}
		if strings.HasPrefix(name, "_") {
			// The value is left out on purpose: it may be long or sensitive.
			return name, name + " = ..."
		}

		return name, strings.TrimSpace(child.Utf8Text(src))
	}
	return "", ""
}

func isUpperSnakeCase(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsUpper(r) && r != '_' && !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}
