package analyzer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/java"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

type JavaAnalyzer struct{}

func NewJavaAnalyzer() *JavaAnalyzer {
	return &JavaAnalyzer{}
}

func (a *JavaAnalyzer) Language() string {
	return "java"
}

func (a *JavaAnalyzer) CanAnalyze(ext string) bool {
	return ext == ".java"
}

func (a *JavaAnalyzer) AnalyzeFile(path string) (*dna.SourceFile, error) {
	return AnalyzeFile(path)
}

// AnalyzeFile parses a Java source file using tree-sitter and returns a structured
// SourceFile containing package info, imports, class/interface declarations,
// annotations, methods, and fields.
func AnalyzeFile(path string) (*dna.SourceFile, error) {
	if filepath.Ext(path) != ".java" {
		return nil, fmt.Errorf("unsupported file extension %q (only .java supported)", filepath.Ext(path))
	}
	source, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	parser := sitter.NewParser()
	defer parser.Close()
	parser.SetLanguage(java.GetLanguage())

	tree := parser.Parse(nil, source)
	if tree == nil {
		return nil, fmt.Errorf("tree-sitter parse failed for %s", path)
	}
	defer tree.Close()

	root := tree.RootNode()

	file := &dna.SourceFile{
		Path:     path,
		Language: "java",
		AST:      []dna.ASTNode{},
		Layers:   []string{},
	}

	var pkgName string
	walk(root, source, file, &pkgName)

	// Fallback layer classification from package or file name if no class had
	// an explicit layer tag.
	if len(file.Layers) == 0 {
		if layer := classifyLayer(pkgName, path); layer != "" {
			file.Layers = append(file.Layers, layer)
		}
	}

	applyCriticalTags(file, path)
	return file, nil
}

// walk recursively traverses a tree-sitter node and populates file.AST.
func walk(node *sitter.Node, source []byte, file *dna.SourceFile, pkgName *string) {
	switch node.Type() {

	case "package_declaration":
		name := extractContent(node, source)
		*pkgName = name
		file.AST = append(file.AST, dna.ASTNode{
			Type: "package",
			Name: name,
			Line: int(node.StartPoint().Row) + 1,
		})

	case "import_declaration":
		name := extractContent(node, source)
		file.AST = append(file.AST, dna.ASTNode{
			Type: "import",
			Name: name,
			Line: int(node.StartPoint().Row) + 1,
		})

	case "class_declaration", "interface_declaration", "enum_declaration", "record_declaration":
		name := nodeName(node, source)
		layer := classifyLayer(name, *pkgName)

		classNode := dna.ASTNode{
			Type:     "class",
			Name:     name,
			Line:     int(node.StartPoint().Row) + 1,
			Children: classChildren(node, source),
		}

		file.AST = append(file.AST, classNode)
		if layer != "" {
			file.Layers = append(file.Layers, layer)
		}

		// Walk the class body for methods, constructors, and fields.
		for i := 0; i < int(node.ChildCount()); i++ {
			child := node.Child(i)
			if child.Type() == "class_body" || child.Type() == "interface_body" || child.Type() == "enum_body" {
				walkBody(child, source, file)
			}
		}

	case "method_declaration", "constructor_declaration":
		mtype := "method"
		if node.Type() == "constructor_declaration" {
			mtype = "constructor"
		}
		file.AST = append(file.AST, dna.ASTNode{
			Type:     mtype,
			Name:     nodeName(node, source),
			Line:     int(node.StartPoint().Row) + 1,
			Children: methodChildren(node, source, mtype),
		})

	case "field_declaration":
		names := fieldNames(node, source)
		children := fieldChildren(node, source)
		for _, fname := range names {
			file.AST = append(file.AST, dna.ASTNode{
				Type:     "field",
				Name:     fname,
				Line:     int(node.StartPoint().Row) + 1,
				Children: children,
			})
		}
	}

	// Recurse into children (method_declaration etc. inside class_body are
	// handled by walkBody, not here, to avoid double-processing).
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		typ := child.Type()
		// Skip class bodies because their children are walked by walkBody.
		if typ == "class_body" || typ == "interface_body" || typ == "enum_body" {
			continue
		}
		if typ != "comment" {
			walk(child, source, file, pkgName)
		}
	}
}

// walkBody walks class/interface/enum body members directly.
func walkBody(node *sitter.Node, source []byte, file *dna.SourceFile) {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		switch child.Type() {
		case "method_declaration", "constructor_declaration":
			mtype := "method"
			if child.Type() == "constructor_declaration" {
				mtype = "constructor"
			}
			file.AST = append(file.AST, dna.ASTNode{
				Type:     mtype,
				Name:     nodeName(child, source),
				Line:     int(child.StartPoint().Row) + 1,
				Children: methodChildren(child, source, mtype),
			})

		case "field_declaration":
			names := fieldNames(child, source)
			children := fieldChildren(child, source)
			for _, fname := range names {
				file.AST = append(file.AST, dna.ASTNode{
					Type:     "field",
					Name:     fname,
					Line:     int(child.StartPoint().Row) + 1,
					Children: children,
				})
			}
		}
	}
}

// classChildren collects a type declaration's annotations and supertypes.
func classChildren(node *sitter.Node, source []byte) []dna.ASTNode {
	line := int(node.StartPoint().Row) + 1
	children := annotationChildren(node, source, line)

	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		switch child.Type() {
		case "superclass":
			for _, t := range typeNamesIn(child, source) {
				children = append(children, dna.ASTNode{Type: dna.ChildExtends, Name: t, Line: line})
			}
		case "super_interfaces":
			for _, t := range typeNamesIn(child, source) {
				children = append(children, dna.ASTNode{Type: dna.ChildImplements, Name: t, Line: line})
			}
		case "extends_interfaces":
			// `interface A extends B` — modelled as extends, like class inheritance.
			for _, t := range typeNamesIn(child, source) {
				children = append(children, dna.ASTNode{Type: dna.ChildExtends, Name: t, Line: line})
			}
		}
	}
	return children
}

// methodChildren collects a method/constructor's annotations, parameter types and
// return type. Constructors have no return type.
func methodChildren(node *sitter.Node, source []byte, kind string) []dna.ASTNode {
	line := int(node.StartPoint().Row) + 1
	children := annotationChildren(node, source, line)

	for _, p := range paramTypes(node, source) {
		children = append(children, dna.ASTNode{Type: dna.ChildParam, Name: p, Line: line})
	}

	if kind != "constructor" {
		if ret := returnType(node, source); ret != "" {
			children = append(children, dna.ASTNode{Type: dna.ChildReturns, Name: ret, Line: line})
		}
	}
	return children
}

// fieldChildren collects a field declaration's annotations and declared type.
func fieldChildren(node *sitter.Node, source []byte) []dna.ASTNode {
	line := int(node.StartPoint().Row) + 1
	children := annotationChildren(node, source, line)

	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if isJavaTypeNode(child.Type()) {
			children = append(children, dna.ASTNode{
				Type: dna.ChildFieldType,
				Name: extractContent(child, source),
				Line: line,
			})
			break
		}
	}
	return children
}

func annotationChildren(node *sitter.Node, source []byte, line int) []dna.ASTNode {
	var children []dna.ASTNode
	for _, a := range extractAnnotations(node, source) {
		children = append(children, dna.ASTNode{Type: dna.ChildAnnotation, Name: a, Line: line})
	}
	return children
}

// isJavaTypeNode reports whether a tree-sitter-java node denotes a type reference.
func isJavaTypeNode(nodeType string) bool {
	switch nodeType {
	case "type_identifier", "scoped_type_identifier", "generic_type", "array_type",
		"integral_type", "floating_point_type", "boolean_type", "void_type":
		return true
	}
	return false
}

// typeNamesIn returns every type reference directly or indirectly held by a
// superclass / super_interfaces / type_list wrapper node.
func typeNamesIn(node *sitter.Node, source []byte) []string {
	var out []string
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		switch {
		case isJavaTypeNode(child.Type()):
			out = append(out, extractContent(child, source))
		case child.Type() == "type_list":
			out = append(out, typeNamesIn(child, source)...)
		}
	}
	return out
}

// paramTypes returns the declared types of a declaration's formal parameters.
func paramTypes(node *sitter.Node, source []byte) []string {
	var out []string
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() != "formal_parameters" {
			continue
		}
		for j := 0; j < int(child.ChildCount()); j++ {
			param := child.Child(j)
			if param.Type() != "formal_parameter" && param.Type() != "spread_parameter" {
				continue
			}
			for k := 0; k < int(param.ChildCount()); k++ {
				if isJavaTypeNode(param.Child(k).Type()) {
					out = append(out, extractContent(param.Child(k), source))
					break
				}
			}
		}
	}
	return out
}

// returnType returns a method's declared return type: the last type node that
// appears before the method name identifier.
func returnType(node *sitter.Node, source []byte) string {
	last := ""
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "identifier" {
			break
		}
		if isJavaTypeNode(child.Type()) {
			last = extractContent(child, source)
		}
	}
	return last
}

// extractContent returns the full text of a node trimmed of whitespace.
func extractContent(node *sitter.Node, source []byte) string {
	return strings.TrimSpace(node.Content(source))
}

// nodeName extracts the name of a named declaration by finding its "name" child.
func nodeName(node *sitter.Node, source []byte) string {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "identifier" {
			return child.Content(source)
		}
	}
	return ""
}

// fieldNames extracts variable declarator names from a field_declaration.
func fieldNames(node *sitter.Node, source []byte) []string {
	var names []string
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "variable_declarator" {
			for j := 0; j < int(child.ChildCount()); j++ {
				declChild := child.Child(j)
				if declChild.Type() == "identifier" {
					names = append(names, declChild.Content(source))
				}
			}
		}
	}
	return names
}

// extractAnnotations collects annotation names from a node and its modifiers.
func extractAnnotations(node *sitter.Node, source []byte) []string {
	var anns []string
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		switch child.Type() {
		case "annotation", "marker_annotation":
			if name := annotationName(child, source); name != "" {
				anns = append(anns, name)
			}
		case "modifiers":
			// Annotations are wrapped in a modifiers node in tree-sitter-java.
			for j := 0; j < int(child.ChildCount()); j++ {
				mod := child.Child(j)
				if mod.Type() == "annotation" || mod.Type() == "marker_annotation" {
					if name := annotationName(mod, source); name != "" {
						anns = append(anns, name)
					}
				}
			}
		}
	}
	return anns
}

// annotationName extracts the identifier from an annotation node.
func annotationName(ann *sitter.Node, source []byte) string {
	for i := 0; i < int(ann.ChildCount()); i++ {
		child := ann.Child(i)
		if child.Type() == "identifier" || child.Type() == "scoped_identifier" {
			return child.Content(source)
		}
	}
	return ""
}

// classifyLayer maps a class/package name to an architectural layer.
func classifyLayer(name, pkgPath string) string {
	combined := name + " " + pkgPath
	switch {
	case strings.Contains(combined, "controller") || strings.Contains(combined, "Controller"):
		return "controller"
	case strings.Contains(combined, "service") || strings.Contains(combined, "Service"):
		return "service"
	case strings.Contains(combined, "repository") || strings.Contains(combined, "Repository") || strings.Contains(combined, "repo"):
		return "repository"
	default:
		return "other"
	}
}
