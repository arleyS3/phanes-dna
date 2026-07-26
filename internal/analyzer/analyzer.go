package analyzer

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

// Analyzer parses source files for a specific language stack.
type Analyzer interface {
	Language() string
	CanAnalyze(ext string) bool
	AnalyzeFile(path string) (*dna.SourceFile, error)
}

// Registry holds all registered language analyzers.
type Registry struct {
	analyzers []Analyzer
}

func NewRegistry() *Registry {
	return &Registry{
		analyzers: []Analyzer{
			NewJavaAnalyzer(),
			NewGoAnalyzer(),
			NewGenericAnalyzer(),
		},
	}
}

func (r *Registry) GetAnalyzer(path string) Analyzer {
	ext := strings.ToLower(filepath.Ext(path))
	for _, a := range r.analyzers {
		if a.CanAnalyze(ext) {
			return a
		}
	}
	return nil
}

// applyCriticalTags scans the original source file for comments containing @dna-critical
// and attaches a corresponding annotation to the nearest ASTNode declared immediately after.
func applyCriticalTags(sf *dna.SourceFile, path string) {
	if sf == nil {
		return
	}
	content, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := strings.Split(string(content), "\n")
	criticalLines := make(map[int]bool)
	for idx, line := range lines {
		if strings.Contains(line, "@dna-critical") {
			criticalLines[idx+1] = true // 1-indexed
		}
	}
	if len(criticalLines) == 0 {
		return
	}
	for l := range criticalLines {
		minDiff := 999
		bestIdx := -1
		// Find the closest AST node starting at or within 5 lines below the comment
		for idx, node := range sf.AST {
			diff := node.Line - l
			if diff >= 0 && diff <= 5 {
				if diff < minDiff {
					minDiff = diff
					bestIdx = idx
				}
			}
		}
		if bestIdx != -1 {
			sf.AST[bestIdx].Children = append(sf.AST[bestIdx].Children, dna.ASTNode{
				Type: "annotation",
				Name: "@dna-critical",
				Line: sf.AST[bestIdx].Line,
			})
		}
	}
}

