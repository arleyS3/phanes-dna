package analyzer

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	sitter "github.com/smacker/go-tree-sitter"
	"github.com/smacker/go-tree-sitter/javascript"
	"github.com/smacker/go-tree-sitter/python"
	"github.com/smacker/go-tree-sitter/typescript/tsx"
	"github.com/smacker/go-tree-sitter/typescript/typescript"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

type GenericAnalyzer struct{}

func NewGenericAnalyzer() *GenericAnalyzer {
	return &GenericAnalyzer{}
}

func (a *GenericAnalyzer) Language() string {
	return "generic"
}

func (a *GenericAnalyzer) CanAnalyze(ext string) bool {
	switch strings.ToLower(ext) {
	case ".py", ".ts", ".js", ".jsx", ".tsx":
		return true
	default:
		return false
	}
}

func (a *GenericAnalyzer) AnalyzeFile(path string) (*dna.SourceFile, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if !a.CanAnalyze(ext) {
		return nil, fmt.Errorf("unsupported file extension %q for generic analyzer", ext)
	}

	source, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read generic file: %w", err)
	}

	parser := sitter.NewParser()
	defer parser.Close()

	var langName string
	var sitterLang *sitter.Language

	if ext == ".py" {
		langName = "python"
		sitterLang = python.GetLanguage()
	} else if ext == ".ts" {
		langName = "typescript"
		sitterLang = typescript.GetLanguage()
	} else if ext == ".tsx" {
		langName = "typescript"
		sitterLang = tsx.GetLanguage()
	} else {
		langName = "javascript"
		sitterLang = javascript.GetLanguage()
	}

	parser.SetLanguage(sitterLang)
	tree := parser.Parse(nil, source)
	if tree == nil {
		return nil, fmt.Errorf("tree-sitter parse failed for %s", path)
	}
	defer tree.Close()

	sf := &dna.SourceFile{
		Path:     path,
		Language: langName,
		AST:      []dna.ASTNode{},
		Layers:   []string{},
	}

	// Classify layer from path
	sf.Layers = append(sf.Layers, classifyLayerFromPath(path))

	root := tree.RootNode()
	if langName == "python" {
		walkPython(root, source, sf)
	} else {
		walker := &jsWalker{}
		walker.walk(root, source, sf)
	}

	applyCriticalTags(sf, path)
	return sf, nil
}

func classifyLayerFromPath(path string) string {
	lowerPath := strings.ToLower(path)
	if strings.Contains(lowerPath, "controller") || strings.Contains(lowerPath, "routes") || strings.Contains(lowerPath, "api") {
		return "controller"
	} else if strings.Contains(lowerPath, "service") || strings.Contains(lowerPath, "usecase") {
		return "service"
	} else if strings.Contains(lowerPath, "repository") || strings.Contains(lowerPath, "models") || strings.Contains(lowerPath, "db") {
		return "repository"
	} else if strings.Contains(lowerPath, "component") {
		return "component"
	} else if strings.Contains(lowerPath, "hook") {
		return "hook"
	} else if strings.Contains(lowerPath, "page") || strings.Contains(lowerPath, "screen") || strings.Contains(lowerPath, "app/") || strings.Contains(lowerPath, "pages/") {
		return "page"
	} else if strings.Contains(lowerPath, "context") || strings.Contains(lowerPath, "store") || strings.Contains(lowerPath, "state") {
		return "state"
	} else if strings.Contains(lowerPath, "module") {
		return "module"
	}
	return "utility"
}

func walkPython(node *sitter.Node, source []byte, sf *dna.SourceFile) {
	nodeType := node.Type()
	switch nodeType {
	case "import_statement", "import_from_statement":
		name := strings.TrimSpace(node.Content(source))
		sf.AST = append(sf.AST, dna.ASTNode{
			Type: "import",
			Name: name,
			Line: int(node.StartPoint().Row) + 1,
		})

	case "class_definition":
		name := extractIdentifier(node, source)
		doc := extractPythonDocstring(node, source)

		classNode := dna.ASTNode{
			Type: "class",
			Name: name,
			Line: int(node.StartPoint().Row) + 1,
		}
		if doc != "" {
			classNode.Children = append(classNode.Children, dna.ASTNode{
				Type: "docstring",
				Name: doc,
			})
		}
		sf.AST = append(sf.AST, classNode)

	case "function_definition":
		name := extractIdentifier(node, source)
		doc := extractPythonDocstring(node, source)

		funcNode := dna.ASTNode{
			Type: "function",
			Name: name,
			Line: int(node.StartPoint().Row) + 1,
		}
		if doc != "" {
			funcNode.Children = append(funcNode.Children, dna.ASTNode{
				Type: "docstring",
				Name: doc,
			})
		}
		sf.AST = append(sf.AST, funcNode)
	}

	// Recurse into all children
	for i := 0; i < int(node.ChildCount()); i++ {
		walkPython(node.Child(i), source, sf)
	}
}

func extractPythonDocstring(node *sitter.Node, source []byte) string {
	var block *sitter.Node
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		if child.Type() == "block" {
			block = child
			break
		}
	}
	if block == nil {
		return ""
	}

	if block.ChildCount() > 0 {
		first := block.Child(0)
		if first.Type() == "expression_statement" && first.ChildCount() > 0 {
			stmtExpr := first.Child(0)
			if stmtExpr.Type() == "string" {
				val := stmtExpr.Content(source)
				val = strings.TrimSpace(val)
				if strings.HasPrefix(val, `"""`) && strings.HasSuffix(val, `"""`) {
					val = strings.Trim(val, `"""`)
				} else if strings.HasPrefix(val, `'''`) && strings.HasSuffix(val, `'''`) {
					val = strings.Trim(val, `'''`)
				}
				return strings.TrimSpace(val)
			}
		}
	}
	return ""
}

type jsWalker struct {
	lastJSDoc string
}

func (w *jsWalker) walk(node *sitter.Node, source []byte, sf *dna.SourceFile) {
	nodeType := node.Type()

	switch nodeType {
	case "comment":
		content := node.Content(source)
		if strings.HasPrefix(content, "/**") && strings.HasSuffix(content, "*/") {
			w.lastJSDoc = content
		}
		return

	case "import_statement":
		name := strings.TrimSpace(node.Content(source))
		sf.AST = append(sf.AST, dna.ASTNode{
			Type: "import",
			Name: name,
			Line: int(node.StartPoint().Row) + 1,
		})

	case "class_declaration":
		name := extractIdentifier(node, source)
		classNode := dna.ASTNode{
			Type: "class",
			Name: name,
			Line: int(node.StartPoint().Row) + 1,
		}
		if w.lastJSDoc != "" {
			classNode.Children = append(classNode.Children, dna.ASTNode{
				Type: "jsdoc",
				Name: w.lastJSDoc,
			})
			w.lastJSDoc = ""
		}
		sf.AST = append(sf.AST, classNode)

	case "function_declaration":
		name := extractIdentifier(node, source)
		funcNode := dna.ASTNode{
			Type: "function",
			Name: name,
			Line: int(node.StartPoint().Row) + 1,
		}
		if w.lastJSDoc != "" {
			funcNode.Children = append(funcNode.Children, dna.ASTNode{
				Type: "jsdoc",
				Name: w.lastJSDoc,
			})
			w.lastJSDoc = ""
		}
		sf.AST = append(sf.AST, funcNode)

	case "lexical_declaration", "variable_declaration":
		for i := 0; i < int(node.ChildCount()); i++ {
			child := node.Child(i)
			if child.Type() == "variable_declarator" {
				isFunc := false
				for j := 0; j < int(child.ChildCount()); j++ {
					grand := child.Child(j)
					gtype := grand.Type()
					if gtype == "arrow_function" || gtype == "function_expression" || gtype == "generator_function" {
						isFunc = true
						break
					}
				}
				if isFunc {
					name := extractIdentifier(child, source)
					funcNode := dna.ASTNode{
						Type: "function",
						Name: name,
						Line: int(child.StartPoint().Row) + 1,
					}
					if w.lastJSDoc != "" {
						funcNode.Children = append(funcNode.Children, dna.ASTNode{
							Type: "jsdoc",
							Name: w.lastJSDoc,
						})
						w.lastJSDoc = ""
					}
					sf.AST = append(sf.AST, funcNode)
				}
			}
		}

	case "method_definition":
		name := extractIdentifier(node, source)
		methodNode := dna.ASTNode{
			Type: "method",
			Name: name,
			Line: int(node.StartPoint().Row) + 1,
		}
		if w.lastJSDoc != "" {
			methodNode.Children = append(methodNode.Children, dna.ASTNode{
				Type: "jsdoc",
				Name: w.lastJSDoc,
			})
			w.lastJSDoc = ""
		}
		sf.AST = append(sf.AST, methodNode)
	}

	if nodeType != "comment" && !strings.Contains(nodeType, "declaration") && nodeType != "variable_declarator" {
		if strings.HasSuffix(nodeType, "statement") || nodeType == "expression_statement" {
			w.lastJSDoc = ""
		}
	}

	for i := 0; i < int(node.ChildCount()); i++ {
		w.walk(node.Child(i), source, sf)
	}
}

func extractIdentifier(node *sitter.Node, source []byte) string {
	for i := 0; i < int(node.ChildCount()); i++ {
		child := node.Child(i)
		t := child.Type()
		if t == "identifier" || t == "property_identifier" || t == "type_identifier" {
			return strings.TrimSpace(child.Content(source))
		}
	}
	return ""
}
