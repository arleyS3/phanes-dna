package main

import (
	"context"
	"encoding/hex"
	"flag"
	"fmt"
	"hash/fnv"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/arleyS3/phanes-dna/internal/analyzer"
	"github.com/arleyS3/phanes-dna/internal/config"
	"github.com/arleyS3/phanes-dna/internal/dna"
	"github.com/arleyS3/phanes-dna/internal/doctor"
	"github.com/arleyS3/phanes-dna/internal/githooks"
	"github.com/arleyS3/phanes-dna/internal/mcp"
	"github.com/arleyS3/phanes-dna/internal/observability"
	"github.com/arleyS3/phanes-dna/internal/setup"
	"github.com/arleyS3/phanes-dna/internal/store"
	"github.com/arleyS3/phanes-dna/internal/tui"
	"github.com/arleyS3/phanes-dna/internal/watcher"
	"github.com/charmbracelet/huh"
)

func main() {
	rootPath, err := filepath.Abs(".")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error resolving project root: %v\n", err)
		os.Exit(1)
	}
	cfg, err := config.Load(rootPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading configuration: %v\n", err)
		os.Exit(1)
	}

	st, err := store.NewStore(cfg.Storage.DatabasePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error opening store: %v\n", err)
		os.Exit(1)
	}

	var command string
	if len(os.Args) < 2 {
		command = tui.RunInteractiveMenu()
	} else {
		command = os.Args[1]
	}

	if command == "exit" {
		fmt.Println("👋 Goodbye!")
		os.Exit(0)
	}

	switch command {
	case "analyze":
		runAnalyzeConfigured(st, cfg)
	case "watch":
		runWatch(st)
	case "serve":
		runServe(st, cfg)
	case "review":
		runReview(st, cfg)
	case "test-rules":
		runRuleTests()
	case "graph":
		runGraph(st)
	case "setup":
		runSetup()
	case "setup-rules":
		if err := setup.AskQuestionsAndGenerateRules(); err != nil {
			fmt.Fprintf(os.Stderr, "Rules setup failed: %v\n", err)
			os.Exit(1)
		}
	case "review-commit":
		if len(os.Args) < 3 {
			fmt.Println("Usage: phanes-dna review-commit <msg_file>")
			os.Exit(1)
		}
		rulesPath := filepath.Join(".", "PHANES_RULES.md")
		layerCtx := buildScopeLayerContext(st)
		if err := githooks.ValidateCommitMessageFromFile(os.Args[2], rulesPath, layerCtx); err != nil {
			fmt.Fprintf(os.Stderr, "❌ Phanes DNA: Commit validation error: %v\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	case "review-commit-sha":
		if len(os.Args) < 3 {
			fmt.Println("Usage: phanes-dna review-commit-sha <sha>")
			os.Exit(1)
		}
		rulesPath := filepath.Join(".", "PHANES_RULES.md")
		if err := githooks.ValidateCommitSha(os.Args[2], rulesPath); err != nil {
			fmt.Fprintf(os.Stderr, "❌ Phanes DNA: Commit validation error on SHA %s: %v\n", os.Args[2], err)
			os.Exit(1)
		}
		os.Exit(0)
	case "hooks":
		runHooks()
	case "doctor":
		doctor.RunDoctorChecks()
	case "tui":
		action := tui.RunInteractiveMenu()
		if action != "exit" {
			os.Args = []string{os.Args[0], action}
			main()
		}
	case "create-checkpoint":
		if len(os.Args) < 3 {
			fmt.Println("Usage: phanes-dna create-checkpoint <name>")
			os.Exit(1)
		}
		runCreateCheckpoint(st, os.Args[2])
	case "restore-checkpoint":
		if len(os.Args) < 3 {
			fmt.Println("Usage: phanes-dna restore-checkpoint <name>")
			os.Exit(1)
		}
		runRestoreCheckpoint(st, os.Args[2])
	case "list-checkpoints":
		runListCheckpoints(st)
	case "review-degradation":
		runReviewDegradation(st)
	case "heatmap":
		runHeatmap(st)
	case "version":
		fmt.Println("phanes-dna v0.5.0 (AI Agent Support + Call Graph)")
	default:
		printUsage()
		os.Exit(1)
	}
}

// buildScopeLayerContext resolves the current commit's staged/changed files
// via `git diff` and their architectural layers via the store's
// GetFileLayers, to power the optional, non-blocking scope-vs-layer
// cross-check in ValidateCommitMessageFromFile. It returns nil (skipping the
// cross-check silently) whenever git context or layer resolution is
// unavailable — this keeps the check strictly best-effort and never
// blocking on its own.
func buildScopeLayerContext(st *store.Store) *githooks.ScopeLayerContext {
	changedFiles := gitDiffCachedFiles()
	if len(changedFiles) == 0 {
		return nil
	}

	ctx := context.Background()
	absPath, err := filepath.Abs(".")
	if err != nil {
		return nil
	}

	proj, err := st.GetProjectByPath(ctx, absPath)
	if err != nil || proj == nil {
		return nil
	}

	fileLayers, err := st.GetFileLayers(ctx, proj.ID, changedFiles)
	if err != nil {
		return nil
	}

	return &githooks.ScopeLayerContext{
		ChangedFiles: changedFiles,
		FileLayers:   fileLayers,
	}
}

// gitDiffCachedFiles returns the list of staged file paths for the current
// commit (`git diff --cached --name-only`), or an empty slice if git is
// unavailable or the command fails.
func gitDiffCachedFiles() []string {
	cmd := exec.Command("git", "diff", "--cached", "--name-only")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}

	var files []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			files = append(files, line)
		}
	}
	return files
}

func printUsage() {
	fmt.Println("Phanes DNA — Resident Software Architect for AI Agents")
	fmt.Println("\nUsage:")
	fmt.Println("  phanes-dna                   Launch interactive terminal UI menu")
	fmt.Println("  phanes-dna serve             Start MCP stdio server (for OpenCode, Codex, Antigravity, Kiro)")
	fmt.Println("  phanes-dna analyze [path]    Analyze project and build the call graph")
	fmt.Println("  phanes-dna watch [path]      Start recursive file watcher & predictive pre-warmer")
	fmt.Println("  phanes-dna setup [agent]     Install MCP server configuration in AI Agent editors")
	fmt.Println("  phanes-dna review [--strict] [--ci] [--dry-run]  Audit architecture without blocking in dry-run mode")
	fmt.Println("  phanes-dna test-rules [path]  Run YAML architecture rule fixtures (default .phanes/rules_test.yaml)")
	fmt.Println("  phanes-dna doctor            Execute environment health & ecosystem diagnostics")
	fmt.Println("  phanes-dna create-checkpoint <name> Save current dependency graph checkpoint")
	fmt.Println("  phanes-dna restore-checkpoint <name> Restore graph from a saved checkpoint")
	fmt.Println("  phanes-dna list-checkpoints  List all saved checkpoints")
	fmt.Println("  phanes-dna review-degradation Compare current architecture to last checkpoint")
	fmt.Println("  phanes-dna heatmap           Show heatmap of dependency changes over time")
	fmt.Println("  phanes-dna version           Show binary version")
}

func runAnalyze(st *store.Store) {
	targetDir := "."
	if len(os.Args) > 2 {
		targetDir = os.Args[2]
	}

	absPath, err := filepath.Abs(targetDir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Invalid path: %v\n", err)
		os.Exit(1)
	}

	ctx := context.Background()
	projName := filepath.Base(absPath)
	var projID int64

	existingProj, err := st.GetProjectByPath(ctx, absPath)
	if err == nil && existingProj != nil {
		projID = existingProj.ID
		_ = st.UpdateProjectTimestamp(ctx, projID, time.Now())
	} else {
		projID, err = st.InsertProject(ctx, &dna.Project{
			Name:       projName,
			RootPath:   absPath,
			DetectedAt: time.Now(),
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Failed to insert project: %v\n", err)
			os.Exit(1)
		}
	}

	indexedFiles, err := st.GetIndexedFilesMap(ctx, projID)
	if err != nil {
		indexedFiles = make(map[string]store.IndexedFileRecord)
	}

	visitedFiles := make(map[string]bool)

	fmt.Printf("🔍 Analyzing multi-stack project '%s' at %s...\n", projName, absPath)
	registry := analyzer.NewRegistry()
	filesCount := 0

	err = filepath.Walk(absPath, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return nil
		}

		anal := registry.GetAnalyzer(path)
		if anal == nil {
			return nil
		}

		rel, _ := filepath.Rel(absPath, path)
		visitedFiles[rel] = true

		// Calculate file hash for incremental indexing check
		currentHash, err := calculateFileHash(path)
		if err != nil {
			fmt.Printf("  ⚠️ Failed to calculate hash for %s: %v\n", rel, err)
			return nil
		}

		if record, exists := indexedFiles[rel]; exists {
			if record.Hash == currentHash {
				// Hash matches, skip file re-indexing
				return nil
			}
			// Hash changed, remove old file info before inserting updated one
			if err := st.DeleteSourceFile(ctx, record.ID); err != nil {
				fmt.Printf("  ⚠️ Failed to delete old record for %s: %v\n", rel, err)
				return nil
			}
		}

		sf, err := anal.AnalyzeFile(path)
		if err != nil {
			fmt.Printf("  ⚠️ Failed to parse %s: %v\n", rel, err)
			return nil
		}
		sf.Path = rel
		sf.Hash = currentHash

		fileID, err := st.InsertSourceFile(ctx, projID, sf)
		if err != nil {
			return err
		}

		// Store AST nodes
		for _, node := range sf.AST {
			_, _ = st.InsertASTNode(ctx, fileID, nil, &node)
		}

		// Store one symbol-level context card per top-level symbol instead of the
		// whole file: this is what caps get_project_dna payloads (see
		// openspec/changes/context-telepathy-foundation).
		for idx, card := range dna.CardsFromFile(sf) {
			_, _ = st.InsertChunk(ctx, fileID, &dna.Chunk{
				FilePath:  rel,
				StartLine: idx,
				EndLine:   card.Line,
				Content:   dna.PackCards([]dna.SymbolCard{card}),
			})
		}

		filesCount++
		return nil
	})

	if err != nil {
		fmt.Fprintf(os.Stderr, "Analysis failed: %v\n", err)
		os.Exit(1)
	}

	// Clean up files deleted on disk
	for relPath, record := range indexedFiles {
		if !visitedFiles[relPath] {
			fmt.Printf("🗑️ File deleted on disk, removing from database: %s\n", relPath)
			_ = st.DeleteSourceFile(ctx, record.ID)
		}
	}

	// Rebuild the semantic dependency graph from indexed AST data.
	fmt.Println("🔗 Building semantic dependency graph (import-scoped, annotation-aware)...")
	if err := st.BuildSemanticGraph(ctx, projID); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: Failed to build semantic graph: %v\n", err)
	}
	fmt.Println("🧬 Building structural embeddings (64-dim fingerprints)...")
	if err := st.BuildStructuralEmbeddings(ctx, projID); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: Failed to build structural embeddings: %v\n", err)
	}

	fmt.Printf("✅ Analysis complete. Indexed %d multi-stack source files into project ID %d.\n", filesCount, projID)
}

// resolveServeProject picks the project the MCP server should serve and the path
// the file watcher should follow, given a working directory.
//
// Resolution is by working directory, NOT by "the first row in the database".
// Taking projects[0] meant any extra project row hijacked the server: a stray
// row made every tool answer from an empty project while the watcher followed a
// path that did not exist.
//
// When the working directory has no indexed project yet, the watcher still
// follows it and the caller is told to run `analyze`, so serve degrades into a
// usable state instead of silently serving the wrong project.
func resolveServeProject(ctx context.Context, st *store.Store, workingDir string) (int64, string) {
	absPath, err := filepath.Abs(workingDir)
	if err != nil {
		absPath = workingDir
	}

	if project, errGet := st.GetProjectByPath(ctx, absPath); errGet == nil && project != nil {
		return project.ID, project.RootPath
	}

	fmt.Fprintf(os.Stderr,
		"⚠️  Phanes DNA: no indexed project for %s; run 'phanes-dna analyze .' so the MCP tools have data.\n",
		absPath)

	return 1, absPath
}

func runServe(st *store.Store, cfg config.Config) {
	ctx := context.Background()
	var healthServer *http.Server
	if cfg.Observability.ListenAddr != "" {
		healthServer = &http.Server{
			Addr: cfg.Observability.ListenAddr,
			Handler: observability.NewHTTPHandler(observability.Default(), func(ctx context.Context) error {
				return st.RawDB().PingContext(ctx)
			}),
		}
		go func() {
			if err := healthServer.ListenAndServe(); err != nil && err != http.ErrServerClosed {
				fmt.Fprintf(os.Stderr, "Observability HTTP server stopped: %v\n", err)
			}
		}()
		defer healthServer.Shutdown(context.Background())
		fmt.Printf("📡 Health and Prometheus metrics available at %s/healthz and %s/metrics\n", cfg.Observability.ListenAddr, cfg.Observability.ListenAddr)
	}

	projID, projectPath := resolveServeProject(ctx, st, ".")
	if projectPath != "" {
		go func() {
			w, err := watcher.NewWatcher(projectPath, func(path string) {
				_ = watcher.IncrementalIndex(ctx, st, projID, path)
			})
			if err == nil {
				_ = w.Start(ctx)
			}
		}()
	}
	timeout, _ := cfg.TimeoutDuration()
	limit, _ := cfg.RateLimitPerMinute()
	if err := mcp.ServeStdioWithOptions(st, projID, mcp.ServerOptions{
		Timeout: timeout, RateLimitPerMinute: limit, ContextBudget: cfg.Context.Budget,
		Compression: dna.CompressionOptions{Language: cfg.Rules.Language, TechnicalTerms: cfg.Rules.TechnicalTerms}, Metrics: observability.Default(),
	}); err != nil {
		fmt.Fprintf(os.Stderr, "MCP server stopped: %v\n", err)
		os.Exit(1)
	}
}

func runReview(st *store.Store, cfg config.Config) {
	fs, strict, ci, dryRun, base := parseReviewFlags(cfg)
	if len(os.Args) > 2 {
		fs.Parse(os.Args[2:])
	}

	ctx := context.Background()
	root, _ := filepath.Abs(".")
	violations, err := st.GetViolationsWithRuleFiles(ctx, cfg.CustomRulesAbsolutePath(root))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to fetch violations: %v\n", err)
		os.Exit(1)
	}
	if *dryRun {
		fmt.Println("ℹ️  DRY-RUN: findings are displayed but this command will not block execution.")
	}
	if len(violations) == 0 {
		fmt.Println("✅ No architecture violations found.")
		return
	}
	observability.Default().ObserveViolations(violations)

	isNew := calculateRatchet(ctx, cfg, *base, violations)
	blockingCount := countBlockingViolations(violations, isNew)

	compression := dna.CompressionOptions{Language: cfg.Rules.Language, TechnicalTerms: cfg.Rules.TechnicalTerms}
	printReviewResults(*ci, violations, isNew, blockingCount, compression)

	if !*dryRun && (*strict || *ci) && blockingCount > 0 {
		os.Exit(1)
	}
}

func parseReviewFlags(cfg config.Config) (*flag.FlagSet, *bool, *bool, *bool, *string) {
	fs := flag.NewFlagSet("review", flag.ExitOnError)
	strict := fs.Bool("strict", cfg.Rules.StrictMode, "Exit with non-zero code if architecture violations are found")
	ci := fs.Bool("ci", false, "Output GitHub Actions annotations format")
	dryRun := fs.Bool("dry-run", false, "Report violations without returning a blocking exit code")
	base := fs.String("base", "", "Baseline git reference to compare code-health violations against (e.g. origin/main)")
	return fs, strict, ci, dryRun, base
}

func calculateRatchet(ctx context.Context, cfg config.Config, base string, violations []*dna.Violation) map[*dna.Violation]bool {
	isNew := make(map[*dna.Violation]bool)
	if base != "" {
		baselineViolations, changedFiles, errBase := getBaselineViolations(ctx, cfg, base)
		if errBase != nil {
			fmt.Fprintf(os.Stderr, "⚠️  Phanes DNA: baseline reference '%s' could not be audited: %v. Treating all violations as blocking.\n", base, errBase)
			for _, v := range violations {
				isNew[v] = true
			}
		} else {
			isNew = compareRatchet(violations, baselineViolations, changedFiles)
		}
	} else {
		for _, v := range violations {
			isNew[v] = true
		}
	}
	return isNew
}

func countBlockingViolations(violations []*dna.Violation, isNew map[*dna.Violation]bool) int {
	blockingCount := 0
	for _, v := range violations {
		if isNew[v] {
			blockingCount++
		}
	}
	return blockingCount
}

func printReviewResults(ci bool, violations []*dna.Violation, isNew map[*dna.Violation]bool, blockingCount int, compression dna.CompressionOptions) {
	if ci {
		fmt.Printf("::group::Phanes DNA Review (%d violations, %d blocking)\n", len(violations), blockingCount)
		for _, violation := range violations {
			message := dna.CompressWithOptions(violation.Message, dna.Normal, compression).Text
			if isNew[violation] {
				fmt.Printf("::error file=%s,title=%s::%s\n", violation.Location, violation.Rule, message)
			} else {
				fmt.Printf("::warning file=%s,title=%s::[PRE-EXISTING] %s\n", violation.Location, violation.Rule, message)
			}
		}
		fmt.Println("::endgroup::")
	} else {
		if blockingCount > 0 {
			fmt.Printf("🚨 Found %d blocking architecture/new code-health violation(s):\n", blockingCount)
		} else {
			fmt.Println("✅ No blocking violations found (all findings are pre-existing code-health warnings).")
		}

		for index, violation := range violations {
			message := dna.CompressWithOptions(violation.Message, dna.Normal, compression).Text
			prefix := "🚨 [BLOCK]"
			if !isNew[violation] {
				prefix = "⚠️  [WARN]"
			}
			fmt.Printf(" [%d] %s %s: %s (%s)\n     Location: %s\n     Caveman Summary: %s\n",
				index+1, prefix, violation.Rule, violation.Message, violation.Severity, violation.Location, message)
		}
	}
}

func runSetup() {
	var target string
	if len(os.Args) > 2 {
		target = os.Args[2]
	}

	if target == "rules" {
		if err := setup.AskQuestionsAndGenerateRules(); err != nil {
			fmt.Fprintf(os.Stderr, "Rules setup failed: %v\n", err)
			os.Exit(1)
		}
		return
	}

	var selectedAgents []string
	if target != "" && target != "all" {
		selectedAgents = []string{target}
	} else {
		// Run interactive multiselect TUI
		var err error
		selectedAgents, err = runInteractiveAgentSetupTUI()
		if err != nil {
			fmt.Fprintf(os.Stderr, "Setup cancelled or failed: %v\n", err)
			os.Exit(1)
		}
	}

	if len(selectedAgents) == 0 {
		fmt.Println("No agents selected. Setup finished.")
		return
	}

	for _, agent := range selectedAgents {
		fmt.Printf("⚙️ Setting up Phanes DNA MCP stdio server for target '%s'...\n", agent)
		if err := setup.InstallMCPConfig(agent); err != nil {
			fmt.Fprintf(os.Stderr, "  ❌ Setup failed for %s: %v\n", agent, err)
		} else {
			fmt.Printf("  ✅ Setup complete for %s.\n", agent)
		}
	}
	fmt.Println("\n🚀 MCP Setup complete. Restart your AI assistants to auto-discover Phanes DNA tools.")
}

func runInteractiveAgentSetupTUI() ([]string, error) {
	var selected []string

	// Default to selecting all of them
	defaultSelected := []string{"claude", "cursor", "antigravity", "opencode", "amazonq", "kiro"}
	selected = defaultSelected

	form := huh.NewForm(
		huh.NewGroup(
			huh.NewMultiSelect[string]().
				Title("🧬 Select AI coding agents to install Phanes DNA MCP server").
				Description("Use Space to toggle selection, Enter to confirm").
				Options(
					huh.NewOption("Claude Desktop (claude)", "claude"),
					huh.NewOption("Cursor Editor (cursor)", "cursor"),
					huh.NewOption("Antigravity CLI (antigravity)", "antigravity"),
					huh.NewOption("OpenCode (opencode)", "opencode"),
					huh.NewOption("Amazon Q (amazonq)", "amazonq"),
					huh.NewOption("Kiro IDE/CLI (kiro)", "kiro"),
				).
				Value(&selected),
		),
	)

	err := form.Run()
	if err != nil {
		return nil, err
	}
	return selected, nil
}

func runHooks() {
	if len(os.Args) < 3 {
		fmt.Println("Usage: phanes-dna hooks [install|uninstall] [type]")
		os.Exit(1)
	}

	sub := os.Args[2]
	gitDir, _ := os.Getwd()

	switch sub {
	case "install":
		hookType := "all"
		if len(os.Args) > 3 {
			hookType = os.Args[3]
		}
		if err := githooks.InstallHooks(gitDir, hookType); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to install hooks: %v\n", err)
			os.Exit(1)
		}
		fmt.Println("🚀 Git hooks installed successfully.")
	case "uninstall":
		if err := githooks.UninstallHooks(gitDir); err != nil {
			fmt.Fprintf(os.Stderr, "Failed to uninstall hooks: %v\n", err)
			os.Exit(1)
		}
	default:
		fmt.Println("Unknown subcommand for hooks. Use install or uninstall.")
		os.Exit(1)
	}
}

// runGraph genera y guarda el diagrama de arquitectura interactivo (Mermaid) de las dependencias.
func runGraph(st *store.Store) {
	ctx := context.Background()
	absPath, err := filepath.Abs(".")
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error al obtener la ruta absoluta: %v\n", err)
		os.Exit(1)
	}

	proj, err := st.GetProjectByPath(ctx, absPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: El proyecto no ha sido analizado aún. Ejecutá './phanes-dna analyze' primero.\n")
		os.Exit(1)
	}

	mermaidStr, err := st.GenerateMermaidGraph(ctx, proj.ID)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error al generar el gráfico: %v\n", err)
		os.Exit(1)
	}

	// Estructurar el archivo Markdown de salida
	var mdContent strings.Builder
	mdContent.WriteString("# 🗺️ Mapa de Arquitectura\n\n")
	mdContent.WriteString("Este diagrama de arquitectura interactivo fue generado de forma automática por **Phanes DNA** a partir del análisis estático de las dependencias e importaciones de tu código fuente.\n\n")
	mdContent.WriteString("```mermaid\n")
	mdContent.WriteString(mermaidStr)
	mdContent.WriteString("```\n")

	outPath := "PHANES_ARCHITECTURE.md"
	if err := os.WriteFile(outPath, []byte(mdContent.String()), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "Error al escribir el archivo: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("✅ Mapa de arquitectura autogenerado con éxito en '%s'.\n", outPath)
}

func calculateFileHash(path string) (string, error) {
	content, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	h := fnv.New64a()
	_, _ = h.Write(content)
	return hex.EncodeToString(h.Sum(nil)), nil
}
