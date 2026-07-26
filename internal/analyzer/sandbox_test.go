package analyzer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateCompilation_GoSuccess(t *testing.T) {
	// Create a temporary project root
	tempRoot, err := os.MkdirTemp("", "phanes-test-root-*")
	if err != nil {
		t.Fatalf("failed to create temp project root: %v", err)
	}
	defer os.RemoveAll(tempRoot)

	// Create go.mod
	goModContent := "module example.com/testproject\n\ngo 1.20\n"
	err = os.WriteFile(filepath.Join(tempRoot, "go.mod"), []byte(goModContent), 0644)
	if err != nil {
		t.Fatalf("failed to write go.mod: %v", err)
	}

	// Create valid main.go
	mainGoContent := `package main

import "fmt"

func main() {
	fmt.Println("Hello world")
}
`
	filePath := filepath.Join(tempRoot, "main.go")
	err = os.WriteFile(filePath, []byte(mainGoContent), 0644)
	if err != nil {
		t.Fatalf("failed to write main.go: %v", err)
	}

	// Test validation - this should compile perfectly (returning nil errors)
	errors, err := ValidateCompilation(tempRoot, filePath, mainGoContent)
	if err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
	if len(errors) > 0 {
		t.Errorf("expected no compilation errors, got: %v", errors)
	}
}

func TestValidateCompilation_GoError(t *testing.T) {
	// Create a temporary project root
	tempRoot, err := os.MkdirTemp("", "phanes-test-root-*")
	if err != nil {
		t.Fatalf("failed to create temp project root: %v", err)
	}
	defer os.RemoveAll(tempRoot)

	// Create go.mod
	goModContent := "module example.com/testproject\n\ngo 1.20\n"
	err = os.WriteFile(filepath.Join(tempRoot, "go.mod"), []byte(goModContent), 0644)
	if err != nil {
		t.Fatalf("failed to write go.mod: %v", err)
	}

	// Create main.go
	mainGoContent := `package main

import "fmt"

func main() {
	fmt.Println("Hello world" // Syntax error: missing parenthesis
}
`
	filePath := filepath.Join(tempRoot, "main.go")
	err = os.WriteFile(filePath, []byte(mainGoContent), 0644)
	if err != nil {
		t.Fatalf("failed to write main.go: %v", err)
	}

	// Test validation - this should catch the compilation syntax error
	errors, err := ValidateCompilation(tempRoot, filePath, mainGoContent)
	if err != nil {
		t.Fatalf("unexpected validation error: %v", err)
	}
	if len(errors) == 0 {
		t.Error("expected compilation errors, got none")
	}

	// Verify error message highlights the syntax issue
	foundError := false
	for _, e := range errors {
		if strings.Contains(e, "syntax error") || strings.Contains(e, "expected") || strings.Contains(e, "missing") {
			foundError = true
			break
		}
	}
	if !foundError {
		t.Logf("Compiler output was: %v", errors)
	}
}

func TestValidateCompilation_RejectsFilePathOutsideProject(t *testing.T) {
	projectRoot := t.TempDir()

	outsideFile, err := os.CreateTemp(filepath.Dir(projectRoot), "phanes-sandbox-escape-*.go")
	if err != nil {
		t.Fatalf("failed to create outside sentinel: %v", err)
	}
	outsidePath := outsideFile.Name()
	outsideContent := []byte("sentinel content")
	if _, err := outsideFile.Write(outsideContent); err != nil {
		outsideFile.Close()
		os.Remove(outsidePath)
		t.Fatalf("failed to write outside sentinel: %v", err)
	}
	if err := outsideFile.Close(); err != nil {
		os.Remove(outsidePath)
		t.Fatalf("failed to close outside sentinel: %v", err)
	}
	defer os.Remove(outsidePath)

	testCases := []struct {
		name     string
		filePath string
	}{
		{
			name:     "relative traversal",
			filePath: filepath.Join("..", filepath.Base(outsidePath)),
		},
		{
			name:     "absolute path outside project",
			filePath: outsidePath,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			errors, err := ValidateCompilation(projectRoot, tc.filePath, "package main\n")
			if err == nil {
				t.Fatalf("expected path containment error for %q", tc.filePath)
			}
			if !strings.Contains(err.Error(), "outside project root") {
				t.Fatalf("expected containment error, got: %v", err)
			}
			if errors != nil {
				t.Fatalf("expected no compiler errors when path is rejected, got: %v", errors)
			}

			got, readErr := os.ReadFile(outsidePath)
			if readErr != nil {
				t.Fatalf("failed to read outside sentinel: %v", readErr)
			}
			if string(got) != string(outsideContent) {
				t.Fatalf("outside file was modified: got %q, want %q", got, outsideContent)
			}
		})
	}
}

func TestIsMissingDependencyError(t *testing.T) {
	testCases := []struct {
		output   string
		expected bool
	}{
		{"cannot find module 'express'", true},
		{"Module not found: Error: Can't resolve 'react'", true},
		{"package golang.org/x/net: cannot find package", true},
		{"main.go:4:2: import \"invalid/pkg\": does not exist", true},
		{"src/main.java:10: error: package javax.persistence does not exist", true},
		{"src/main.java:12: error: cannot find symbol", true},
		{"main.go:5:1: syntax error: unexpected semicolon", false},
	}

	for _, tc := range testCases {
		res := isMissingDependencyError(tc.output)
		if res != tc.expected {
			t.Errorf("expected isMissingDependencyError(%q) to be %v, got %v", tc.output, tc.expected, res)
		}
	}
}
