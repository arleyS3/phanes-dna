package watcher

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/arleyS3/phanes-dna/internal/analyzer"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/fsnotify/fsnotify"
)

type Watcher struct {
	rootPath    string
	callback    func(string)
	watcher     *fsnotify.Watcher
	mu          sync.Mutex
	timers      map[string]*time.Timer
	useWatchman bool
	useGitWatch bool
	changeQueue chan string
}

// NewWatcher creates a recursive file watcher on rootPath.
func NewWatcher(rootPath string, callback func(string)) (*Watcher, error) {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}

	return &Watcher{
		rootPath:    rootPath,
		callback:    callback,
		watcher:     fw,
		timers:      make(map[string]*time.Timer),
		changeQueue: make(chan string, 1000),
	}, nil
}

// Start runs the watcher loop, exiting when context is cancelled.
func (w *Watcher) Start(ctx context.Context) error {
	go w.startQueueWorker(ctx)

	mode := strings.ToLower(os.Getenv("PHANES_WATCHER_MODE"))
	if mode == "" {
		if _, err := exec.LookPath("watchman"); err == nil {
			mode = "watchman"
		} else {
			mode = "fsnotify"
		}
	}

	switch mode {
	case "watchman":
		w.useWatchman = true
		fmt.Printf("🚀 Phanes DNA: Starting file watcher using Watchman in %s...\n", w.rootPath)
		return w.startWatchman(ctx)
	case "git":
		w.useGitWatch = true
		fmt.Printf("🚀 Phanes DNA: Starting file watcher using Git-based status in %s...\n", w.rootPath)
		return w.startGitWatch(ctx)
	default:
		fmt.Printf("🚀 Phanes DNA: Starting file watcher using fsnotify in %s...\n", w.rootPath)
		defer w.watcher.Close()

		if err := w.watchDirRecursive(w.rootPath); err != nil {
			return fmt.Errorf("initial watch failed: %w", err)
		}

		for {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case event, ok := <-w.watcher.Events:
				if !ok {
					return nil
				}
				w.handleEventFsnotify(event)
			case _, ok := <-w.watcher.Errors:
				if !ok {
					return nil
				}
			}
		}
	}
}

func (w *Watcher) handleEventFsnotify(event fsnotify.Event) {
	path := event.Name

	if event.Has(fsnotify.Create) {
		info, err := os.Stat(path)
		if err == nil && info.IsDir() {
			if !w.shouldIgnore(path) {
				_ = w.watchDirRecursive(path)
			}
			return
		}
	}

	if event.Has(fsnotify.Write) || event.Has(fsnotify.Create) {
		if w.shouldIgnore(path) {
			return
		}
		ext := strings.ToLower(filepath.Ext(path))
		if ext == ".go" || ext == ".java" || ext == ".ts" || ext == ".js" {
			w.changeQueue <- path
		}
	}
}

func (w *Watcher) startQueueWorker(ctx context.Context) {
	pending := make(map[string]bool)
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case path, ok := <-w.changeQueue:
			if !ok {
				return
			}
			w.mu.Lock()
			pending[path] = true
			w.mu.Unlock()
		case <-ticker.C:
			w.mu.Lock()
			if len(pending) > 0 {
				toProcess := make([]string, 0, len(pending))
				for p := range pending {
					toProcess = append(toProcess, p)
				}
				pending = make(map[string]bool)
				w.mu.Unlock()

				// Process sequentially
				for _, p := range toProcess {
					w.callback(p)
				}
			} else {
				w.mu.Unlock()
			}
		}
	}
}

func (w *Watcher) startWatchman(ctx context.Context) error {
	cmd := exec.CommandContext(ctx, "watchman", "watch", w.rootPath)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("watchman watch failed: %w", err)
	}

	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()

	startTime := time.Now().Unix()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			query := fmt.Sprintf(`["query", "%s", {"since": %d, "expression": ["anyof", ["suffix", "go"], ["suffix", "java"], ["suffix", "ts"], ["suffix", "js"]]}]`, w.rootPath, startTime)
			qCmd := exec.CommandContext(ctx, "watchman", "-j")
			qCmd.Stdin = strings.NewReader(query)
			out, err := qCmd.Output()
			if err == nil {
				type watchmanFile struct {
					Name   string `json:"name"`
					Exists bool   `json:"exists"`
				}
				type watchmanResp struct {
					Files []watchmanFile `json:"files"`
				}
				var resp watchmanResp
				if json.Unmarshal(out, &resp) == nil {
					for _, f := range resp.Files {
						absPath := filepath.Join(w.rootPath, f.Name)
						if !w.shouldIgnore(absPath) {
							w.changeQueue <- absPath
						}
					}
				}
			}
			startTime = time.Now().Unix()
		}
	}
}

func (w *Watcher) startGitWatch(ctx context.Context) error {
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	lastChecked := time.Now()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			cmd := exec.CommandContext(ctx, "git", "status", "--porcelain")
			cmd.Dir = w.rootPath
			out, err := cmd.Output()
			if err != nil {
				continue
			}

			lines := strings.Split(string(out), "\n")
			for _, line := range lines {
				if len(line) < 4 {
					continue
				}
				status := line[:2]
				relPath := strings.TrimSpace(line[3:])

				if strings.Contains(status, "M") || strings.Contains(status, "A") || strings.Contains(status, "?") {
					absPath := filepath.Join(w.rootPath, relPath)
					if w.shouldIgnore(absPath) {
						continue
					}
					ext := strings.ToLower(filepath.Ext(absPath))
					if ext == ".go" || ext == ".java" || ext == ".ts" || ext == ".js" {
						info, err := os.Stat(absPath)
						if err == nil && info.ModTime().After(lastChecked) {
							w.changeQueue <- absPath
						}
					}
				}
			}
			lastChecked = time.Now()
		}
	}
}

func (w *Watcher) watchDirRecursive(dir string) error {
	return filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if info.IsDir() {
			if w.shouldIgnore(path) {
				return filepath.SkipDir
			}
			_ = w.watcher.Add(path)
		}
		return nil
	})
}

func (w *Watcher) shouldIgnore(path string) bool {
	base := filepath.Base(path)
	if strings.HasPrefix(base, ".") && base != "." {
		return true
	}
	parts := strings.Split(filepath.ToSlash(path), "/")
	for _, p := range parts {
		if p == "node_modules" || p == "target" || p == "build" || p == "dist" || p == "out" || p == "bin" {
			return true
		}
	}
	return false
}


// IncrementalIndex parses a single file, deletes its old database records,
// inserts its updated AST/chunks, rebuilds the project semantic graph,
// and regenerates the predictive context bundle.
func IncrementalIndex(ctx context.Context, st *store.Store, projectID int64, filePath string) error {
	// 1. Get project
	proj, err := st.GetProject(ctx, projectID)
	if err != nil {
		return fmt.Errorf("get project: %w", err)
	}

	absPath, err := filepath.Abs(filePath)
	if err != nil {
		return err
	}

	rel, err := filepath.Rel(proj.RootPath, absPath)
	if err != nil {
		return err
	}

	// Calculate file hash
	newHash, err := calculateHash(filePath)
	if err != nil {
		return fmt.Errorf("calculate hash: %w", err)
	}

	// Check if already indexed with same hash
	var oldID int64
	var oldHash string
	err = st.RawDB().QueryRowContext(ctx, `
		SELECT id, content_hash FROM source_files WHERE project_id = ? AND rel_path = ?
	`, projectID, rel).Scan(&oldID, &oldHash)
	if err == nil && oldHash == newHash {
		// No change, skip
		return nil
	}

	// 2. Parse file
	registry := analyzer.NewRegistry()
	anal := registry.GetAnalyzer(filePath)
	if anal == nil {
		return nil // skip unsupported files
	}

	sf, err := anal.AnalyzeFile(filePath)
	if err != nil {
		return fmt.Errorf("analyze file %s: %w", filePath, err)
	}
	sf.Path = rel
	sf.Hash = newHash

	// 3. Delete old file records
	if oldID > 0 {
		if err := st.DeleteSourceFile(ctx, oldID); err != nil {
			return fmt.Errorf("delete old source file %d: %w", oldID, err)
		}
	}

	// 4. Insert updated source file
	fileID, err := st.InsertSourceFile(ctx, projectID, sf)
	if err != nil {
		return fmt.Errorf("insert source file: %w", err)
	}

	// Store AST nodes
	for _, node := range sf.AST {
		_, _ = st.InsertASTNode(ctx, fileID, nil, &node)
	}

	// Store chunks
	for idx, card := range dna.CardsFromFile(sf) {
		_, _ = st.InsertChunk(ctx, fileID, &dna.Chunk{
			FilePath:  rel,
			StartLine: idx,
			EndLine:   card.Line,
			Content:   dna.PackCards([]dna.SymbolCard{card}),
		})
	}

	// 5. Rebuild semantic graph
	if err := st.BuildSemanticGraph(ctx, projectID); err != nil {
		return fmt.Errorf("rebuild semantic graph: %w", err)
	}

	// 6. Rebuild structural embeddings
	if err := st.BuildStructuralEmbeddings(ctx, projectID); err != nil {
		return fmt.Errorf("build structural embeddings: %w", err)
	}

	// 7. Pre-warm predicted bundle
	budget := 800 // default budget
	if raw := strings.TrimSpace(os.Getenv("PHANES_CONTEXT_BUDGET")); raw != "" {
		if n, parseErr := strconv.Atoi(raw); parseErr == nil && n > 0 {
			budget = n
		}
	}
	_, _ = st.PredictContextBundle(ctx, projectID, rel, budget)

	return nil
}

func calculateHash(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	h := fnv.New64a()
	_, _ = h.Write(content)
	return hex.EncodeToString(h.Sum(nil)), nil
}
