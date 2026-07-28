package store

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/arleyS3/phanes-dna/internal/dna"

	_ "github.com/lib/pq"
	_ "modernc.org/sqlite"
)

// translatePlaceholders transforms '?' SQL query parameters to Postgres '$N' style
func translatePlaceholders(query string) string {
	var sb strings.Builder
	paramIdx := 1
	inString := false
	var escape bool
	for i := 0; i < len(query); i++ {
		c := query[i]
		if c == '\'' {
			if !escape {
				inString = !inString
			}
		}
		if c == '\\' {
			escape = !escape
		} else {
			escape = false
		}
		if c == '?' && !inString {
			sb.WriteString(fmt.Sprintf("$%d", paramIdx))
			paramIdx++
		} else {
			sb.WriteByte(c)
		}
	}
	return sb.String()
}

// queryLoggerDB intercepts queries to translate placeholders for Postgres support
type queryLoggerDB struct {
	*sql.DB
	isPostgres bool
}

func (db queryLoggerDB) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if db.isPostgres {
		query = translatePlaceholders(query)
	}
	return db.DB.ExecContext(ctx, query, args...)
}

func (db queryLoggerDB) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if db.isPostgres {
		query = translatePlaceholders(query)
	}
	return db.DB.QueryContext(ctx, query, args...)
}

func (db queryLoggerDB) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if db.isPostgres {
		query = translatePlaceholders(query)
	}
	return db.DB.QueryRowContext(ctx, query, args...)
}

func (db queryLoggerDB) QueryRow(query string, args ...any) *sql.Row {
	if db.isPostgres {
		query = translatePlaceholders(query)
	}
	return db.DB.QueryRow(query, args...)
}

func (db queryLoggerDB) Exec(query string, args ...any) (sql.Result, error) {
	if db.isPostgres {
		query = translatePlaceholders(query)
	}
	return db.DB.Exec(query, args...)
}

func (db queryLoggerDB) BeginTx(ctx context.Context, opts *sql.TxOptions) (queryLoggerTx, error) {
	tx, err := db.DB.BeginTx(ctx, opts)
	if err != nil {
		return queryLoggerTx{}, err
	}
	return queryLoggerTx{Tx: tx, isPostgres: db.isPostgres}, nil
}

func (db queryLoggerDB) Begin() (queryLoggerTx, error) {
	tx, err := db.DB.Begin()
	if err != nil {
		return queryLoggerTx{}, err
	}
	return queryLoggerTx{Tx: tx, isPostgres: db.isPostgres}, nil
}

type queryLoggerTx struct {
	*sql.Tx
	isPostgres bool
}

func (tx queryLoggerTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if tx.isPostgres {
		query = translatePlaceholders(query)
	}
	return tx.Tx.ExecContext(ctx, query, args...)
}

func (tx queryLoggerTx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if tx.isPostgres {
		query = translatePlaceholders(query)
	}
	return tx.Tx.QueryContext(ctx, query, args...)
}

func (tx queryLoggerTx) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if tx.isPostgres {
		query = translatePlaceholders(query)
	}
	return tx.Tx.QueryRowContext(ctx, query, args...)
}

func (tx queryLoggerTx) PrepareContext(ctx context.Context, query string) (*sql.Stmt, error) {
	if tx.isPostgres {
		query = translatePlaceholders(query)
	}
	return tx.Tx.PrepareContext(ctx, query)
}

func (tx queryLoggerTx) Exec(query string, args ...any) (sql.Result, error) {
	if tx.isPostgres {
		query = translatePlaceholders(query)
	}
	return tx.Tx.Exec(query, args...)
}

func (tx queryLoggerTx) QueryRow(query string, args ...any) *sql.Row {
	if tx.isPostgres {
		query = translatePlaceholders(query)
	}
	return tx.Tx.QueryRow(query, args...)
}

// Store wraps a database with CRUD operations for Phanes DNA models.
type Store struct {
	db         queryLoggerDB
	isPostgres bool
}

// RawDB returns the underlying *sql.DB instance (mostly for testing).
func (s *Store) RawDB() *sql.DB {
	return s.db.DB
}

// query translates query placeholders if PostgreSQL is active
func (s *Store) query(q string) string {
	if s.isPostgres {
		return translatePlaceholders(q)
	}
	return q
}

// insertAndGetID handles single inserts returning lastInsertId correctly on both backends
func (s *Store) insertAndGetID(ctx context.Context, query string, args ...any) (int64, error) {
	if s.isPostgres {
		pqQuery := translatePlaceholders(query) + " RETURNING id"
		var id int64
		err := s.db.DB.QueryRowContext(ctx, pqQuery, args...).Scan(&id)
		return id, err
	}
	res, err := s.db.DB.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// NewStore opens (or creates) a SQLite or PostgreSQL database.
func NewStore(path string) (*Store, error) {
	var db *sql.DB
	var err error
	isPostgres := strings.HasPrefix(path, "postgres://") || strings.HasPrefix(path, "postgresql://")

	if isPostgres {
		db, err = sql.Open("postgres", path)
	} else {
		db, err = sql.Open("sqlite", path)
	}
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}

	if !isPostgres {
		// Sensible pragmas for performance and concurrency.
		pragmas := []string{
			"PRAGMA journal_mode=WAL",
			"PRAGMA busy_timeout=5000",
			"PRAGMA foreign_keys=ON",
		}
		for _, p := range pragmas {
			if _, err := db.Exec(p); err != nil {
				_ = db.Close()
				return nil, fmt.Errorf("%s: %w", p, err)
			}
		}
	}

	s := &Store{db: queryLoggerDB{DB: db, isPostgres: isPostgres}, isPostgres: isPostgres}
	if err := s.migrate(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

// Close releases the database connection.
func (s *Store) Close() error {
	return s.db.Close()
}

// ---------------------------------------------------------------------------
// Projects
// ---------------------------------------------------------------------------

// InsertProject stores a project and returns its row ID.
func (s *Store) InsertProject(ctx context.Context, p *dna.Project) (int64, error) {
	return s.insertAndGetID(ctx,
		`INSERT INTO projects(name, root_path, analyzed_at) VALUES(?, ?, ?)`,
		p.Name, p.RootPath, p.DetectedAt.UTC().Format(time.RFC3339))
}

// GetProject retrieves a project by ID.
func (s *Store) GetProject(ctx context.Context, id int64) (*dna.Project, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, root_path, analyzed_at FROM projects WHERE id = ?`, id)
	var p dna.Project
	var analyzedAt string
	if err := row.Scan(&p.ID, &p.Name, &p.RootPath, &analyzedAt); err != nil {
		return nil, fmt.Errorf("get project %d: %w", id, err)
	}
	t, err := time.Parse(time.RFC3339, analyzedAt)
	if err != nil {
		return nil, fmt.Errorf("parse analyzed_at %q: %w", analyzedAt, err)
	}
	p.DetectedAt = t
	return &p, nil
}

// GetProjectByPath busca un proyecto por su ruta raíz absoluta en SQLite.
func (s *Store) GetProjectByPath(ctx context.Context, path string) (*dna.Project, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT id, name, root_path, analyzed_at FROM projects WHERE root_path = ? ORDER BY id DESC LIMIT 1`, path)
	var p dna.Project
	var analyzedAt string
	if err := row.Scan(&p.ID, &p.Name, &p.RootPath, &analyzedAt); err != nil {
		return nil, fmt.Errorf("get project by path %s: %w", path, err)
	}
	t, err := time.Parse(time.RFC3339, analyzedAt)
	if err != nil {
		return nil, fmt.Errorf("parse analyzed_at %q: %w", analyzedAt, err)
	}
	p.DetectedAt = t
	return &p, nil
}

// ListProjects returns all stored projects.
func (s *Store) ListProjects(ctx context.Context) ([]*dna.Project, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, name, root_path, analyzed_at FROM projects ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()

	var projects []*dna.Project
	for rows.Next() {
		var p dna.Project
		var analyzedAt string
		if err := rows.Scan(&p.ID, &p.Name, &p.RootPath, &analyzedAt); err != nil {
			return nil, fmt.Errorf("scan project: %w", err)
		}
		t, err := time.Parse(time.RFC3339, analyzedAt)
		if err != nil {
			return nil, fmt.Errorf("parse analyzed_at %q: %w", analyzedAt, err)
		}
		p.DetectedAt = t
		projects = append(projects, &p)
	}
	return projects, rows.Err()
}

// ---------------------------------------------------------------------------
// SourceFiles
// ---------------------------------------------------------------------------

// InsertSourceFile stores a source file linked to a project and returns its row ID.
func (s *Store) InsertSourceFile(ctx context.Context, projectID int64, sf *dna.SourceFile) (int64, error) {
	layer := ""
	if len(sf.Layers) > 0 {
		layer = sf.Layers[0]
	}
	return s.insertAndGetID(ctx,
		`INSERT INTO source_files(project_id, rel_path, content_hash, package_path, layer) VALUES(?, ?, ?, ?, ?)`,
		projectID, sf.Path, sf.Hash, "", layer)
}

// GetSourceFilesByProject returns all source files for a given project.
func (s *Store) GetSourceFilesByProject(ctx context.Context, projectID int64) ([]*dna.SourceFile, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT rel_path, layer FROM source_files WHERE project_id = ? ORDER BY id`, projectID)
	if err != nil {
		return nil, fmt.Errorf("list source_files: %w", err)
	}
	defer rows.Close()

	var files []*dna.SourceFile
	for rows.Next() {
		var relPath, layer string
		if err := rows.Scan(&relPath, &layer); err != nil {
			return nil, fmt.Errorf("scan source_file: %w", err)
		}
		layers := []string{}
		if layer != "" {
			layers = append(layers, layer)
		}
		files = append(files, &dna.SourceFile{
			Path:   relPath,
			Layers: layers,
		})
	}
	return files, rows.Err()
}

// DeleteSourceFile deletes a source file by ID.
func (s *Store) DeleteSourceFile(ctx context.Context, id int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM source_files WHERE id = ?", id)
	return err
}

// UpdateProjectTimestamp updates the analyzed_at timestamp for a project.
func (s *Store) UpdateProjectTimestamp(ctx context.Context, projectID int64, t time.Time) error {
	_, err := s.db.ExecContext(ctx, "UPDATE projects SET analyzed_at = ? WHERE id = ?",
		t.UTC().Format(time.RFC3339), projectID)
	return err
}

type IndexedFileRecord struct {
	ID   int64
	Hash string
}

// GetIndexedFilesMap returns a map of relative file path to IndexedFileRecord.
func (s *Store) GetIndexedFilesMap(ctx context.Context, projectID int64) (map[string]IndexedFileRecord, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, rel_path, content_hash FROM source_files WHERE project_id = ?`, projectID)
	if err != nil {
		return nil, fmt.Errorf("query indexed files: %w", err)
	}
	defer rows.Close()

	res := make(map[string]IndexedFileRecord)
	for rows.Next() {
		var id int64
		var relPath, hash string
		if err := rows.Scan(&id, &relPath, &hash); err != nil {
			return nil, err
		}
		res[relPath] = IndexedFileRecord{ID: id, Hash: hash}
	}
	return res, rows.Err()
}

// ---------------------------------------------------------------------------
// ASTNodes
// ---------------------------------------------------------------------------

// InsertASTNode stores an AST node and returns its row ID. Set parentID to nil for root nodes.
func (s *Store) InsertASTNode(ctx context.Context, fileID int64, parentID *int64, n *dna.ASTNode) (int64, error) {
	annJSON, err := json.Marshal(n.Children)
	if err != nil {
		return 0, fmt.Errorf("marshal annotations: %w", err)
	}

	return s.insertAndGetID(ctx,
		`INSERT INTO ast_nodes(file_id, parent_id, node_type, name, annotations_json, start_line) VALUES(?, ?, ?, ?, ?, ?)`,
		fileID, parentID, n.Type, n.Name, string(annJSON), n.Line)
}

// GetASTNodesByFile returns all AST nodes for a given source file, organised as a flat list.
// The caller can reconstruct the tree by matching parent_id.
func (s *Store) GetASTNodesByFile(ctx context.Context, fileID int64) ([]*dna.ASTNode, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, parent_id, node_type, name, start_line FROM ast_nodes WHERE file_id = ? ORDER BY id`, fileID)
	if err != nil {
		return nil, fmt.Errorf("list ast_nodes: %w", err)
	}
	defer rows.Close()

	var nodes []*dna.ASTNode
	for rows.Next() {
		var n dna.ASTNode
		var id int64
		var parentID sql.NullInt64
		if err := rows.Scan(&id, &parentID, &n.Type, &n.Name, &n.Line); err != nil {
			return nil, fmt.Errorf("scan ast_node: %w", err)
		}
		nodes = append(nodes, &n)
	}
	return nodes, rows.Err()
}

// ---------------------------------------------------------------------------
// Dependencies
// ---------------------------------------------------------------------------

// InsertDependency stores a dependency edge between two AST nodes and returns its row ID.
func (s *Store) InsertDependency(ctx context.Context, d *dna.Dependency) (int64, error) {
	return s.insertAndGetID(ctx,
		`INSERT INTO dependencies(src_node_id, tgt_node_id, dep_type) VALUES(?, ?, ?)`,
		0, 0, d.Type)
}

// GetDependencies returns all stored dependencies.
func (s *Store) GetDependencies(ctx context.Context) ([]*dna.Dependency, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT dep_type FROM dependencies ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list dependencies: %w", err)
	}
	defer rows.Close()

	var deps []*dna.Dependency
	for rows.Next() {
		var d dna.Dependency
		if err := rows.Scan(&d.Type); err != nil {
			return nil, fmt.Errorf("scan dependency: %w", err)
		}
		deps = append(deps, &d)
	}
	return deps, rows.Err()
}

// ---------------------------------------------------------------------------
// LayerRules
// ---------------------------------------------------------------------------

// InsertLayerRule stores a layer rule and returns its row ID.
func (s *Store) InsertLayerRule(ctx context.Context, r *dna.LayerRule) (int64, error) {
	allowedInt := 0
	if r.Allowed {
		allowedInt = 1
	}
	return s.insertAndGetID(ctx,
		`INSERT INTO layer_rules(src_layer, tgt_layer, allowed, severity) VALUES(?, ?, ?, ?)`,
		r.Layer, r.TargetLayer, allowedInt, r.Severity)
}

// GetLayerRules returns all stored layer rules.
func (s *Store) GetLayerRules(ctx context.Context) ([]*dna.LayerRule, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT src_layer, tgt_layer, allowed, severity FROM layer_rules ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list layer_rules: %w", err)
	}
	defer rows.Close()

	var rules []*dna.LayerRule
	for rows.Next() {
		var r dna.LayerRule
		var allowed int
		if err := rows.Scan(&r.Layer, &r.TargetLayer, &allowed, &r.Severity); err != nil {
			return nil, fmt.Errorf("scan layer_rule: %w", err)
		}
		r.Allowed = (allowed != 0)
		rules = append(rules, &r)
	}
	return rules, rows.Err()
}

// ---------------------------------------------------------------------------
// Chunks
// ---------------------------------------------------------------------------

// InsertChunk stores a chunk (embedding is optional) and returns its row ID.
func (s *Store) InsertChunk(ctx context.Context, fileID int64, c *dna.Chunk) (int64, error) {
	var emb []byte
	if len(c.Embedding) > 0 {
		emb = floatsToBytes(c.Embedding)
	}
	return s.insertAndGetID(ctx,
		`INSERT INTO chunks(file_id, chunk_idx, content, embedding) VALUES(?, ?, ?, ?)`,
		fileID, c.StartLine, c.Content, emb)
}

// GetChunksByFile returns all chunks for a given file.
func (s *Store) GetChunksByFile(ctx context.Context, fileID int64) ([]*dna.Chunk, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, chunk_idx, content, embedding FROM chunks WHERE file_id = ? ORDER BY chunk_idx`, fileID)
	if err != nil {
		return nil, fmt.Errorf("list chunks: %w", err)
	}
	defer rows.Close()

	var chunks []*dna.Chunk
	for rows.Next() {
		var c dna.Chunk
		var id int64
		var emb []byte
		if err := rows.Scan(&id, &c.StartLine, &c.Content, &emb); err != nil {
			return nil, fmt.Errorf("scan chunk: %w", err)
		}
		if emb != nil {
			c.Embedding = bytesToFloats(emb)
		}
		chunks = append(chunks, &c)
	}
	return chunks, rows.Err()
}

// ---------------------------------------------------------------------------
// Violations
// ---------------------------------------------------------------------------

// InsertViolation stores a violation and returns its row ID.
func (s *Store) InsertViolation(ctx context.Context, v *dna.Violation) (int64, error) {
	return s.insertAndGetID(ctx,
		`INSERT INTO violations(file, line, from_class, to_class, severity, rule_ref, recommendation) VALUES(?, ?, ?, ?, ?, ?, ?)`,
		v.Location, 0, "", "", v.Severity, v.Rule, v.Message)
}

// GetViolations returns all stored violations, recalculating active architecture rules first.
func (s *Store) GetViolations(ctx context.Context) ([]*dna.Violation, error) {
	_, _ = s.db.ExecContext(ctx, "DELETE FROM violations")

	projects, err := s.ListProjects(ctx)
	if err == nil {
		s.runAllAudits(ctx, projects)
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT id, file, severity, rule_ref, recommendation, line, from_class, to_class FROM violations ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list violations: %w", err)
	}
	defer rows.Close()

	violations, err := s.scanViolations(rows)
	if err != nil {
		return nil, err
	}

	if len(projects) > 0 {
		s.EnrichViolations(ctx, violations, projects[0].RootPath)
	}
	return violations, nil
}

func (s *Store) runAllAudits(ctx context.Context, projects []*dna.Project) {
	for _, p := range projects {
		mdPath := filepath.Join(p.RootPath, "PHANES_RULES.md")
		if _, errStat := os.Stat(mdPath); errStat == nil {
			_ = s.SyncRulesFromMarkdown(ctx, mdPath)
		}

		if errAud := s.AuditArchitecture(ctx, p.ID); errAud != nil {
			fmt.Fprintf(os.Stderr, "  ⚠️ Architecture audit failed for project %d: %v\n", p.ID, errAud)
		}

		if errNaming := s.AuditNamingConventions(ctx, p.ID); errNaming != nil {
			fmt.Fprintf(os.Stderr, "  ⚠️ Naming audit failed for project %d: %v\n", p.ID, errNaming)
		}

		if errEmoji := s.AuditNoEmojisInComments(ctx, p.ID); errEmoji != nil {
			fmt.Fprintf(os.Stderr, "  ⚠️ Emoji audit failed for project %d: %v\n", p.ID, errEmoji)
		}

		if errHealth := s.AuditCodeHealth(ctx, p.ID); errHealth != nil {
			fmt.Fprintf(os.Stderr, "  ⚠️ Code health audit failed for project %d: %v\n", p.ID, errHealth)
		}
	}
}

func (s *Store) scanViolations(rows *sql.Rows) ([]*dna.Violation, error) {
	var violations []*dna.Violation
	for rows.Next() {
		var v dna.Violation
		var line int
		var fromClass, toClass string
		if err := rows.Scan(&v.ID, &v.Location, &v.Severity, &v.Rule, &v.Message, &line, &fromClass, &toClass); err != nil {
			return nil, fmt.Errorf("scan violation: %w", err)
		}
		v.Line = line
		if strings.HasPrefix(v.Rule, "code-health") {
			v.Function = fromClass
		}
		violations = append(violations, &v)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return violations, nil
}

// AuditArchitecture recalculates architectural violations based on imported dependencies and layer rules.
func (s *Store) AuditArchitecture(ctx context.Context, projectID int64) error {
	// Rules are validated for the given projectID context.

	// 2. Load layer rules
	rowsRules, err := s.db.QueryContext(ctx, "SELECT src_layer, tgt_layer, allowed, severity FROM layer_rules")
	if err != nil {
		return fmt.Errorf("list layer rules: %w", err)
	}
	defer rowsRules.Close()

	type ruleKey struct {
		src string
		tgt string
	}
	rules := make(map[ruleKey]struct {
		allowed  bool
		severity string
	})
	for rowsRules.Next() {
		var src, tgt, sev string
		var allowedInt int
		if err := rowsRules.Scan(&src, &tgt, &allowedInt, &sev); err != nil {
			return err
		}
		rules[ruleKey{src, tgt}] = struct {
			allowed  bool
			severity string
		}{allowedInt == 1, sev}
	}

	// 3. Load all project source files
	type sourceFileInfo struct {
		id      int64
		relPath string
		layer   string
		lang    string
	}
	rowsFiles, err := s.db.QueryContext(ctx, "SELECT id, rel_path, layer FROM source_files WHERE project_id = ?", projectID)
	if err != nil {
		return fmt.Errorf("list source files: %w", err)
	}
	defer rowsFiles.Close()

	var files []sourceFileInfo
	for rowsFiles.Next() {
		var f sourceFileInfo
		if err := rowsFiles.Scan(&f.id, &f.relPath, &f.layer); err != nil {
			return err
		}

		// Infer language from file extension
		ext := filepath.Ext(f.relPath)
		if ext == ".go" {
			f.lang = "go"
		} else if ext == ".java" {
			f.lang = "java"
		}

		files = append(files, f)
	}

	// 4. Audit imports for each file
	for _, f := range files {
		if f.layer == "" {
			continue
		}

		rowsImports, err := s.db.QueryContext(ctx, "SELECT name, start_line FROM ast_nodes WHERE file_id = ? AND node_type = 'import'", f.id)
		if err != nil {
			return fmt.Errorf("list imports for %s: %w", f.relPath, err)
		}

		type importInfo struct {
			name string
			line int
		}
		var imports []importInfo
		for rowsImports.Next() {
			var imp importInfo
			if err := rowsImports.Scan(&imp.name, &imp.line); err == nil {
				imports = append(imports, imp)
			}
		}
		rowsImports.Close()

		for _, imp := range imports {
			for _, otherF := range files {
				if otherF.id == f.id || otherF.layer == "" || otherF.layer == f.layer {
					continue
				}

				matched := false

				if f.lang == "go" && otherF.lang == "go" {
					dir := filepath.Dir(otherF.relPath)
					if dir != "." && dir != "/" && strings.HasSuffix(imp.name, dir) {
						matched = true
					}
				} else if f.lang == "java" && otherF.lang == "java" {
					javaIdx := strings.Index(otherF.relPath, "/java/")
					if javaIdx != -1 {
						classPath := otherF.relPath[javaIdx+6:]
						classPath = strings.TrimSuffix(classPath, ".java")
						classPath = strings.ReplaceAll(classPath, "/", ".")
						pkgPath := classPath
						lastDot := strings.LastIndex(classPath, ".")
						if lastDot != -1 {
							pkgPath = classPath[:lastDot]
						}

						cleanImp := strings.TrimPrefix(imp.name, "import ")
						cleanImp = strings.TrimSuffix(cleanImp, ";")
						cleanImp = strings.TrimSpace(cleanImp)

						if cleanImp == classPath || cleanImp == pkgPath+".*" {
							matched = true
						}
					}
				}

				if matched {
					r, hasRule := rules[ruleKey{f.layer, otherF.layer}]
					if hasRule && !r.allowed {
						recommendation := fmt.Sprintf("Capa '%s' tiene prohibido importar '%s' (violación en %s hacia %s).", f.layer, otherF.layer, f.relPath, otherF.relPath)
						ruleRef := fmt.Sprintf("%s-imports-%s", f.layer, otherF.layer)

						_, _ = s.db.ExecContext(ctx,
							`INSERT INTO violations(file, line, from_class, to_class, severity, rule_ref, recommendation)
							 VALUES(?, ?, ?, ?, ?, ?, ?)`,
							f.relPath, imp.line, f.layer, otherF.layer, r.severity, ruleRef, recommendation)
					}
				}
			}
		}
	}

	return nil
}

// AuditNamingConventions valida si los nombres de los archivos fuente cumplen con los patrones definidos en PHANES_RULES.md.
func (s *Store) AuditNamingConventions(ctx context.Context, projectID int64) error {
	// 1. Obtener la ruta raíz del proyecto para ubicar PHANES_RULES.md
	var rootPath string
	err := s.db.QueryRowContext(ctx, "SELECT root_path FROM projects WHERE id = ?", projectID).Scan(&rootPath)
	if err != nil {
		return fmt.Errorf("get project root: %w", err)
	}

	rulesPath := filepath.Join(rootPath, "PHANES_RULES.md")
	if _, err := os.Stat(rulesPath); err != nil {
		// Si no existe el archivo de reglas, no hay nada que auditar
		return nil
	}

	// 2. Parsear el Case Style y los patrones definidos en PHANES_RULES.md
	caseStyle, patterns, err := parseNamingRules(rulesPath)
	if err != nil {
		return fmt.Errorf("parse naming rules: %w", err)
	}

	if len(patterns) == 0 {
		return nil
	}

	// 3. Obtener todos los archivos asociados al proyecto
	rows, err := s.db.QueryContext(ctx, "SELECT rel_path, layer FROM source_files WHERE project_id = ?", projectID)
	if err != nil {
		return fmt.Errorf("list source files: %w", err)
	}
	defer rows.Close()

	type fileInfo struct {
		relPath string
		layer   string
	}
	var files []fileInfo
	for rows.Next() {
		var f fileInfo
		if err := rows.Scan(&f.relPath, &f.layer); err == nil {
			files = append(files, f)
		}
	}

	// Expresión regular auxiliar según el estilo de mayúsculas/minúsculas
	getCaseStyleRegex := func(style string) string {
		switch strings.ToLower(strings.ReplaceAll(style, " ", "")) {
		case "snake_case":
			return `[a-z0-9]+(_[a-z0-9]+)*`
		case "kebab-case":
			return `[a-z0-9]+(-[a-z0-9]+)*`
		case "camelcase":
			return `[a-z0-9]+([A-Z][a-z0-9]+)*`
		case "pascalcase":
			return `[A-Z][a-z0-9]+([A-Z][a-z0-9]+)*`
		default:
			return `.+`
		}
	}

	// 4. Validar cada archivo indexado contra el patrón de su capa
	for _, f := range files {
		if f.layer == "" {
			continue
		}

		pattern, hasPattern := patterns[f.layer]
		if !hasPattern {
			continue
		}

		// Compilar el patrón de expresión regular
		token := "__NAME_TOKEN__"
		patternWithToken := strings.ReplaceAll(pattern, "[name]", token)
		escapedPattern := regexp.QuoteMeta(patternWithToken)
		regexStr := "^" + strings.ReplaceAll(escapedPattern, token, getCaseStyleRegex(caseStyle)) + "$"

		re, err := regexp.Compile(regexStr)
		if err != nil {
			continue
		}

		fileName := filepath.Base(f.relPath)
		if !re.MatchString(fileName) {
			recommendation := fmt.Sprintf("Nomenclatura inválida en capa '%s': el archivo '%s' no cumple con el patrón '%s' en formato '%s'.", f.layer, fileName, pattern, caseStyle)
			ruleRef := fmt.Sprintf("%s-naming-convention", f.layer)

			_, _ = s.db.ExecContext(ctx,
				`INSERT INTO violations(file, line, from_class, to_class, severity, rule_ref, recommendation)
				 VALUES(?, ?, ?, ?, ?, ?, ?)`,
				f.relPath, 1, f.layer, "", "warning", ruleRef, recommendation)
		}
	}

	return nil
}

func parseNamingRules(path string) (string, map[string]string, error) {
	caseStyle := "snake_case"
	patterns := make(map[string]string)

	file, err := os.Open(path)
	if err != nil {
		return caseStyle, patterns, err
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	inSection := false

	caseRegex := regexp.MustCompile(`(?i)-\s*case\s*style:\s*` + "`" + `([^` + "`" + `]+)` + "`")
	patternRegex := regexp.MustCompile(`(?i)-\s*([a-zA-Z0-9_\-]+):\s*` + "`" + `([^` + "`" + `]+)` + "`")

	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())

		if strings.HasPrefix(line, "##") {
			if strings.Contains(strings.ToLower(line), "naming") || strings.Contains(strings.ToLower(line), "scaffolding") {
				inSection = true
			} else {
				inSection = false
			}
			continue
		}

		if inSection {
			if match := caseRegex.FindStringSubmatch(line); len(match) > 1 {
				caseStyle = strings.TrimSpace(match[1])
			} else if match := patternRegex.FindStringSubmatch(line); len(match) > 1 {
				patterns[strings.TrimSpace(match[1])] = strings.TrimSpace(match[2])
			}
		}
	}

	return caseStyle, patterns, scanner.Err()
}

// AuditNoEmojisInComments scans project source files and records violations if comments contain emojis.
func (s *Store) AuditNoEmojisInComments(ctx context.Context, projectID int64) error {
	// 1. Get project root
	var rootPath string
	err := s.db.QueryRowContext(ctx, "SELECT root_path FROM projects WHERE id = ?", projectID).Scan(&rootPath)
	if err != nil {
		return fmt.Errorf("get project root: %w", err)
	}

	// 2. Get all files in project
	rows, err := s.db.QueryContext(ctx, "SELECT rel_path FROM source_files WHERE project_id = ?", projectID)
	if err != nil {
		return fmt.Errorf("list source files: %w", err)
	}
	defer rows.Close()

	var relPaths []string
	for rows.Next() {
		var path string
		if err := rows.Scan(&path); err == nil {
			relPaths = append(relPaths, path)
		}
	}

	// Rango de emojis comunes en Unicode
	emojiRegex := regexp.MustCompile(`[\x{1F300}-\x{1F9FF}\x{2600}-\x{26FF}\x{2700}-\x{27BF}]`)

	// 3. Inspeccionar cada archivo
	for _, relPath := range relPaths {
		fullPath := filepath.Join(rootPath, relPath)
		file, err := os.Open(fullPath)
		if err != nil {
			continue // omitir archivos no legibles
		}

		scanner := bufio.NewScanner(file)
		lineNum := 0
		for scanner.Scan() {
			lineNum++
			line := scanner.Text()
			trimmed := strings.TrimSpace(line)

			// Chequeo simple de delimitadores de comentarios según el lenguaje
			isComment := false
			commentText := ""
			ext := strings.ToLower(filepath.Ext(relPath))

			if ext == ".go" || ext == ".java" || ext == ".ts" || ext == ".tsx" {
				if idx := strings.Index(trimmed, "//"); idx != -1 {
					isComment = true
					commentText = trimmed[idx+2:]
				} else if strings.HasPrefix(trimmed, "*") {
					isComment = true
					commentText = trimmed[1:]
				}
			} else {
				if idx := strings.Index(trimmed, "#"); idx != -1 {
					isComment = true
					commentText = trimmed[idx+1:]
				}
			}

			if isComment && emojiRegex.MatchString(commentText) {
				recommendation := fmt.Sprintf("Los comentarios del código no deben contener emojis ni emoticones. Eliminá el emoji de la línea %d en '%s'.", lineNum, filepath.Base(relPath))
				ruleRef := "no-emojis-in-comments"

				_, _ = s.db.ExecContext(ctx,
					`INSERT INTO violations(file, line, from_class, to_class, severity, rule_ref, recommendation)
					 VALUES(?, ?, ?, ?, ?, ?, ?)`,
					relPath, lineNum, "", "", "warning", ruleRef, recommendation)
			}
		}
		file.Close()
	}

	return nil
}

// SyncRulesFromMarkdown reads PHANES_RULES.md from project root and populates layer_rules in SQLite.
func (s *Store) SyncRulesFromMarkdown(ctx context.Context, mdPath string) error {
	file, err := os.Open(mdPath)
	if err != nil {
		return fmt.Errorf("open rules markdown: %w", err)
	}
	defer file.Close()

	// Clear existing rules in DB
	_, err = s.db.ExecContext(ctx, "DELETE FROM layer_rules")
	if err != nil {
		return fmt.Errorf("clear layer rules: %w", err)
	}

	scanner := bufio.NewScanner(file)
	inLayerDeps := false
	// Regular expression to match: - `src` cannot/can import `tgt`
	ruleRe := regexp.MustCompile(`^\s*-\s*` + "`" + `([A-Za-z0-9_-]+)` + "`" + `\s+(cannot|can)\s+import\s+` + "`" + `([A-Za-z0-9_-]+)` + "`" + ``)

	for scanner.Scan() {
		line := scanner.Text()
		trimmed := strings.TrimSpace(line)

		if strings.HasPrefix(trimmed, "## ") {
			if strings.Contains(strings.ToLower(trimmed), "layer dependencies") {
				inLayerDeps = true
			} else {
				inLayerDeps = false
			}
			continue
		}

		if inLayerDeps && strings.HasPrefix(trimmed, "-") {
			m := ruleRe.FindStringSubmatch(line)
			if len(m) > 3 {
				src := m[1]
				action := m[2]
				tgt := m[3]
				allowed := 1
				if action == "cannot" {
					allowed = 0
				}
				severity := "error"
				if allowed == 1 {
					severity = "info"
				}

				_, err = s.db.ExecContext(ctx,
					"INSERT INTO layer_rules (src_layer, tgt_layer, allowed, severity) VALUES (?, ?, ?, ?)",
					src, tgt, allowed, severity)
				if err != nil {
					return fmt.Errorf("insert layer rule: %w", err)
				}
			}
		}
	}

	return scanner.Err()
}

// GenerateMermaidGraph consulta la base de datos de dependencias y devuelve un diagrama de arquitectura en formato Mermaid.
func (s *Store) GenerateMermaidGraph(ctx context.Context, projectID int64) (string, error) {
	// 1. Obtener todos los archivos del proyecto y su capa
	type fileNode struct {
		id      int64
		relPath string
		layer   string
		lang    string
		nodeID  string // ID sanitizado para Mermaid (ej: internal_store_sqlite_go)
	}

	rowsFiles, err := s.db.QueryContext(ctx, "SELECT id, rel_path, layer FROM source_files WHERE project_id = ?", projectID)
	if err != nil {
		return "", fmt.Errorf("list source files for graph: %w", err)
	}
	defer rowsFiles.Close()

	var files []fileNode
	for rowsFiles.Next() {
		var f fileNode
		if err := rowsFiles.Scan(&f.id, &f.relPath, &f.layer); err != nil {
			return "", err
		}

		// Sanitizar relPath para que sea un identificador seguro en Mermaid
		f.nodeID = strings.ReplaceAll(f.relPath, "/", "_")
		f.nodeID = strings.ReplaceAll(f.nodeID, ".", "_")
		f.nodeID = strings.ReplaceAll(f.nodeID, "-", "_")

		// Inferir lenguaje
		ext := filepath.Ext(f.relPath)
		if ext == ".go" {
			f.lang = "go"
		} else if ext == ".java" {
			f.lang = "java"
		}

		files = append(files, f)
	}

	// 2. Agrupar los archivos por capas para armar los subgrafos
	layersMap := make(map[string][]fileNode)
	var noLayerFiles []fileNode

	for _, f := range files {
		if f.layer != "" {
			layersMap[f.layer] = append(layersMap[f.layer], f)
		} else {
			noLayerFiles = append(noLayerFiles, f)
		}
	}

	var sb strings.Builder
	sb.WriteString("graph TD\n")

	// 3. Escribir subgrafos para cada capa
	for layerName, layerFiles := range layersMap {
		sb.WriteString(fmt.Sprintf("    subgraph %s [%s]\n", layerName, strings.Title(layerName)))
		for _, lf := range layerFiles {
			sb.WriteString(fmt.Sprintf("        %s[\"%s\"]\n", lf.nodeID, filepath.Base(lf.relPath)))
		}
		sb.WriteString("    end\n")
	}

	// Escribir los archivos sin capa en un subgrafo general o sueltos
	if len(noLayerFiles) > 0 {
		sb.WriteString("    subgraph sin_capa [Otros Archivos]\n")
		for _, nlf := range noLayerFiles {
			sb.WriteString(fmt.Sprintf("        %s[\"%s\"]\n", nlf.nodeID, filepath.Base(nlf.relPath)))
		}
		sb.WriteString("    end\n")
	}

	// 4. Mapear las relaciones de importación
	type importNode struct {
		name string
	}
	for _, f := range files {
		rowsImports, err := s.db.QueryContext(ctx, "SELECT name FROM ast_nodes WHERE file_id = ? AND node_type = 'import'", f.id)
		if err != nil {
			continue
		}

		var imports []importNode
		for rowsImports.Next() {
			var imp importNode
			if err := rowsImports.Scan(&imp.name); err == nil {
				imports = append(imports, imp)
			}
		}
		rowsImports.Close()

		// Cruzar los imports del archivo actual con los demás archivos del proyecto
		for _, imp := range imports {
			for _, otherF := range files {
				if otherF.id == f.id {
					continue
				}

				matched := false

				if f.lang == "go" && otherF.lang == "go" {
					dir := filepath.Dir(otherF.relPath)
					if dir != "." && dir != "/" && strings.HasSuffix(imp.name, dir) {
						matched = true
					}
				} else if f.lang == "java" && otherF.lang == "java" {
					javaIdx := strings.Index(otherF.relPath, "/java/")
					if javaIdx != -1 {
						classPath := otherF.relPath[javaIdx+6:]
						classPath = strings.TrimSuffix(classPath, ".java")
						classPath = strings.ReplaceAll(classPath, "/", ".")
						pkgPath := classPath
						lastDot := strings.LastIndex(classPath, ".")
						if lastDot != -1 {
							pkgPath = classPath[:lastDot]
						}

						cleanImp := strings.TrimPrefix(imp.name, "import ")
						cleanImp = strings.TrimSuffix(cleanImp, ";")
						cleanImp = strings.TrimSpace(cleanImp)

						if cleanImp == classPath || cleanImp == pkgPath+".*" {
							matched = true
						}
					}
				}

				if matched {
					sb.WriteString(fmt.Sprintf("    %s --> %s\n", f.nodeID, otherF.nodeID))
				}
			}
		}
	}

	return sb.String(), nil
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// floatsToBytes serialises a float32 slice to a little-endian byte blob for
// storage as a SQLite BLOB. Returns nil for a nil/empty slice.
func floatsToBytes(f []float32) []byte {
	if len(f) == 0 {
		return nil
	}
	b := make([]byte, len(f)*4)
	for i, v := range f {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
	}
	return b
}

// bytesToFloats deserialises a little-endian byte blob back to a float32 slice.
func bytesToFloats(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	f := make([]float32, len(b)/4)
	for i := range f {
		f[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return f
}

// GetCallers returns a list of symbols (and their file paths) that call or use the specified symbol.
func (s *Store) GetCallers(ctx context.Context, symbol string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.name, sf.rel_path 
		FROM dependencies d 
		JOIN ast_nodes s ON d.src_node_id = s.id 
		JOIN source_files sf ON s.file_id = sf.id
		WHERE d.tgt_node_id IN (
			SELECT id FROM ast_nodes WHERE name = ? OR name = 'Method:' || ? OR name = 'Constructor:' || ?
		)`, symbol, symbol, symbol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var callers []string
	for rows.Next() {
		var name, path string
		if err := rows.Scan(&name, &path); err == nil {
			callers = append(callers, fmt.Sprintf("%s (%s)", name, path))
		}
	}
	return callers, rows.Err()
}

// GetCallersCompact returns structured edges for callers/consumers of a symbol,
// including dep_type and Level (always 0 for direct edges).
func (s *Store) GetCallersCompact(ctx context.Context, symbol string) ([]dna.GraphCompactEdge, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT s.name, sf.rel_path, d.dep_type
		FROM dependencies d
		JOIN ast_nodes s ON d.src_node_id = s.id
		JOIN source_files sf ON s.file_id = sf.id
		WHERE d.tgt_node_id IN (
			SELECT id FROM ast_nodes WHERE name = ? OR name = 'Method:' || ? OR name = 'Constructor:' || ?
		)`, symbol, symbol, symbol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var edges []dna.GraphCompactEdge
	for rows.Next() {
		var name, path, depType string
		if err := rows.Scan(&name, &path, &depType); err == nil {
			edges = append(edges, dna.GraphCompactEdge{
				Symbol:   name,
				FilePath: path,
				DepType:  depType,
				Level:    0,
			})
		}
	}
	return edges, rows.Err()
}

// GetCallees returns a list of symbols that are called or used by the specified symbol.
func (s *Store) GetCallees(ctx context.Context, symbol string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.name, sf.rel_path 
		FROM dependencies d 
		JOIN ast_nodes t ON d.tgt_node_id = t.id 
		JOIN source_files sf ON t.file_id = sf.id
		WHERE d.src_node_id IN (
			SELECT id FROM ast_nodes WHERE name = ? OR name = 'Method:' || ? OR name = 'Constructor:' || ?
		)`, symbol, symbol, symbol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var callees []string
	for rows.Next() {
		var name, path string
		if err := rows.Scan(&name, &path); err == nil {
			callees = append(callees, fmt.Sprintf("%s (%s)", name, path))
		}
	}
	return callees, rows.Err()
}

// GetCalleesCompact returns structured edges for symbols called/used by the
// given symbol, including dep_type and Level.
func (s *Store) GetCalleesCompact(ctx context.Context, symbol string) ([]dna.GraphCompactEdge, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT t.name, sf.rel_path, d.dep_type
		FROM dependencies d
		JOIN ast_nodes t ON d.tgt_node_id = t.id
		JOIN source_files sf ON t.file_id = sf.id
		WHERE d.src_node_id IN (
			SELECT id FROM ast_nodes WHERE name = ? OR name = 'Method:' || ? OR name = 'Constructor:' || ?
		)`, symbol, symbol, symbol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var edges []dna.GraphCompactEdge
	for rows.Next() {
		var name, path, depType string
		if err := rows.Scan(&name, &path, &depType); err == nil {
			edges = append(edges, dna.GraphCompactEdge{
				Symbol:   name,
				FilePath: path,
				DepType:  depType,
				Level:    0,
			})
		}
	}
	return edges, rows.Err()
}

// GetImpactRadiusCompact returns structured edges for transitive callers,
// tracking Level per edge in BFS traversal and including dep_type.
func (s *Store) GetImpactRadiusCompact(ctx context.Context, symbol string, levels int) ([]dna.GraphCompactEdge, error) {
	if levels <= 0 {
		levels = 3
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name FROM ast_nodes WHERE name = ? OR name = 'Method:' || ? OR name = 'Constructor:' || ?`,
		symbol, symbol, symbol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var seedIDs []int64
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err == nil {
			seedIDs = append(seedIDs, id)
		}
	}
	rows.Close()

	if len(seedIDs) == 0 {
		return nil, nil
	}

	type levelItem struct {
		id    int64
		depth int
	}
	visited := make(map[int64]bool)
	var bfq []levelItem
	var edges []dna.GraphCompactEdge

	for _, id := range seedIDs {
		visited[id] = true
		bfq = append(bfq, levelItem{id: id, depth: 0})
	}

	for len(bfq) > 0 {
		curr := bfq[0]
		bfq = bfq[1:]

		if curr.depth >= levels {
			continue
		}

		nextLevel := curr.depth + 1

		rowsC, err := s.db.QueryContext(ctx, `
			SELECT s.id, s.name, sf.rel_path, d.dep_type
			FROM dependencies d
			JOIN ast_nodes s ON d.src_node_id = s.id
			JOIN source_files sf ON s.file_id = sf.id
			WHERE d.tgt_node_id = ?`, curr.id)
		if err != nil {
			return nil, err
		}

		for rowsC.Next() {
			var id int64
			var name, path, depType string
			if err := rowsC.Scan(&id, &name, &path, &depType); err == nil {
				if !visited[id] {
					visited[id] = true
					edges = append(edges, dna.GraphCompactEdge{
						Symbol:   name,
						FilePath: path,
						DepType:  depType,
						Level:    nextLevel,
					})
					bfq = append(bfq, levelItem{id: id, depth: nextLevel})
				}
			}
		}
		rowsC.Close()
	}

	return edges, nil
}

// GetImpactRadius transitively traces caller dependencies up to N levels.
func (s *Store) GetImpactRadius(ctx context.Context, symbol string, levels int) ([]string, error) {
	if levels <= 0 {
		levels = 3
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name FROM ast_nodes WHERE name = ? OR name = 'Method:' || ? OR name = 'Constructor:' || ?`,
		symbol, symbol, symbol)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var queue []int64
	visited := make(map[int64]bool)
	nodeNames := make(map[int64]string)

	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err == nil {
			queue = append(queue, id)
			visited[id] = true
			nodeNames[id] = name
		}
	}
	rows.Close()

	if len(queue) == 0 {
		return nil, nil
	}

	type levelItem struct {
		id    int64
		depth int
	}
	var bfq []levelItem
	for _, id := range queue {
		bfq = append(bfq, levelItem{id: id, depth: 0})
	}

	var results []string

	for len(bfq) > 0 {
		curr := bfq[0]
		bfq = bfq[1:]

		if curr.depth >= levels {
			continue
		}

		rowsC, err := s.db.QueryContext(ctx, `
			SELECT s.id, s.name, sf.rel_path 
			FROM dependencies d
			JOIN ast_nodes s ON d.src_node_id = s.id
			JOIN source_files sf ON s.file_id = sf.id
			WHERE d.tgt_node_id = ?`, curr.id)
		if err != nil {
			return nil, err
		}

		for rowsC.Next() {
			var id int64
			var name, path string
			if err := rowsC.Scan(&id, &name, &path); err == nil {
				if !visited[id] {
					visited[id] = true
					results = append(results, fmt.Sprintf("Level %d: %s (%s) -> calls/uses -> %s", curr.depth+1, name, path, nodeNames[curr.id]))
					nodeNames[id] = name
					bfq = append(bfq, levelItem{id: id, depth: curr.depth + 1})
				}
			}
		}
		rowsC.Close()
	}

	return results, nil
}

// SearchText performs a simple word-matching text search over chunks and returns matching records.
func (s *Store) SearchText(ctx context.Context, query string, topK int) ([]*dna.Chunk, error) {
	words := strings.Fields(query)
	if len(words) == 0 {
		return nil, nil
	}

	var clauses []string
	var args []any
	for _, w := range words {
		clauses = append(clauses, "c.content LIKE ?")
		args = append(args, "%"+w+"%")
	}
	sqlQuery := `
		SELECT c.chunk_idx, c.content, sf.rel_path 
		FROM chunks c
		JOIN source_files sf ON c.file_id = sf.id
		WHERE ` + strings.Join(clauses, " AND ") + ` 
		LIMIT ?`
	args = append(args, topK)

	rows, err := s.db.QueryContext(ctx, sqlQuery, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var chunks []*dna.Chunk
	for rows.Next() {
		var c dna.Chunk
		if err := rows.Scan(&c.StartLine, &c.Content, &c.FilePath); err == nil {
			chunks = append(chunks, &c)
		}
	}
	return chunks, rows.Err()
}

// SaveConversationContext saves active file and state metadata for a specific conversation ID.
func (s *Store) SaveConversationContext(ctx context.Context, conversationID string, lastActiveFile string, stateJSON string) error {
	_, _ = s.db.ExecContext(ctx, `DELETE FROM conversation_contexts WHERE conversation_id = ?`, conversationID)
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO conversation_contexts (conversation_id, last_active_file, state_json, updated_at) VALUES (?, ?, ?, ?)`,
		conversationID, lastActiveFile, stateJSON, time.Now().UTC().Format(time.RFC3339))
	return err
}

// GetConversationContext retrieves conversation metadata.
func (s *Store) GetConversationContext(ctx context.Context, conversationID string) (string, string, error) {
	row := s.db.QueryRowContext(ctx,
		`SELECT last_active_file, state_json FROM conversation_contexts WHERE conversation_id = ?`, conversationID)
	var activeFile, stateJSON string
	err := row.Scan(&activeFile, &stateJSON)
	return activeFile, stateJSON, err
}

// RecordArchitecturalDecision logs a key architectural decision for a project.
func (s *Store) RecordArchitecturalDecision(ctx context.Context, projectID int64, conversationID string, decisionText string, tags string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO architectural_decisions (project_id, conversation_id, decision_text, tags, created_at) VALUES (?, ?, ?, ?, ?)`,
		projectID, conversationID, decisionText, tags, time.Now().UTC().Format(time.RFC3339))
	return err
}

// GetArchitecturalDecisions searches for relevant past architectural decisions.
func (s *Store) GetArchitecturalDecisions(ctx context.Context, projectID int64, query string) ([]string, error) {
	words := strings.Fields(query)
	var clauses []string
	var args []any
	args = append(args, projectID)

	for _, w := range words {
		clauses = append(clauses, "decision_text LIKE ?")
		args = append(args, "%"+w+"%")
	}

	whereClause := ""
	if len(clauses) > 0 {
		whereClause = " AND (" + strings.Join(clauses, " OR ") + ")"
	}

	rows, err := s.db.QueryContext(ctx,
		`SELECT decision_text, conversation_id, created_at FROM architectural_decisions WHERE project_id = ?`+whereClause+` ORDER BY created_at DESC LIMIT 10`,
		args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var decisions []string
	for rows.Next() {
		var text, conv, created string
		if err := rows.Scan(&text, &conv, &created); err == nil {
			decisions = append(decisions, fmt.Sprintf("[%s] %s (Conversation: %s)", created[:10], text, conv))
		}
	}
	return decisions, rows.Err()
}

// SourceFileRow maps a subset of the source_files table for checkpoint snapshots.
type SourceFileRow struct {
	ID          int64  `json:"id"`
	RelPath     string `json:"rel_path"`
	ContentHash string `json:"content_hash"`
	PackagePath string `json:"package_path"`
	Layer       string `json:"layer"`
}

// ASTNodeRow maps a subset of the ast_nodes table for checkpoint snapshots.
type ASTNodeRow struct {
	ID              int64  `json:"id"`
	FileID          int64  `json:"file_id"`
	ParentID        *int64 `json:"parent_id,omitempty"`
	NodeType        string `json:"node_type"`
	Name            string `json:"name"`
	AnnotationsJSON string `json:"annotations_json"`
	StartLine       int    `json:"start_line"`
}

// DependencyRow maps a subset of the dependencies table for checkpoint snapshots.
type DependencyRow struct {
	ID         int64   `json:"id"`
	SrcNodeID  int64   `json:"src_node_id"`
	TgtNodeID  int64   `json:"tgt_node_id"`
	DepType    string  `json:"dep_type"`
	Confidence float64 `json:"confidence"`
}

// ProjectSnapshot structures the serialization of the graph checkpoint.
type ProjectSnapshot struct {
	Files        []SourceFileRow `json:"files"`
	ASTNodes     []ASTNodeRow    `json:"ast_nodes"`
	Dependencies []DependencyRow `json:"dependencies"`
}

// CreateCheckpoint serializes files, ast_nodes, and dependencies to a checkpoint.
func (s *Store) CreateCheckpoint(ctx context.Context, projectID int64, checkpointName string) error {
	rowsFiles, err := s.db.QueryContext(ctx, `SELECT id, rel_path, content_hash, package_path, layer FROM source_files WHERE project_id = ?`, projectID)
	if err != nil {
		return err
	}
	defer rowsFiles.Close()

	var files []SourceFileRow
	var fileIDs []any
	for rowsFiles.Next() {
		var f SourceFileRow
		if err := rowsFiles.Scan(&f.ID, &f.RelPath, &f.ContentHash, &f.PackagePath, &f.Layer); err == nil {
			files = append(files, f)
			fileIDs = append(fileIDs, f.ID)
		}
	}
	rowsFiles.Close()

	var astNodes []ASTNodeRow
	var dependencies []DependencyRow

	if len(files) > 0 {
		placeholders := make([]string, len(fileIDs))
		for i := range fileIDs {
			placeholders[i] = "?"
		}
		inClause := strings.Join(placeholders, ",")

		rowsAST, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT id, file_id, parent_id, node_type, name, annotations_json, start_line FROM ast_nodes WHERE file_id IN (%s)`, inClause), fileIDs...)
		if err != nil {
			return err
		}
		defer rowsAST.Close()

		var astNodeIDs []any
		for rowsAST.Next() {
			var n ASTNodeRow
			var parentVal sql.NullInt64
			if err := rowsAST.Scan(&n.ID, &n.FileID, &parentVal, &n.NodeType, &n.Name, &n.AnnotationsJSON, &n.StartLine); err == nil {
				if parentVal.Valid {
					pid := parentVal.Int64
					n.ParentID = &pid
				}
				astNodes = append(astNodes, n)
				astNodeIDs = append(astNodeIDs, n.ID)
			}
		}
		rowsAST.Close()

		if len(astNodes) > 0 {
			astPlaceholders := make([]string, len(astNodeIDs))
			for i := range astNodeIDs {
				astPlaceholders[i] = "?"
			}
			astInClause := strings.Join(astPlaceholders, ",")

			rowsDeps, err := s.db.QueryContext(ctx, fmt.Sprintf(`SELECT id, src_node_id, tgt_node_id, dep_type, confidence FROM dependencies WHERE src_node_id IN (%s)`, astInClause), astNodeIDs...)
			if err != nil {
				return err
			}
			defer rowsDeps.Close()

			for rowsDeps.Next() {
				var d DependencyRow
				if err := rowsDeps.Scan(&d.ID, &d.SrcNodeID, &d.TgtNodeID, &d.DepType, &d.Confidence); err == nil {
					dependencies = append(dependencies, d)
				}
			}
			rowsDeps.Close()
		}
	}

	snapshot := ProjectSnapshot{
		Files:        files,
		ASTNodes:     astNodes,
		Dependencies: dependencies,
	}

	snapshotBytes, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}

	_, _ = s.db.ExecContext(ctx, `DELETE FROM project_checkpoints WHERE project_id = ? AND checkpoint_name = ?`, projectID, checkpointName)

	_, err = s.db.ExecContext(ctx,
		`INSERT INTO project_checkpoints (project_id, checkpoint_name, snapshot_data, created_at) VALUES (?, ?, ?, ?)`,
		projectID, checkpointName, string(snapshotBytes), time.Now().UTC().Format(time.RFC3339))
	return err
}

// ListCheckpoints lists saved checkpoints.
func (s *Store) ListCheckpoints(ctx context.Context, projectID int64) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT checkpoint_name FROM project_checkpoints WHERE project_id = ? ORDER BY created_at DESC`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var checkpoints []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil {
			checkpoints = append(checkpoints, name)
		}
	}
	return checkpoints, rows.Err()
}

// RestoreCheckpoint deserializes and replaces the project state from a checkpoint.
func (s *Store) RestoreCheckpoint(ctx context.Context, projectID int64, checkpointName string) error {
	var snapshotJSON string
	err := s.db.QueryRowContext(ctx, `SELECT snapshot_data FROM project_checkpoints WHERE project_id = ? AND checkpoint_name = ?`, projectID, checkpointName).Scan(&snapshotJSON)
	if err != nil {
		return fmt.Errorf("checkpoint not found: %w", err)
	}

	var snapshot ProjectSnapshot
	if err := json.Unmarshal([]byte(snapshotJSON), &snapshot); err != nil {
		return fmt.Errorf("failed to unmarshal snapshot: %w", err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `DELETE FROM source_files WHERE project_id = ?`, projectID)
	if err != nil {
		return fmt.Errorf("failed to clean existing source files: %w", err)
	}

	fileIDMap := make(map[int64]int64)
	for _, f := range snapshot.Files {
		newID, err := insertAndGetIDTx(ctx, tx,
			`INSERT INTO source_files (project_id, rel_path, content_hash, package_path, layer) VALUES (?, ?, ?, ?, ?)`,
			projectID, f.RelPath, f.ContentHash, f.PackagePath, f.Layer)
		if err != nil {
			return fmt.Errorf("failed to restore file %s: %w", f.RelPath, err)
		}
		fileIDMap[f.ID] = newID
	}

	astNodeIDMap := make(map[int64]int64)
	// AST node insertion pass. We sort by ID to ensure parent nodes are inserted first.
	sort.Slice(snapshot.ASTNodes, func(i, j int) bool {
		return snapshot.ASTNodes[i].ID < snapshot.ASTNodes[j].ID
	})

	for _, n := range snapshot.ASTNodes {
		newFileID, ok := fileIDMap[n.FileID]
		if !ok {
			continue // referenced file was not restored
		}

		var newParentID *int64
		if n.ParentID != nil {
			if npid, ok := astNodeIDMap[*n.ParentID]; ok {
				newParentID = &npid
			}
		}

		newID, err := insertAndGetIDTx(ctx, tx,
			`INSERT INTO ast_nodes (file_id, parent_id, node_type, name, annotations_json, start_line) VALUES (?, ?, ?, ?, ?, ?)`,
			newFileID, newParentID, n.NodeType, n.Name, n.AnnotationsJSON, n.StartLine)
		if err != nil {
			return fmt.Errorf("failed to restore AST node %s: %w", n.Name, err)
		}
		astNodeIDMap[n.ID] = newID
	}

	for _, d := range snapshot.Dependencies {
		newSrc, okSrc := astNodeIDMap[d.SrcNodeID]
		newTgt, okTgt := astNodeIDMap[d.TgtNodeID]
		if !okSrc || !okTgt {
			continue // missing referenced node
		}

		_, err := insertAndGetIDTx(ctx, tx,
			`INSERT INTO dependencies (src_node_id, tgt_node_id, dep_type, confidence) VALUES (?, ?, ?, ?)`,
			newSrc, newTgt, d.DepType, d.Confidence)
		if err != nil {
			return fmt.Errorf("failed to restore dependency: %w", err)
		}
	}

	return tx.Commit()
}

// insertAndGetIDTx helper for insert operations inside queryLoggerTx transactions
func insertAndGetIDTx(ctx context.Context, tx queryLoggerTx, query string, args ...any) (int64, error) {
	if tx.isPostgres {
		pqQuery := translatePlaceholders(query) + " RETURNING id"
		var id int64
		err := tx.QueryRowContext(ctx, pqQuery, args...).Scan(&id)
		return id, err
	}
	res, err := tx.ExecContext(ctx, query, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}
