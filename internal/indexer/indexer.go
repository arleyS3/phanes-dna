package indexer

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/arleyS3/phanes-dna/internal/analyzer"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
)

type Options struct {
	ExcludePatterns []string
	ParallelWorkers int
}

type Result struct {
	IndexedFiles int
	SkippedFiles int
	ParseErrors  []error
}

type job struct {
	absolutePath string
	relativePath string
	hash         string
}

type parsedFile struct {
	job
	source *dna.SourceFile
	err    error
}

// Index incrementally indexes supported source files. Parsing is concurrent,
// but persistence is sorted and serial to keep SQLite writes deterministic.
func Index(ctx context.Context, st *store.Store, projectID int64, root string, options Options) (Result, error) {
	if options.ParallelWorkers < 1 {
		options.ParallelWorkers = 1
	}
	existing, err := st.GetIndexedFilesMap(ctx, projectID)
	if err != nil {
		return Result{}, err
	}

	visited := make(map[string]bool)
	jobs := make([]job, 0)
	result := Result{}
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if excluded(rel, options.ExcludePatterns) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		if analyzer.NewRegistry().GetAnalyzer(path) == nil {
			return nil
		}
		visited[rel] = true
		hash, err := fileHash(path)
		if err != nil {
			result.ParseErrors = append(result.ParseErrors, fmt.Errorf("hash %s: %w", rel, err))
			return nil
		}
		if record, found := existing[rel]; found && record.Hash == hash {
			result.SkippedFiles++
			return nil
		}
		jobs = append(jobs, job{absolutePath: path, relativePath: rel, hash: hash})
		return nil
	})
	if err != nil {
		return result, err
	}

	parsed := parseJobs(ctx, jobs, options.ParallelWorkers)
	sort.Slice(parsed, func(i, j int) bool { return parsed[i].relativePath < parsed[j].relativePath })
	for _, item := range parsed {
		if item.err != nil {
			result.ParseErrors = append(result.ParseErrors, fmt.Errorf("parse %s: %w", item.relativePath, item.err))
			continue
		}
		if record, found := existing[item.relativePath]; found {
			if err := st.DeleteSourceFile(ctx, record.ID); err != nil {
				return result, fmt.Errorf("delete previous %s: %w", item.relativePath, err)
			}
		}
		item.source.Path = item.relativePath
		item.source.Hash = item.hash
		fileID, err := st.InsertSourceFile(ctx, projectID, item.source)
		if err != nil {
			return result, fmt.Errorf("insert %s: %w", item.relativePath, err)
		}
		for i := range item.source.AST {
			if _, err := st.InsertASTNode(ctx, fileID, nil, &item.source.AST[i]); err != nil {
				return result, fmt.Errorf("insert AST for %s: %w", item.relativePath, err)
			}
		}
		for idx, card := range dna.CardsFromFile(item.source) {
			if _, err := st.InsertChunk(ctx, fileID, &dna.Chunk{
				FilePath: item.relativePath, StartLine: idx, EndLine: card.Line,
				Content: dna.PackCards([]dna.SymbolCard{card}),
			}); err != nil {
				return result, fmt.Errorf("insert card for %s: %w", item.relativePath, err)
			}
		}
		result.IndexedFiles++
	}

	for rel, record := range existing {
		if !visited[rel] {
			if err := st.DeleteSourceFile(ctx, record.ID); err != nil {
				return result, fmt.Errorf("delete removed %s: %w", rel, err)
			}
		}
	}
	if err := st.BuildSemanticGraph(ctx, projectID); err != nil {
		return result, fmt.Errorf("build semantic graph: %w", err)
	}
	if err := st.BuildStructuralEmbeddings(ctx, projectID); err != nil {
		return result, fmt.Errorf("build structural embeddings: %w", err)
	}
	return result, nil
}

func parseJobs(ctx context.Context, jobs []job, workers int) []parsedFile {
	in := make(chan job)
	out := make(chan parsedFile, len(jobs))
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			registry := analyzer.NewRegistry()
			for item := range in {
				if err := ctx.Err(); err != nil {
					out <- parsedFile{job: item, err: err}
					continue
				}
				anal := registry.GetAnalyzer(item.absolutePath)
				source, err := anal.AnalyzeFile(item.absolutePath)
				out <- parsedFile{job: item, source: source, err: err}
			}
		}()
	}
	go func() {
		for _, item := range jobs {
			in <- item
		}
		close(in)
		wg.Wait()
		close(out)
	}()
	parsed := make([]parsedFile, 0, len(jobs))
	for item := range out {
		parsed = append(parsed, item)
	}
	return parsed
}

func excluded(relativePath string, patterns []string) bool {
	relativePath = filepath.ToSlash(relativePath)
	for _, pattern := range patterns {
		pattern = filepath.ToSlash(strings.TrimSpace(pattern))
		if pattern == "" {
			continue
		}
		if strings.HasSuffix(pattern, "/") && strings.HasPrefix(relativePath, pattern) {
			return true
		}
		if matches, _ := filepath.Match(pattern, relativePath); matches {
			return true
		}
		if matches, _ := filepath.Match(pattern, filepath.Base(relativePath)); matches {
			return true
		}
	}
	return false
}

func fileHash(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
