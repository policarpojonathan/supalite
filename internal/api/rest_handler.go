package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"supalite/internal/db"
	"supalite/internal/realtime"
	"supalite/internal/schema"
)

type Handler struct {
	mu      sync.RWMutex
	db      *sql.DB
	schema  *schema.Service
	hub     *realtime.Hub
	dbPath  string
	dataDir string
}

func NewHandler(db *sql.DB, schemaSvc *schema.Service, hub *realtime.Hub, dbPath string) *Handler {
	return &Handler{
		db:      db,
		schema:  schemaSvc,
		hub:     hub,
		dbPath:  dbPath,
		dataDir: filepath.Dir(dbPath),
	}
}

func (h *Handler) Routes() http.Handler {
	r := chi.NewRouter()
	r.Get("/health", h.health)
	r.Get("/projects", h.listProjects)
	r.Post("/projects", h.createProject)
	r.Post("/projects/switch", h.switchProject)
	r.Post("/projects/rename", h.renameProject)
	r.Delete("/projects/{name}", h.deleteProject)
	r.Get("/backup/download", h.downloadBackup)
	r.Post("/backup/restore", h.restoreBackup)
	r.Get("/meta/schema", h.schemaSnapshot)
	r.Post("/meta/schema/refresh", h.refreshSchema)
	r.Post("/sql", h.executeSQL)
	r.Get("/rest/v1/{table}", h.getRows)
	r.Post("/rest/v1/{table}", h.insertRows)
	r.Patch("/rest/v1/{table}", h.updateRows)
	r.Delete("/rest/v1/{table}", h.deleteRows)
	r.Get("/ws", h.hub.HandleWS)
	return r
}

func (h *Handler) services() (*sql.DB, *schema.Service) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.db, h.schema
}

func (h *Handler) currentDBPath() string {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.dbPath
}

func (h *Handler) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

type projectInfo struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Active bool   `json:"active"`
	Size   int64  `json:"size"`
}

var projectNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,62}$`)

func (h *Handler) listProjects(w http.ResponseWriter, r *http.Request) {
	if err := os.MkdirAll(h.dataDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	entries, err := os.ReadDir(h.dataDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	activePath, _ := filepath.Abs(h.currentDBPath())
	projects := make([]projectInfo, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".db" {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(h.dataDir, entry.Name())
		absPath, _ := filepath.Abs(path)
		projects = append(projects, projectInfo{
			Name:   strings.TrimSuffix(entry.Name(), ".db"),
			Path:   path,
			Active: absPath == activePath,
			Size:   info.Size(),
		})
	}

	if len(projects) == 0 {
		info, err := os.Stat(h.currentDBPath())
		size := int64(0)
		if err == nil {
			size = info.Size()
		}
		projects = append(projects, projectInfo{
			Name:   strings.TrimSuffix(filepath.Base(h.currentDBPath()), ".db"),
			Path:   h.currentDBPath(),
			Active: true,
			Size:   size,
		})
	}

	writeJSON(w, http.StatusOK, projects)
}

func (h *Handler) createProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	if !projectNamePattern.MatchString(name) {
		writeError(w, http.StatusBadRequest, errors.New("name must start with a letter or number and contain only letters, numbers, _ or -"))
		return
	}
	if err := os.MkdirAll(h.dataDir, 0o755); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	path := filepath.Join(h.dataDir, name+".db")
	if _, err := os.Stat(path); err == nil {
		writeError(w, http.StatusConflict, errors.New("database already exists"))
		return
	}
	conn, err := db.Open(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ctx, cancel := timeoutContext(r.Context())
	defer cancel()
	if err := db.BootstrapMetadata(ctx, conn); err != nil {
		_ = conn.Close()
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	_ = conn.Close()

	if err := h.activateProject(r.Context(), path); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"name": name, "path": path})
}

func (h *Handler) renameProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name    string `json:"name"`
		NewName string `json:"newName"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	newName := strings.TrimSpace(body.NewName)
	if !projectNamePattern.MatchString(name) || !projectNamePattern.MatchString(newName) {
		writeError(w, http.StatusBadRequest, errors.New("invalid database name"))
		return
	}
	oldPath := filepath.Join(h.dataDir, name+".db")
	newPath := filepath.Join(h.dataDir, newName+".db")
	if _, err := os.Stat(oldPath); err != nil {
		writeError(w, http.StatusNotFound, errors.New("database not found"))
		return
	}
	if _, err := os.Stat(newPath); err == nil {
		writeError(w, http.StatusConflict, errors.New("target database already exists"))
		return
	}

	active := samePath(h.currentDBPath(), oldPath)
	if active {
		h.closeActiveDB()
	}
	if err := renameSQLiteFiles(oldPath, newPath); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if active {
		if err := h.activateProject(r.Context(), newPath); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": newName, "path": newPath})
}

func (h *Handler) deleteProject(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(chi.URLParam(r, "name"))
	if !projectNamePattern.MatchString(name) {
		writeError(w, http.StatusBadRequest, errors.New("invalid database name"))
		return
	}
	path := filepath.Join(h.dataDir, name+".db")
	if _, err := os.Stat(path); err != nil {
		writeError(w, http.StatusNotFound, errors.New("database not found"))
		return
	}

	active := samePath(h.currentDBPath(), path)
	if active {
		replacement, err := h.firstOtherProject(name)
		if err != nil {
			writeError(w, http.StatusBadRequest, errors.New("create or switch to another database before deleting the last active database"))
			return
		}
		if err := h.activateProject(r.Context(), replacement); err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
	}
	if err := removeSQLiteFiles(path); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (h *Handler) switchProject(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	if !projectNamePattern.MatchString(name) {
		writeError(w, http.StatusBadRequest, errors.New("invalid database name"))
		return
	}
	path := filepath.Join(h.dataDir, name+".db")
	if _, err := os.Stat(path); err != nil {
		writeError(w, http.StatusNotFound, errors.New("database not found"))
		return
	}
	if err := h.activateProject(r.Context(), path); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "path": path})
}

func (h *Handler) activateProject(ctx context.Context, path string) error {
	conn, err := db.Open(path)
	if err != nil {
		return err
	}
	ctx, cancel := timeoutContext(ctx)
	defer cancel()
	if err := db.BootstrapMetadata(ctx, conn); err != nil {
		_ = conn.Close()
		return err
	}
	schemaSvc := schema.NewService(conn)
	if _, err := schemaSvc.Refresh(ctx); err != nil {
		_ = conn.Close()
		return err
	}

	h.mu.Lock()
	oldConn := h.db
	h.db = conn
	h.schema = schemaSvc
	h.dbPath = path
	h.mu.Unlock()
	if oldConn != nil && oldConn != conn {
		_ = oldConn.Close()
	}
	return nil
}

func (h *Handler) closeActiveDB() {
	h.mu.Lock()
	conn := h.db
	h.db = nil
	h.mu.Unlock()
	if conn != nil {
		_ = conn.Close()
	}
}

func (h *Handler) firstOtherProject(current string) (string, error) {
	entries, err := os.ReadDir(h.dataDir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".db" {
			continue
		}
		name := strings.TrimSuffix(entry.Name(), ".db")
		if name != current {
			return filepath.Join(h.dataDir, entry.Name()), nil
		}
	}
	return "", os.ErrNotExist
}

func renameSQLiteFiles(oldPath, newPath string) error {
	if err := os.Rename(oldPath, newPath); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		oldSidecar := oldPath + suffix
		if _, err := os.Stat(oldSidecar); err == nil {
			if err := os.Rename(oldSidecar, newPath+suffix); err != nil {
				return err
			}
		}
	}
	return nil
}

func removeSQLiteFiles(path string) error {
	for _, item := range []string{path, path + "-wal", path + "-shm"} {
		if err := os.Remove(item); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

func samePath(a, b string) bool {
	absA, errA := filepath.Abs(a)
	absB, errB := filepath.Abs(b)
	if errA != nil || errB != nil {
		return a == b
	}
	return absA == absB
}

func (h *Handler) downloadBackup(w http.ResponseWriter, r *http.Request) {
	path := h.currentDBPath()
	file, err := os.Open(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	defer file.Close()

	base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	filename := fmt.Sprintf("%s-backup-%s.db", base, time.Now().UTC().Format("20060102-150405"))
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	if _, err := io.Copy(w, file); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
}

func (h *Handler) restoreBackup(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(256 << 20); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	uploaded, _, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, errors.New("backup file is required"))
		return
	}
	defer uploaded.Close()

	target := h.currentDBPath()
	tmpPath := target + ".restore.tmp"
	tmpFile, err := os.Create(tmpPath)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if _, err := io.Copy(tmpFile, uploaded); err != nil {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := tmpFile.Close(); err != nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err)
		return
	}

	h.closeActiveDB()
	_ = os.Remove(target + "-wal")
	_ = os.Remove(target + "-shm")
	if err := os.Rename(tmpPath, target); err != nil {
		_ = os.Remove(tmpPath)
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := h.activateProject(r.Context(), target); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "restored"})
}

func (h *Handler) schemaSnapshot(w http.ResponseWriter, r *http.Request) {
	snap, err := h.schema.Get(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (h *Handler) refreshSchema(w http.ResponseWriter, r *http.Request) {
	snap, err := h.schema.Refresh(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, snap)
}

func (h *Handler) executeSQL(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SQL string `json:"sql"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	query := strings.TrimSpace(body.SQL)
	if query == "" {
		writeError(w, http.StatusBadRequest, errors.New("sql is required"))
		return
	}

	dbConn, schemaSvc := h.services()
	first := strings.ToUpper(strings.Fields(query)[0])
	if first == "SELECT" || first == "PRAGMA" || first == "EXPLAIN" || first == "WITH" {
		rows, err := dbConn.QueryContext(r.Context(), query)
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		defer rows.Close()
		items, err := rowsToMaps(rows)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"rows": items})
		return
	}

	res, err := dbConn.ExecContext(r.Context(), query)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	affected, _ := res.RowsAffected()
	_, _ = schemaSvc.Refresh(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"rowsAffected": affected})
}

func (h *Handler) getRows(w http.ResponseWriter, r *http.Request) {
	table, ok := h.validateTable(w, r)
	if !ok {
		return
	}

	selectCols, err := h.parseSelect(r.Context(), table, r.URL.Query().Get("select"))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	whereSQL, whereArgs, err := h.parseFilters(r.Context(), table, r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	var clauses []string
	var args []any
	if whereSQL != "" {
		clauses = append(clauses, whereSQL)
		args = append(args, whereArgs...)
	}

	query := fmt.Sprintf(`SELECT %s FROM "%s"`, selectCols, escapeIdent(table))
	if len(clauses) > 0 {
		query += " WHERE " + strings.Join(clauses, " AND ")
	}
	query += h.parseOrder(r.Context(), table, r.URL.Query().Get("order"))
	query += h.parseLimitOffset(r.URL.Query().Get("limit"), r.URL.Query().Get("offset"))

	rows, err := h.db.QueryContext(r.Context(), query, args...)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	defer rows.Close()

	items, err := rowsToMaps(rows)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (h *Handler) insertRows(w http.ResponseWriter, r *http.Request) {
	table, ok := h.validateTable(w, r)
	if !ok {
		return
	}

	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if len(body) == 0 {
		writeError(w, http.StatusBadRequest, errors.New("empty body"))
		return
	}

	cols := make([]string, 0, len(body))
	args := make([]any, 0, len(body))
	holders := make([]string, 0, len(body))
	for k, v := range body {
		okCol, err := h.schema.HasColumn(r.Context(), table, k)
		if err != nil || !okCol {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid column: %s", k))
			return
		}
		cols = append(cols, `"`+escapeIdent(k)+`"`)
		holders = append(holders, "?")
		args = append(args, v)
	}

	query := fmt.Sprintf(`INSERT INTO "%s" (%s) VALUES (%s)`, escapeIdent(table), strings.Join(cols, ","), strings.Join(holders, ","))
	res, err := h.db.ExecContext(r.Context(), query, args...)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	id, _ := res.LastInsertId()
	h.hub.Broadcast(realtime.Event{Table: table, Operation: "insert", Timestamp: time.Now().UTC()})
	writeJSON(w, http.StatusCreated, map[string]any{"insertedId": id})
}

func (h *Handler) updateRows(w http.ResponseWriter, r *http.Request) {
	table, ok := h.validateTable(w, r)
	if !ok {
		return
	}

	var body map[string]any
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	setData, ok := body["set"].(map[string]any)
	if !ok || len(setData) == 0 {
		writeError(w, http.StatusBadRequest, errors.New(`body must include "set"`))
		return
	}

	setClauses := make([]string, 0, len(setData))
	args := make([]any, 0, len(setData))
	for col, val := range setData {
		okCol, err := h.schema.HasColumn(r.Context(), table, col)
		if err != nil || !okCol {
			writeError(w, http.StatusBadRequest, fmt.Errorf("invalid column: %s", col))
			return
		}
		setClauses = append(setClauses, fmt.Sprintf(`"%s" = ?`, escapeIdent(col)))
		args = append(args, val)
	}

	whereSQL, whereArgs, err := h.parseFilters(r.Context(), table, r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if whereSQL == "" {
		writeError(w, http.StatusBadRequest, errors.New("missing filters"))
		return
	}

	var clauses []string
	if whereSQL != "" {
		clauses = append(clauses, whereSQL)
		args = append(args, whereArgs...)
	}
	query := fmt.Sprintf(`UPDATE "%s" SET %s WHERE %s`, escapeIdent(table), strings.Join(setClauses, ","), strings.Join(clauses, " AND "))
	res, err := h.db.ExecContext(r.Context(), query, args...)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	affected, _ := res.RowsAffected()

	h.hub.Broadcast(realtime.Event{Table: table, Operation: "update", Timestamp: time.Now().UTC()})
	writeJSON(w, http.StatusOK, map[string]any{"rowsAffected": affected})
}

func (h *Handler) deleteRows(w http.ResponseWriter, r *http.Request) {
	table, ok := h.validateTable(w, r)
	if !ok {
		return
	}
	whereSQL, whereArgs, err := h.parseFilters(r.Context(), table, r.URL.Query())
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if whereSQL == "" {
		writeError(w, http.StatusBadRequest, errors.New("missing filters"))
		return
	}

	var clauses []string
	var args []any
	if whereSQL != "" {
		clauses = append(clauses, whereSQL)
		args = append(args, whereArgs...)
	}
	query := fmt.Sprintf(`DELETE FROM "%s" WHERE %s`, escapeIdent(table), strings.Join(clauses, " AND "))
	res, err := h.db.ExecContext(r.Context(), query, args...)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	affected, _ := res.RowsAffected()
	h.hub.Broadcast(realtime.Event{Table: table, Operation: "delete", Timestamp: time.Now().UTC()})
	writeJSON(w, http.StatusOK, map[string]any{"rowsAffected": affected})
}

func (h *Handler) validateTable(w http.ResponseWriter, r *http.Request) (string, bool) {
	table := chi.URLParam(r, "table")
	if table == "" {
		writeError(w, http.StatusBadRequest, errors.New("missing table"))
		return "", false
	}
	ok, err := h.schema.HasTable(r.Context(), table)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return "", false
	}
	if !ok {
		writeError(w, http.StatusNotFound, errors.New("table not found"))
		return "", false
	}
	return table, true
}

func (h *Handler) parseSelect(ctx context.Context, table, raw string) (string, error) {
	if raw == "" || raw == "*" {
		return "*", nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		col := strings.TrimSpace(p)
		ok, err := h.schema.HasColumn(ctx, table, col)
		if err != nil || !ok {
			return "", fmt.Errorf("invalid select column: %s", col)
		}
		out = append(out, `"`+escapeIdent(col)+`"`)
	}
	return strings.Join(out, ","), nil
}

func (h *Handler) parseFilters(ctx context.Context, table string, q map[string][]string) (string, []any, error) {
	var clauses []string
	var args []any
	for key, values := range q {
		if key == "select" || key == "limit" || key == "offset" || key == "order" {
			continue
		}
		if len(values) == 0 {
			continue
		}
		ok, err := h.schema.HasColumn(ctx, table, key)
		if err != nil || !ok {
			return "", nil, fmt.Errorf("invalid filter column: %s", key)
		}

		for _, raw := range values {
			parts := strings.SplitN(raw, ".", 2)
			if len(parts) != 2 {
				return "", nil, fmt.Errorf("invalid filter syntax for %s", key)
			}
			op, val := parts[0], parts[1]
			ident := `"` + escapeIdent(key) + `"`
			switch op {
			case "eq":
				clauses = append(clauses, ident+" = ?")
				args = append(args, val)
			case "lt":
				clauses = append(clauses, ident+" < ?")
				args = append(args, val)
			case "gt":
				clauses = append(clauses, ident+" > ?")
				args = append(args, val)
			case "like":
				clauses = append(clauses, ident+" LIKE ?")
				args = append(args, strings.ReplaceAll(val, "*", "%"))
			case "in":
				items := strings.Split(val, ",")
				if len(items) == 0 {
					return "", nil, fmt.Errorf("empty in filter for %s", key)
				}
				ph := make([]string, len(items))
				for i, item := range items {
					ph[i] = "?"
					args = append(args, strings.TrimSpace(item))
				}
				clauses = append(clauses, ident+" IN ("+strings.Join(ph, ",")+")")
			default:
				return "", nil, fmt.Errorf("unsupported operator: %s", op)
			}
		}
	}
	return strings.Join(clauses, " AND "), args, nil
}

func (h *Handler) parseOrder(ctx context.Context, table, raw string) string {
	if raw == "" {
		return ""
	}
	parts := strings.SplitN(raw, ".", 2)
	col := parts[0]
	dir := "ASC"
	if len(parts) == 2 && strings.EqualFold(parts[1], "desc") {
		dir = "DESC"
	}
	ok, err := h.schema.HasColumn(ctx, table, col)
	if err != nil || !ok {
		return ""
	}
	return fmt.Sprintf(` ORDER BY "%s" %s`, escapeIdent(col), dir)
}

func (h *Handler) parseLimitOffset(limitRaw, offsetRaw string) string {
	var b strings.Builder
	if limitRaw != "" {
		if lim, err := strconv.Atoi(limitRaw); err == nil && lim > 0 && lim <= 1000 {
			b.WriteString(fmt.Sprintf(" LIMIT %d", lim))
		}
	}
	if offsetRaw != "" {
		if off, err := strconv.Atoi(offsetRaw); err == nil && off >= 0 {
			b.WriteString(fmt.Sprintf(" OFFSET %d", off))
		}
	}
	return b.String()
}

func rowsToMaps(rows *sql.Rows) ([]map[string]any, error) {
	cols, err := rows.Columns()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0)
	for rows.Next() {
		raw := make([]any, len(cols))
		dest := make([]any, len(cols))
		for i := range raw {
			dest[i] = &raw[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		item := make(map[string]any, len(cols))
		for i, col := range cols {
			v := raw[i]
			if bs, ok := v.([]byte); ok {
				item[col] = string(bs)
				continue
			}
			item[col] = v
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func escapeIdent(s string) string {
	return strings.ReplaceAll(s, `"`, `""`)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func timeoutContext(parent context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(parent, 5*time.Second)
}
