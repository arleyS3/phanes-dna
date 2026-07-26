package store

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"
)

// SavePredictedBundle inserts or updates a pre-warmed context bundle for a project and trigger file.
func (s *Store) SavePredictedBundle(ctx context.Context, projectID int64, triggerFile, bundleText string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO predicted_bundles (project_id, trigger_file, bundle_text, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(project_id, trigger_file) DO UPDATE SET
			bundle_text = excluded.bundle_text,
			updated_at = excluded.updated_at
	`, projectID, triggerFile, bundleText, now)
	if err != nil {
		return fmt.Errorf("save predicted bundle: %w", err)
	}
	return nil
}

// GetPredictedBundle retrieves the cached predicted bundle for the given file, if any.
func (s *Store) GetPredictedBundle(ctx context.Context, projectID int64, triggerFile string) (string, error) {
	var bundle string
	err := s.db.QueryRowContext(ctx, `
		SELECT bundle_text FROM predicted_bundles
		WHERE project_id = ? AND trigger_file = ?
	`, projectID, triggerFile).Scan(&bundle)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("get predicted bundle: %w", err)
	}
	return bundle, nil
}

// PredictContextBundle computes the predictive context bundle for a trigger file on the fly,
// fits it to the requested token budget, caches it, and returns the result.
func (s *Store) PredictContextBundle(ctx context.Context, projectID int64, triggerFile string, budget int) (string, error) {
	// 1. Resolve source file ID for triggerFile
	var triggerFileID int64
	err := s.db.QueryRowContext(ctx, `
		SELECT id FROM source_files WHERE project_id = ? AND rel_path = ?
	`, projectID, triggerFile).Scan(&triggerFileID)
	if err == sql.ErrNoRows {
		// If trigger file is not indexed yet, we can't find dependencies.
		return "", nil
	} else if err != nil {
		return "", fmt.Errorf("find trigger file: %w", err)
	}

	// 2. Query AST nodes in this file that are type declarations.
	rows, err := s.db.QueryContext(ctx, `
		SELECT id FROM ast_nodes
		WHERE file_id = ? AND node_type IN ('class', 'interface', 'struct_or_interface', 'enum', 'record')
	`, triggerFileID)
	if err != nil {
		return "", fmt.Errorf("query trigger types: %w", err)
	}
	defer rows.Close()

	var typeIDs []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err == nil {
			typeIDs = append(typeIDs, id)
		}
	}
	rows.Close()

	// 3. Find connected files and score them.
	scores := make(map[int64]int)
	weightMap := map[string]int{
		"injects":    100,
		"extends":    90,
		"implements": 90,
		"exposes":    80,
		"persists":   80,
		"uses":       60,
	}

	for _, typeID := range typeIDs {
		// Query direct incoming/outgoing dependencies
		depRows, err := s.db.QueryContext(ctx, `
			SELECT d.dep_type, sn.file_id AS src_file_id, tn.file_id AS tgt_file_id
			FROM dependencies d
			JOIN ast_nodes sn ON d.src_node_id = sn.id
			JOIN ast_nodes tn ON d.tgt_node_id = tn.id
			WHERE d.src_node_id = ? OR d.tgt_node_id = ?
		`, typeID, typeID)
		if err != nil {
			return "", fmt.Errorf("query dependencies for node %d: %w", typeID, err)
		}

		for depRows.Next() {
			var depType string
			var srcFileID, tgtFileID int64
			if err := depRows.Scan(&depType, &srcFileID, &tgtFileID); err == nil {
				// The related file is the one that is NOT the trigger file
				relatedFileID := srcFileID
				if srcFileID == triggerFileID {
					relatedFileID = tgtFileID
				}
				if relatedFileID == triggerFileID {
					continue // ignore self-dependency
				}
				weight := weightMap[depType]
				if weight == 0 {
					weight = 50
				}
				scores[relatedFileID] += weight
			}
		}
		depRows.Close()
	}

	// 4. Resolve file IDs to paths and sort by score.
	type scoredFile struct {
		id    int64
		path  string
		score int
	}
	var scoredFiles []scoredFile
	for fileID, score := range scores {
		var path string
		err := s.db.QueryRowContext(ctx, `
			SELECT rel_path FROM source_files WHERE id = ?
		`, fileID).Scan(&path)
		if err == nil {
			scoredFiles = append(scoredFiles, scoredFile{id: fileID, path: path, score: score})
		}
	}

	sort.Slice(scoredFiles, func(i, j int) bool {
		return scoredFiles[i].score > scoredFiles[j].score
	})

	// 5. Gather chunks. First trigger file, then scored files.
	fileIDsToFetch := []int64{triggerFileID}
	for i := 0; i < len(scoredFiles) && i < 5; i++ {
		fileIDsToFetch = append(fileIDsToFetch, scoredFiles[i].id)
	}

	var chunks []*dna.Chunk
	for _, fileID := range fileIDsToFetch {
		chunkRows, err := s.db.QueryContext(ctx, `
			SELECT c.chunk_idx, c.content, sf.rel_path
			FROM chunks c
			JOIN source_files sf ON c.file_id = sf.id
			WHERE c.file_id = ?
			ORDER BY c.chunk_idx
		`, fileID)
		if err != nil {
			return "", fmt.Errorf("query chunks for file %d: %w", fileID, err)
		}
		for chunkRows.Next() {
			var c dna.Chunk
			if err := chunkRows.Scan(&c.StartLine, &c.Content, &c.FilePath); err == nil {
				chunks = append(chunks, &c)
			}
		}
		chunkRows.Close()
	}

	// 6. Assemble and deduplicate card headers
	rawText := assembleScoredCards(chunks, budget)
	result := dna.FitBudget(rawText, budget, "")

	// Cache the result
	_ = s.SavePredictedBundle(ctx, projectID, triggerFile, result.Text)

	return result.Text, nil
}

func assembleScoredCards(chunks []*dna.Chunk, budget int) string {
	var lines []string
	seenHeader := make(map[string]bool)
	spent := 0

	for _, c := range chunks {
		var cardLines []string
		for _, line := range strings.Split(strings.TrimRight(c.Content, "\n"), "\n") {
			if strings.HasPrefix(line, dna.PrefixFile) {
				if seenHeader[line] {
					continue
				}
				seenHeader[line] = true
			}
			cardLines = append(cardLines, line)
		}
		if len(cardLines) == 0 {
			continue
		}

		cost := dna.EstimateTokens(strings.Join(cardLines, "\n"))
		if len(lines) > 0 && spent+cost > budget {
			break
		}
		lines = append(lines, cardLines...)
		spent += cost
	}

	return strings.Join(lines, "\n")
}
