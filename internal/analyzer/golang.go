package analyzer

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"path/filepath"
	"strings"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

type GoAnalyzer struct{}

func NewGoAnalyzer() *GoAnalyzer {
	return &GoAnalyzer{}
}

func (a *GoAnalyzer) Language() string {
	return "go"
}

func (a *GoAnalyzer) CanAnalyze(ext string) bool {
	return ext == ".go"
}

func (a *GoAnalyzer) AnalyzeFile(path string) (*dna.SourceFile, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".go" {
		return nil, fmt.Errorf("unsupported file extension %q for go analyzer", ext)
	}

	content, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read go file: %w", err)
	}

	fset := token.NewFileSet()
	node, err := parser.ParseFile(fset, path, content, parser.ParseComments)
	if err != nil {
		return nil, fmt.Errorf("parse go file: %w", err)
	}

	sf := &dna.SourceFile{
		Path:     path,
		Language: "go",
		AST:      []dna.ASTNode{},
		Layers:   []string{},
	}

	// Classify layer from package name or file path
	pkgName := node.Name.Name
	lowerPath := strings.ToLower(path)
	if strings.Contains(pkgName, "controller") || strings.Contains(lowerPath, "controller") || strings.Contains(lowerPath, "handler") {
		sf.Layers = append(sf.Layers, "controller")
	} else if strings.Contains(pkgName, "service") || strings.Contains(lowerPath, "service") || strings.Contains(lowerPath, "usecase") {
		sf.Layers = append(sf.Layers, "service")
	} else if strings.Contains(pkgName, "store") || strings.Contains(pkgName, "repo") || strings.Contains(lowerPath, "store") {
		sf.Layers = append(sf.Layers, "repository")
	} else {
		sf.Layers = append(sf.Layers, "domain")
	}

	// Extract AST nodes (imports, structs, interfaces, functions, methods)
	ast.Inspect(node, func(n ast.Node) bool {
		if n == nil {
			return true
		}
		switch x := n.(type) {
		case *ast.ImportSpec:
			pathVal := x.Path.Value
			importPath := strings.Trim(pathVal, "\"")
			sf.AST = append(sf.AST, dna.ASTNode{
				Type: "import",
				Name: importPath,
				Line: fset.Position(x.Pos()).Line,
			})
		case *ast.TypeSpec:
			sf.AST = append(sf.AST, dna.ASTNode{
				Type:     "struct_or_interface",
				Name:     x.Name.Name,
				Line:     fset.Position(x.Pos()).Line,
				Children: typeSpecChildren(x, fset.Position(x.Pos()).Line),
			})
		case *ast.FuncDecl:
			name := x.Name.Name
			line := fset.Position(x.Pos()).Line
			children := funcChildren(x, line)
			if x.Recv != nil && len(x.Recv.List) > 0 {
				name = fmt.Sprintf("Method:%s", name)
			}
			sf.AST = append(sf.AST, dna.ASTNode{
				Type:     "function",
				Name:     name,
				Line:     line,
				Children: children,
			})
		}
		return true
	})

	applyCriticalTags(sf, path)
	return sf, nil
}

// typeSpecChildren records struct field types so the semantic graph can resolve
// composition edges without scanning source text.
func typeSpecChildren(spec *ast.TypeSpec, line int) []dna.ASTNode {
	st, ok := spec.Type.(*ast.StructType)
	if !ok || st.Fields == nil {
		return nil
	}

	var children []dna.ASTNode
	for _, field := range st.Fields.List {
		typeName := types.ExprString(field.Type)
		for range fieldNameCount(field) {
			children = append(children, dna.ASTNode{Type: dna.ChildFieldType, Name: typeName, Line: line})
		}
	}
	return children
}

// funcChildren records the receiver type, parameter types and result types of a
// function declaration.
func funcChildren(fn *ast.FuncDecl, line int) []dna.ASTNode {
	var children []dna.ASTNode

	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		recv := strings.TrimPrefix(types.ExprString(fn.Recv.List[0].Type), "*")
		children = append(children, dna.ASTNode{Type: dna.ChildReceiver, Name: recv, Line: line})
	}

	if fn.Type != nil && fn.Type.Params != nil {
		for _, param := range fn.Type.Params.List {
			typeName := types.ExprString(param.Type)
			for range fieldNameCount(param) {
				children = append(children, dna.ASTNode{Type: dna.ChildParam, Name: typeName, Line: line})
			}
		}
	}

	if fn.Type != nil && fn.Type.Results != nil && len(fn.Type.Results.List) > 0 {
		var results []string
		for _, res := range fn.Type.Results.List {
			typeName := types.ExprString(res.Type)
			for range fieldNameCount(res) {
				results = append(results, typeName)
			}
		}
		children = append(children, dna.ASTNode{
			Type: dna.ChildReturns,
			Name: strings.Join(results, ","),
			Line: line,
		})
	}

	return children
}

// fieldNameCount reports how many declarations a field spec covers, so that
// `a, b string` yields two entries of the same type.
func fieldNameCount(field *ast.Field) int {
	if len(field.Names) == 0 {
		return 1
	}
	return len(field.Names)
}
