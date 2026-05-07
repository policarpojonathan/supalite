package schema

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"sync"
	"time"
)

type Column struct {
	Name         string `json:"name"`
	DataType     string `json:"dataType"`
	NotNull      bool   `json:"notNull"`
	PrimaryKey   bool   `json:"primaryKey"`
	IsForeignKey bool   `json:"isForeignKey"`
}

type Table struct {
	Name    string   `json:"name"`
	Columns []Column `json:"columns"`
}

type Snapshot struct {
	Tables    []Table   `json:"tables"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Service struct {
	db    *sql.DB
	cache Snapshot
	mu    sync.RWMutex
}

func NewService(db *sql.DB) *Service {
	return &Service{db: db}
}

func (s *Service) Refresh(ctx context.Context) (Snapshot, error) {
	tables, err := s.listTables(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	snap := Snapshot{Tables: tables, UpdatedAt: time.Now().UTC()}
	s.mu.Lock()
	s.cache = snap
	s.mu.Unlock()
	return snap, nil
}

func (s *Service) Get(ctx context.Context) (Snapshot, error) {
	s.mu.RLock()
	if len(s.cache.Tables) > 0 {
		defer s.mu.RUnlock()
		return s.cache, nil
	}
	s.mu.RUnlock()
	return s.Refresh(ctx)
}

func (s *Service) HasTable(ctx context.Context, table string) (bool, error) {
	snap, err := s.Get(ctx)
	if err != nil {
		return false, err
	}
	for _, t := range snap.Tables {
		if t.Name == table {
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) HasColumn(ctx context.Context, table, column string) (bool, error) {
	snap, err := s.Get(ctx)
	if err != nil {
		return false, err
	}
	for _, t := range snap.Tables {
		if t.Name != table {
			continue
		}
		for _, c := range t.Columns {
			if c.Name == column {
				return true, nil
			}
		}
	}
	return false, nil
}

func (s *Service) listTables(ctx context.Context) ([]Table, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT name
		FROM sqlite_master
		WHERE type='table'
		  AND name NOT LIKE 'sqlite_%'
		ORDER BY name;
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		if isInternalTable(name) {
			continue
		}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}

	tables := make([]Table, 0, len(names))
	for _, name := range names {
		cols, err := s.listColumns(ctx, name)
		if err != nil {
			return nil, err
		}
		tables = append(tables, Table{Name: name, Columns: cols})
	}
	return tables, nil
}

func isInternalTable(name string) bool {
	return strings.HasPrefix(name, "_supalite_") || strings.HasPrefix(name, "sqlite_")
}

func (s *Service) listColumns(ctx context.Context, table string) ([]Column, error) {
	// Get FK info first
	fkQuery := fmt.Sprintf(`PRAGMA foreign_key_list("%s")`, strings.ReplaceAll(table, `"`, `""`))
	fkRows, err := s.db.QueryContext(ctx, fkQuery)
	if err != nil {
		return nil, err
	}
	defer fkRows.Close()

	fks := make(map[string]bool)
	for fkRows.Next() {
		var id, seq int
		var table, from, to, onUpdate, onDelete, match string
		if err := fkRows.Scan(&id, &seq, &table, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			return nil, err
		}
		fks[from] = true
	}

	// Get column info
	query := fmt.Sprintf(`PRAGMA table_info("%s")`, strings.ReplaceAll(table, `"`, `""`))
	rows, err := s.db.QueryContext(ctx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var cols []Column
	for rows.Next() {
		var cid int
		var name, dataType string
		var notNull, pk int
		var dflt sql.NullString
		if err := rows.Scan(&cid, &name, &dataType, &notNull, &dflt, &pk); err != nil {
			return nil, err
		}
		cols = append(cols, Column{
			Name:         name,
			DataType:     dataType,
			NotNull:      notNull == 1,
			PrimaryKey:   pk == 1,
			IsForeignKey: fks[name],
		})
	}
	return cols, rows.Err()
}
