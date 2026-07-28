package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/mark3labs/mcp-go/mcp"
)

type patchResult struct {
	ViolationID int    `json:"violation_id"`
	File        string `json:"file"`
	Rule        string `json:"rule"`
	Patch       string `json:"patch"`
}

func (h *DNAHandlers) HandleAutofixViolations(ctx context.Context, request mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	args := request.Params.Arguments
	if args == nil {
		return mcp.NewToolResultError("missing required parameters: scope"), nil
	}
	scope, _ := args["scope"].(string)
	if scope == "" {
		return mcp.NewToolResultError("missing required parameter: scope"), nil
	}

	targets, err := h.resolveAutofixTargets(ctx, scope)
	if err != nil {
		return mcp.NewToolResultError(err.Error()), nil
	}
	if len(targets) == 0 {
		return mcp.NewToolResultText("[]"), nil
	}

	projects, err := h.Store.ListProjects(ctx)
	if err != nil || len(projects) == 0 {
		return mcp.NewToolResultError("no active project found in store"), nil
	}
	projectRoot := projects[0].RootPath

	patches := h.generatePatchesForTargets(targets, projectRoot)
	data, errJson := json.MarshalIndent(patches, "", "  ")
	if errJson != nil {
		return mcp.NewToolResultError(fmt.Sprintf("failed to marshal patches: %v", errJson)), nil
	}
	return mcp.NewToolResultText(string(data)), nil
}

func (h *DNAHandlers) generatePatchesForTargets(targets []*dna.Violation, projectRoot string) []patchResult {
	var patches []patchResult
	for _, v := range targets {
		if v.Rule != "code-health-long-function" || len(v.ExtractCandidates) == 0 {
			continue
		}
		cand := v.ExtractCandidates[0]
		fullPath := filepath.Join(projectRoot, v.Location)
		patch, errPatch := generateExtractMethodPatch(fullPath, cand.Lines[0], cand.Lines[1], cand.Name)
		if errPatch == nil {
			relPatch := strings.ReplaceAll(patch, fullPath, v.Location)
			patches = append(patches, patchResult{
				ViolationID: v.ID,
				File:        v.Location,
				Rule:        v.Rule,
				Patch:       relPatch,
			})
		}
	}
	return patches
}

func (h *DNAHandlers) resolveAutofixTargets(ctx context.Context, scope string) ([]*dna.Violation, error) {
	violations, err := h.Store.GetViolations(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list violations: %w", err)
	}

	if scope == "staged" {
		return filterStagedViolations(violations)
	} else if strings.HasPrefix(scope, "file:") {
		return filterFileViolations(violations, strings.TrimPrefix(scope, "file:")), nil
	} else if strings.HasPrefix(scope, "violation_ids:") {
		return filterIdsViolations(violations, strings.TrimPrefix(scope, "violation_ids:")), nil
	}
	return nil, fmt.Errorf("invalid scope: must be 'staged', 'file:<path>', or 'violation_ids:<id1,id2>'")
}

func filterStagedViolations(violations []*dna.Violation) ([]*dna.Violation, error) {
	cmd := exec.Command("git", "diff", "--cached", "--name-only")
	out, errGit := cmd.Output()
	if errGit != nil {
		return nil, nil
	}
	files := make(map[string]bool)
	for _, f := range strings.Split(string(out), "\n") {
		f = strings.TrimSpace(f)
		if f != "" {
			files[f] = true
		}
	}
	var targets []*dna.Violation
	for _, v := range violations {
		if files[v.Location] {
			targets = append(targets, v)
		}
	}
	return targets, nil
}

func filterFileViolations(violations []*dna.Violation, filePath string) []*dna.Violation {
	filePath = strings.TrimSpace(filePath)
	var targets []*dna.Violation
	for _, v := range violations {
		if v.Location == filePath {
			targets = append(targets, v)
		}
	}
	return targets
}

func filterIdsViolations(violations []*dna.Violation, rawIds string) []*dna.Violation {
	rawIds = strings.Trim(rawIds, "[] \t")
	idMap := make(map[int]bool)
	for _, p := range strings.Split(rawIds, ",") {
		p = strings.TrimSpace(p)
		if id, errConv := strconv.Atoi(p); errConv == nil {
			idMap[id] = true
		}
	}
	var targets []*dna.Violation
	for _, v := range violations {
		if idMap[v.ID] {
			targets = append(targets, v)
		}
	}
	return targets
}

func getLeadingWhitespace(s string) string {
	var ws []rune
	for _, r := range s {
		if r == ' ' || r == '\t' {
			ws = append(ws, r)
		} else {
			break
		}
	}
	return string(ws)
}

func generateExtractMethodPatch(filePath string, startLine, endLine int, name string) (string, error) {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(data), "\n")
	fileLen := len(lines)
	if startLine < 1 || endLine > fileLen || startLine > endLine {
		return "", fmt.Errorf("invalid line range")
	}

	originalLen := endLine - startLine + 1
	firstLine := lines[startLine-1]
	indent := getLeadingWhitespace(firstLine)

	ext := strings.ToLower(filepath.Ext(filePath))
	blockLines := lines[startLine-1 : endLine]
	call, newFuncLines := formatExtractCallAndFunc(ext, name, indent, blockLines)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("--- a/%s\n", filePath))
	sb.WriteString(fmt.Sprintf("+++ b/%s\n", filePath))

	sb.WriteString(fmt.Sprintf("@@ -%d,%d +%d,1 @@\n", startLine, originalLen, startLine))
	for i := startLine - 1; i < endLine; i++ {
		sb.WriteString("-" + lines[i] + "\n")
	}
	sb.WriteString("+" + call + "\n")

	sb.WriteString(fmt.Sprintf("@@ -%d,0 +%d,%d @@\n", fileLen, fileLen+2, len(newFuncLines)))
	for _, l := range newFuncLines {
		sb.WriteString("+" + l + "\n")
	}
	return sb.String(), nil
}

func formatExtractCallAndFunc(ext, name, indent string, blockLines []string) (string, []string) {
	var call string
	var newFuncLines []string

	if ext == ".go" {
		call = indent + name + "()"
		newFuncLines = append(newFuncLines, "", "func "+name+"() {")
		for _, line := range blockLines {
			newFuncLines = append(newFuncLines, "\t"+strings.TrimPrefix(line, indent))
		}
		newFuncLines = append(newFuncLines, "}")
	} else if ext == ".java" {
		call = indent + name + "();"
		newFuncLines = append(newFuncLines, "", "    private void "+name+"() {")
		for _, line := range blockLines {
			newFuncLines = append(newFuncLines, "    "+strings.TrimPrefix(line, indent))
		}
		newFuncLines = append(newFuncLines, "    }")
	} else {
		call = indent + name + "()"
		newFuncLines = append(newFuncLines, "", "func "+name+"() {")
		for _, line := range blockLines {
			newFuncLines = append(newFuncLines, line)
		}
		newFuncLines = append(newFuncLines, "}")
	}
	return call, newFuncLines
}
