package store

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

func ruleMarkdownFiles(path string) ([]string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("stat custom rules path: %w", err)
	}
	if !info.IsDir() {
		if strings.EqualFold(filepath.Ext(path), ".md") {
			return []string{path}, nil
		}
		return nil, fmt.Errorf("custom rules file must have a .md extension")
	}
	var files []string
	err = filepath.WalkDir(path, func(candidate string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && strings.EqualFold(filepath.Ext(candidate), ".md") {
			files = append(files, candidate)
		}
		return nil
	})
	return files, err
}

func newBlockStartInfo(startLine int, comment string) blockStartInfo {
	var b blockStartInfo
	b.startLine = startLine
	b.comment = comment
	return b
}

func newExtractCandidate(name string, startLine, endLine int) dna.ExtractCandidate {
	var c dna.ExtractCandidate
	c.Name = name
	c.Lines = make([]int, 2)
	c.Lines[0] = startLine
	c.Lines[1] = endLine
	return c
}

func getCandidateName(comment string, startLine int) string {
	if comment != "" {
		return comment
	}
	return fmt.Sprintf("extractedBlockLine%d", startLine)
}

func findCommentAbove(lines []string, index int) string {
	for lookback := 1; lookback <= 3; lookback++ {
		idx := index - lookback
		if idx < 0 {
			break
		}
		line := strings.TrimSpace(lines[idx])
		if line == "" || line == "}" {
			continue
		}
		if strings.HasPrefix(line, "//") {
			comment := strings.TrimSpace(strings.TrimPrefix(line, "//"))
			return cleanCommentToName(comment)
		}
		if strings.HasPrefix(line, "/*") && strings.HasSuffix(line, "*/") {
			comment := strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(line, "/*"), "*/"))
			return cleanCommentToName(comment)
		}
		break
	}
	return ""
}

func cleanCommentToName(comment string) string {
	var sb strings.Builder
	words := strings.Fields(comment)
	for i, w := range words {
		cleaned := ""
		for _, r := range w {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
				cleaned += string(r)
			}
		}
		if cleaned == "" {
			continue
		}
		if i == 0 {
			sb.WriteString(strings.ToLower(cleaned))
		} else {
			sb.WriteString(capitalize(strings.ToLower(cleaned)))
		}
	}
	name := sb.String()
	if len(name) > 20 {
		name = name[:20]
	}
	return name
}

func capitalize(s string) string {
	if s == "" {
		return ""
	}
	r := []rune(s)
	if r[0] >= 'a' && r[0] <= 'z' {
		r[0] = r[0] - 'a' + 'A'
	}
	return string(r)
}
