package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

// DependencyInfo holds resolved source and target symbol names.
type DependencyInfo struct {
	SrcName string
	TgtName string
	Type    string
}

// ruleKey maps a source layer to a target layer.
type ruleKey struct {
	src string
	tgt string
}

// GetCheckpointSnapshot returns the ProjectSnapshot stored under a checkpoint name.
func (s *Store) GetCheckpointSnapshot(ctx context.Context, projectID int64, checkpointName string) (*ProjectSnapshot, error) {
	var snapshotJSON string
	err := s.db.QueryRowContext(ctx, s.query(`
		SELECT snapshot_data FROM project_checkpoints WHERE project_id = ? AND checkpoint_name = ?
	`), projectID, checkpointName).Scan(&snapshotJSON)
	if err != nil {
		return nil, fmt.Errorf("checkpoint not found: %w", err)
	}

	var snapshot ProjectSnapshot
	if err := json.Unmarshal([]byte(snapshotJSON), &snapshot); err != nil {
		return nil, fmt.Errorf("unmarshal checkpoint: %w", err)
	}
	return &snapshot, nil
}

// DetectCycles returns all dependency cycles (represented as paths of symbols) in the current project graph.
func (s *Store) DetectCycles(ctx context.Context, projectID int64) ([][]string, error) {
	rows, err := s.db.QueryContext(ctx, s.query(`
		SELECT src.name, tgt.name, d.dep_type
		FROM dependencies d
		JOIN ast_nodes src ON d.src_node_id = src.id
		JOIN ast_nodes tgt ON d.tgt_node_id = tgt.id
		JOIN source_files sf ON src.file_id = sf.id
		WHERE sf.project_id = ?
	`), projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	adj := make(map[string][]string)
	for rows.Next() {
		var src, tgt, depType string
		if err := rows.Scan(&src, &tgt, &depType); err == nil {
			if src != "" && tgt != "" {
				adj[src] = append(adj[src], tgt)
			}
		}
	}
	return FindCycles(adj), nil
}

// DetectCyclesInSnapshot returns all dependency cycles in a project checkpoint snapshot.
func (s *Store) DetectCyclesInSnapshot(snapshot *ProjectSnapshot) [][]string {
	nodeNames := make(map[int64]string)
	for _, n := range snapshot.ASTNodes {
		nodeNames[n.ID] = n.Name
	}

	adj := make(map[string][]string)
	for _, d := range snapshot.Dependencies {
		src := nodeNames[d.SrcNodeID]
		tgt := nodeNames[d.TgtNodeID]
		if src != "" && tgt != "" {
			adj[src] = append(adj[src], tgt)
		}
	}
	return FindCycles(adj)
}

// FindCycles executes a DFS-based cycle search in a directed graph.
func FindCycles(adj map[string][]string) [][]string {
	var cycles [][]string
	visited := make(map[string]bool)
	recStack := make(map[string]bool)
	var path []string

	var dfs func(node string)
	dfs = func(node string) {
		visited[node] = true
		recStack[node] = true
		path = append(path, node)

		for _, neighbor := range adj[node] {
			if recStack[neighbor] {
				// Cycle detected
				cycleStart := -1
				for i, p := range path {
					if p == neighbor {
						cycleStart = i
						break
					}
				}
				if cycleStart != -1 {
					cycle := append([]string{}, path[cycleStart:]...)
					cycle = append(cycle, neighbor)
					cycles = append(cycles, cycle)
				}
			} else if !visited[neighbor] {
				dfs(neighbor)
			}
		}

		path = path[:len(path)-1]
		recStack[node] = false
	}

	// Sort nodes to ensure deterministic traversal order
	var nodes []string
	for k := range adj {
		nodes = append(nodes, k)
	}
	sort.Strings(nodes)

	for _, node := range nodes {
		if !visited[node] {
			dfs(node)
		}
	}
	return cycles
}

// NormalizeCycle normalizes a cycle path to a unique string representation.
func NormalizeCycle(path []string) string {
	if len(path) <= 1 {
		return ""
	}
	elems := path
	if len(path) > 1 && path[0] == path[len(path)-1] {
		elems = path[:len(path)-1]
	}
	if len(elems) == 0 {
		return ""
	}
	minIdx := 0
	for i := 1; i < len(elems); i++ {
		if elems[i] < elems[minIdx] {
			minIdx = i
		}
	}
	rotated := append([]string{}, elems[minIdx:]...)
	rotated = append(rotated, elems[:minIdx]...)
	return strings.Join(rotated, " -> ")
}

// CompareDegradation detects new architectural rule violations or dependency cycles
// introduced since the most recent checkpoint.
func (s *Store) CompareDegradation(ctx context.Context, projectID int64) ([]string, error) {
	checkpoints, err := s.ListCheckpoints(ctx, projectID)
	if err != nil || len(checkpoints) == 0 {
		return nil, nil // No base checkpoint to compare
	}
	lastCheckpoint := checkpoints[0]

	snapshot, err := s.GetCheckpointSnapshot(ctx, projectID, lastCheckpoint)
	if err != nil {
		return nil, err
	}

	// 1. Compare cycles
	currentCycles, err := s.DetectCycles(ctx, projectID)
	if err != nil {
		return nil, err
	}
	oldCycles := s.DetectCyclesInSnapshot(snapshot)

	oldCyclesMap := make(map[string]bool)
	for _, cyc := range oldCycles {
		if norm := NormalizeCycle(cyc); norm != "" {
			oldCyclesMap[norm] = true
		}
	}

	var degradations []string
	for _, cyc := range currentCycles {
		if norm := NormalizeCycle(cyc); norm != "" && !oldCyclesMap[norm] {
			degradations = append(degradations, fmt.Sprintf("New dependency cycle introduced: %s", norm))
		}
	}

	// 2. Compare forbidden dependencies
	rowsRules, err := s.db.QueryContext(ctx, s.query("SELECT src_layer, tgt_layer, allowed, severity FROM layer_rules"))
	if err != nil {
		return degradations, nil // Skip rule validation if missing
	}
	defer rowsRules.Close()

	rules := make(map[ruleKey]struct {
		allowed  bool
		severity string
	})
	for rowsRules.Next() {
		var src, tgt, sev string
		var allowedInt int
		if err := rowsRules.Scan(&src, &tgt, &allowedInt, &sev); err == nil {
			rules[ruleKey{src, tgt}] = struct {
				allowed  bool
				severity string
			}{allowedInt == 1, sev}
		}
	}

	// Calculate old violations in memory from checkpoint snapshot
	oldVMap := make(map[string]bool)
	oldViolations := computeSnapshotViolations(snapshot, rules)
	for _, v := range oldViolations {
		oldVMap[v.Location+":"+v.Message] = true
	}

	// Get current active violations from db (calculated during audits)
	_, _ = s.db.ExecContext(ctx, "DELETE FROM violations")
	_ = s.AuditArchitecture(ctx, projectID)
	rowsV, err := s.db.QueryContext(ctx, s.query("SELECT file, rule_ref, recommendation FROM violations"))
	if err == nil {
		defer rowsV.Close()
		for rowsV.Next() {
			var file, rule, rec string
			if err := rowsV.Scan(&file, &rule, &rec); err == nil {
				key := file + ":" + rec
				if !oldVMap[key] {
					degradations = append(degradations, fmt.Sprintf("New architectural violation in %s: %s", file, rec))
				}
			}
		}
	}

	return degradations, nil
}

// computeSnapshotViolations replicates AuditArchitecture rules logic over a serialized snapshot.
func computeSnapshotViolations(snapshot *ProjectSnapshot, rules map[ruleKey]struct {
	allowed  bool
	severity string
}) []dna.Violation {
	var violations []dna.Violation

	// Maps file ID to info
	type fileInfo struct {
		relPath string
		layer   string
		lang    string
	}
	filesMap := make(map[int64]fileInfo)
	for _, f := range snapshot.Files {
		ext := filepath.Ext(f.RelPath)
		lang := "generic"
		if ext == ".go" {
			lang = "go"
		} else if ext == ".java" {
			lang = "java"
		}
		filesMap[f.ID] = fileInfo{f.RelPath, f.Layer, lang}
	}

	// Group imports by file ID
	fileImports := make(map[int64][]string)
	for _, n := range snapshot.ASTNodes {
		if n.NodeType == "import" {
			fileImports[n.FileID] = append(fileImports[n.FileID], n.Name)
		}
	}

	for fileID, imports := range fileImports {
		fInfo, exists := filesMap[fileID]
		if !exists || fInfo.layer == "" {
			continue
		}

		for _, imp := range imports {
			for _, otherF := range snapshot.Files {
				if otherF.ID == fileID || otherF.Layer == "" || otherF.Layer == fInfo.layer {
					continue
				}

				matched := false
				if fInfo.lang == "go" && filepath.Ext(otherF.RelPath) == ".go" {
					dir := filepath.Dir(otherF.RelPath)
					if dir != "." && dir != "/" && strings.HasSuffix(imp, dir) {
						matched = true
					}
				} else if fInfo.lang == "java" && filepath.Ext(otherF.RelPath) == ".java" {
					javaIdx := strings.Index(otherF.RelPath, "/java/")
					if javaIdx != -1 {
						classPath := otherF.RelPath[javaIdx+6:]
						classPath = strings.TrimSuffix(classPath, ".java")
						classPath = strings.ReplaceAll(classPath, "/", ".")
						if strings.HasPrefix(imp, classPath) || strings.HasPrefix(classPath, imp) {
							matched = true
						}
					}
				} else {
					// Generic import matcher (subpath or name match)
					otherName := strings.TrimSuffix(filepath.Base(otherF.RelPath), filepath.Ext(otherF.RelPath))
					if strings.Contains(imp, otherName) {
						matched = true
					}
				}

				if matched {
					r, ok := rules[ruleKey{fInfo.layer, otherF.Layer}]
					if ok && !r.allowed {
						violations = append(violations, dna.Violation{
							Location: fInfo.relPath,
							Severity: r.severity,
							Rule:     "layer-dependency",
							Message:  fmt.Sprintf("illegal dependency: %s (%s) imports %s (%s)", fInfo.relPath, fInfo.layer, otherF.RelPath, otherF.Layer),
						})
					}
				}
			}
		}
	}

	return violations
}

// GetDependencyHeatmap tracks dependency churn across all saved checkpoints
// and returns a frequency map counting how many times each (source -> target) edge has changed.
func (s *Store) GetDependencyHeatmap(ctx context.Context, projectID int64) (map[string]int, error) {
	checkpoints, err := s.ListCheckpoints(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if len(checkpoints) < 2 {
		return nil, nil // Need at least two snapshots to calculate transitions
	}

	// Sort checkpoints chronologically
	// ListCheckpoints returns checkpoints ordered by created_at DESC, so we reverse it.
	var chronological []string
	for i := len(checkpoints) - 1; i >= 0; i-- {
		chronological = append(chronological, checkpoints[i])
	}

	var snapshots []*ProjectSnapshot
	for _, cp := range chronological {
		snap, err := s.GetCheckpointSnapshot(ctx, projectID, cp)
		if err == nil {
			snapshots = append(snapshots, snap)
		}
	}

	heatmap := make(map[string]int)
	if len(snapshots) < 2 {
		return nil, nil
	}

	// Helper to extract a set of "SrcName -> TgtName" edges from a snapshot
	extractEdges := func(snap *ProjectSnapshot) map[string]string {
		nodeNames := make(map[int64]string)
		for _, n := range snap.ASTNodes {
			nodeNames[n.ID] = n.Name
		}
		edges := make(map[string]string)
		for _, d := range snap.Dependencies {
			src := nodeNames[d.SrcNodeID]
			tgt := nodeNames[d.TgtNodeID]
			if src != "" && tgt != "" {
				edges[src+" -> "+tgt] = d.DepType
			}
		}
		return edges
	}

	var lastEdges map[string]string
	for idx, snap := range snapshots {
		currentEdges := extractEdges(snap)
		if idx > 0 {
			// Compare currentEdges against lastEdges
			allKeys := make(map[string]bool)
			for k := range lastEdges {
				allKeys[k] = true
			}
			for k := range currentEdges {
				allKeys[k] = true
			}

			for edge := range allKeys {
				oldType, wasInOld := lastEdges[edge]
				newType, isInNew := currentEdges[edge]
				if wasInOld != isInNew || (wasInOld && isInNew && oldType != newType) {
					// Edge was added, removed, or changed relation type
					heatmap[edge]++
				}
			}
		}
		lastEdges = currentEdges
	}

	return heatmap, nil
}
