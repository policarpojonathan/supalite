package auth

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

type Operation string

const (
	OpSelect Operation = "select"
	OpInsert Operation = "insert"
	OpUpdate Operation = "update"
	OpDelete Operation = "delete"
)

type FilterRule struct {
	Column string `json:"column"`
	Op     string `json:"op"`
	Value  string `json:"value"`
}

type Engine struct {
	db *sql.DB
}

func NewEngine(db *sql.DB) *Engine {
	return &Engine{db: db}
}

func (e *Engine) ResolveRole(ctx context.Context, token, explicitRole string) (string, error) {
	if explicitRole != "" {
		return explicitRole, nil
	}
	if token == "" {
		return "anonymous", nil
	}
	var role string
	err := e.db.QueryRowContext(ctx, `
		SELECT role FROM _supalite_metadata_users WHERE token = ? LIMIT 1
	`, token).Scan(&role)
	if err == sql.ErrNoRows {
		return "anonymous", nil
	}
	if err != nil {
		return "", err
	}
	return role, nil
}

func (e *Engine) BuildFilter(ctx context.Context, role, table string, op Operation) (string, []any, error) {
	if role == "admin" {
		return "", nil, nil
	}

	var raw string
	err := e.db.QueryRowContext(ctx, `
		SELECT filter_json
		FROM _supalite_metadata_policies
		WHERE role = ? AND table_name = ? AND operation = ?
		LIMIT 1
	`, role, table, string(op)).Scan(&raw)
	if err == sql.ErrNoRows {
		return "", nil, errors.New("operation not allowed by policy")
	}
	if err != nil {
		return "", nil, err
	}
	if strings.TrimSpace(raw) == "" {
		return "", nil, nil
	}

	var rule FilterRule
	if err := json.Unmarshal([]byte(raw), &rule); err != nil {
		return "", nil, fmt.Errorf("invalid policy filter_json: %w", err)
	}
	if rule.Column == "" || rule.Op == "" {
		return "", nil, errors.New("invalid policy rule")
	}

	switch rule.Op {
	case "eq":
		if rule.Value == "$role" {
			return fmt.Sprintf(`"%s" = ?`, escapeIdent(rule.Column)), []any{role}, nil
		}
		return fmt.Sprintf(`"%s" = ?`, escapeIdent(rule.Column)), []any{rule.Value}, nil
	case "neq":
		return fmt.Sprintf(`"%s" <> ?`, escapeIdent(rule.Column)), []any{rule.Value}, nil
	default:
		return "", nil, errors.New("unsupported policy operator")
	}
}

func escapeIdent(s string) string {
	return strings.ReplaceAll(s, `"`, `""`)
}
