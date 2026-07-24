package analyzer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenericAnalyzer_AnalyzeFile_Python(t *testing.T) {
	tmpDir := t.TempDir()
	pyFile := filepath.Join(tmpDir, "test.py")

	content := `
"""
Module level docstring
"""
import os

class MyClass:
    """Class level docstring"""
    def my_method(self):
        """Method level docstring"""
        pass

def global_function():
    pass
`
	if err := os.WriteFile(pyFile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	a := NewGenericAnalyzer()
	sf, err := a.AnalyzeFile(pyFile)
	if err != nil {
		t.Fatalf("AnalyzeFile failed: %v", err)
	}

	if sf.Language != "python" {
		t.Errorf("expected python, got %q", sf.Language)
	}

	var classSeen, methodSeen, importSeen, funcSeen bool
	for _, node := range sf.AST {
		switch node.Type {
		case "import":
			importSeen = true
			if node.Name != "import os" {
				t.Errorf("expected 'import os', got %q", node.Name)
			}
		case "class":
			classSeen = true
			if node.Name != "MyClass" {
				t.Errorf("expected MyClass, got %q", node.Name)
			}
			if len(node.Children) == 0 || node.Children[0].Type != "docstring" || node.Children[0].Name != "Class level docstring" {
				t.Errorf("expected docstring, got %+v", node.Children)
			}
		case "function":
			if node.Name == "my_method" {
				methodSeen = true
				if len(node.Children) == 0 || node.Children[0].Type != "docstring" || node.Children[0].Name != "Method level docstring" {
					t.Errorf("expected method docstring, got %+v", node.Children)
				}
			} else if node.Name == "global_function" {
				funcSeen = true
			}
		}
	}

	if !importSeen {
		t.Error("expected import to be indexed")
	}
	if !classSeen {
		t.Error("expected class to be indexed")
	}
	if !methodSeen {
		t.Error("expected method to be indexed")
	}
	if !funcSeen {
		t.Error("expected global function to be indexed")
	}
}

func TestGenericAnalyzer_AnalyzeFile_TypeScript(t *testing.T) {
	tmpDir := t.TempDir()
	tsFile := filepath.Join(tmpDir, "test.ts")

	content := `
import { Component } from '@angular/core';

/**
 * JSDoc description of MyClass
 */
class MyClass {
  /**
   * JSDoc for myMethod
   */
  myMethod() {
    return 42;
  }
}

/**
 * JSDoc for globalConstFunction
 */
const globalConstFunction = () => {
  return "hello";
};
`
	if err := os.WriteFile(tsFile, []byte(content), 0644); err != nil {
		t.Fatal(err)
	}

	a := NewGenericAnalyzer()
	sf, err := a.AnalyzeFile(tsFile)
	if err != nil {
		t.Fatalf("AnalyzeFile failed: %v", err)
	}

	if sf.Language != "typescript" {
		t.Errorf("expected typescript, got %q", sf.Language)
	}

	var classSeen, methodSeen, funcSeen, importSeen bool
	for _, node := range sf.AST {
		switch node.Type {
		case "import":
			importSeen = true
		case "class":
			classSeen = true
			if node.Name != "MyClass" {
				t.Errorf("expected MyClass, got %q", node.Name)
			}
			if len(node.Children) == 0 || node.Children[0].Type != "jsdoc" || !strings.Contains(node.Children[0].Name, "JSDoc description of MyClass") {
				t.Errorf("expected jsdoc for class, got %+v", node.Children)
			}
		case "method":
			methodSeen = true
			if node.Name != "myMethod" {
				t.Errorf("expected myMethod, got %q", node.Name)
			}
			if len(node.Children) == 0 || node.Children[0].Type != "jsdoc" || !strings.Contains(node.Children[0].Name, "JSDoc for myMethod") {
				t.Errorf("expected jsdoc for method, got %+v", node.Children)
			}
		case "function":
			funcSeen = true
			if node.Name != "globalConstFunction" {
				t.Errorf("expected globalConstFunction, got %q", node.Name)
			}
			if len(node.Children) == 0 || node.Children[0].Type != "jsdoc" || !strings.Contains(node.Children[0].Name, "JSDoc for globalConstFunction") {
				t.Errorf("expected jsdoc for function, got %+v", node.Children)
			}
		}
	}

	if !importSeen {
		t.Error("expected import to be indexed")
	}
	if !classSeen {
		t.Error("expected class to be indexed")
	}
	if !methodSeen {
		t.Error("expected method to be indexed")
	}
	if !funcSeen {
		t.Error("expected function to be indexed")
	}
}
