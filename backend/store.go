package main

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"
)

// Two notes per module: "mine" is what the user writes about a subject, "ai" is
// what an agent keeps about it. Nothing else is tracked.
const (
	KindMine = "mine"
	KindAI   = "ai"
)

var ErrNotFound = errors.New("not found")

type Note struct {
	Module    string `json:"module"`
	Kind      string `json:"kind"`
	Markdown  string `json:"markdown"`
	UpdatedAt string `json:"updated_at"`
}

// Module is what a listing shows: the name and when each of its two notes was
// last written.
type Module struct {
	Module     string `json:"module"`
	MineAt     string `json:"mine_at,omitempty"`
	AIAt       string `json:"ai_at,omitempty"`
	MineChars  int    `json:"mine_chars"`
	AICharsLen int    `json:"ai_chars"`
}

// open creates the database below dir and brings up the one table it needs.
func open(dir string) (*sql.DB, error) {
	path := filepath.Join(dir, "tracker.db")
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	// SQLite takes one writer at a time.
	db.SetMaxOpenConns(1)
	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}

	// rules is one row: how the user wants their subjects handled, written by
	// them and read by whoever works on it.
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS rules (
		id         INTEGER PRIMARY KEY CHECK (id = 1),
		markdown   TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL DEFAULT (datetime('now'))
	)`); err != nil {
		db.Close()
		return nil, fmt.Errorf("create rules: %w", err)
	}

	// module is NOCASE so "Analysis" and "analysis" are the same subject, while
	// the spelling the user chose is the one kept.
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS notes (
		module     TEXT NOT NULL COLLATE NOCASE,
		kind       TEXT NOT NULL CHECK (kind IN ('mine', 'ai')),
		markdown   TEXT NOT NULL DEFAULT '',
		updated_at TEXT NOT NULL DEFAULT (datetime('now')),
		PRIMARY KEY (module, kind)
	)`); err != nil {
		db.Close()
		return nil, fmt.Errorf("create table: %w", err)
	}
	return db, nil
}

// Rules is the one document that holds for every module.
type Rules struct {
	Markdown  string `json:"markdown"`
	UpdatedAt string `json:"updated_at"`
}

func rules(db *sql.DB) (Rules, error) {
	var r Rules
	err := db.QueryRow(`SELECT markdown, updated_at FROM rules WHERE id = 1`).
		Scan(&r.Markdown, &r.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Rules{}, nil
	}
	if err != nil {
		return r, fmt.Errorf("read rules: %w", err)
	}
	return r, nil
}

func putRules(db *sql.DB, markdown string) error {
	_, err := db.Exec(`INSERT INTO rules (id, markdown) VALUES (1, ?)
		ON CONFLICT (id) DO UPDATE SET markdown = excluded.markdown,
			updated_at = datetime('now')`, markdown)
	if err != nil {
		return fmt.Errorf("write rules: %w", err)
	}
	return nil
}

// validKind keeps the two kinds the only ones there are.
func validKind(kind string) error {
	if kind != KindMine && kind != KindAI {
		return fmt.Errorf("kind must be %q or %q", KindMine, KindAI)
	}
	return nil
}

func cleanModule(module string) (string, error) {
	module = strings.TrimSpace(module)
	if module == "" {
		return "", errors.New("module must not be empty")
	}
	if len(module) > 200 {
		return "", errors.New("module name is too long")
	}
	return module, nil
}

// put writes one note, replacing what was there.
func put(db *sql.DB, module, kind, markdown string) error {
	module, err := cleanModule(module)
	if err != nil {
		return err
	}
	if err := validKind(kind); err != nil {
		return err
	}
	// The spelling the module was first written with is the one it keeps.
	if existing, err := spelling(db, module); err == nil {
		module = existing
	}
	_, err = db.Exec(`INSERT INTO notes (module, kind, markdown) VALUES (?, ?, ?)
		ON CONFLICT (module, kind) DO UPDATE SET
			markdown = excluded.markdown,
			updated_at = datetime('now')`, module, kind, markdown)
	if err != nil {
		return fmt.Errorf("write %s notes of %q: %w", kind, module, err)
	}
	return nil
}

// spelling returns how this module is already written, if it is known at all.
func spelling(db *sql.DB, module string) (string, error) {
	var stored string
	err := db.QueryRow(`SELECT module FROM notes WHERE module = ? LIMIT 1`, module).Scan(&stored)
	return stored, err
}

func get(db *sql.DB, module, kind string) (Note, error) {
	var n Note
	if err := validKind(kind); err != nil {
		return n, err
	}
	err := db.QueryRow(`SELECT module, kind, markdown, updated_at FROM notes
		WHERE module = ? AND kind = ?`, module, kind).
		Scan(&n.Module, &n.Kind, &n.Markdown, &n.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return n, ErrNotFound
	}
	if err != nil {
		return n, fmt.Errorf("read %s notes of %q: %w", kind, module, err)
	}
	return n, nil
}

// both returns the two notes of a module; a missing one comes back empty, so a
// caller never has to ask twice.
func both(db *sql.DB, module string) (Note, Note, error) {
	mine, err := get(db, module, KindMine)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return mine, Note{}, err
	}
	ai, err := get(db, module, KindAI)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return mine, ai, err
	}
	if stored, err := spelling(db, module); err == nil {
		module = stored
	}
	mine.Module, mine.Kind = module, KindMine
	ai.Module, ai.Kind = module, KindAI
	return mine, ai, nil
}

func modules(db *sql.DB) ([]Module, error) {
	rows, err := db.Query(`SELECT module,
			max(CASE WHEN kind = 'mine' THEN updated_at END),
			max(CASE WHEN kind = 'ai'   THEN updated_at END),
			sum(CASE WHEN kind = 'mine' THEN length(markdown) ELSE 0 END),
			sum(CASE WHEN kind = 'ai'   THEN length(markdown) ELSE 0 END)
		FROM notes GROUP BY module COLLATE NOCASE ORDER BY module`)
	if err != nil {
		return nil, fmt.Errorf("list modules: %w", err)
	}
	defer rows.Close()

	var out []Module
	for rows.Next() {
		var m Module
		var mineAt, aiAt sql.NullString
		if err := rows.Scan(&m.Module, &mineAt, &aiAt, &m.MineChars, &m.AICharsLen); err != nil {
			return nil, fmt.Errorf("scan module: %w", err)
		}
		m.MineAt, m.AIAt = mineAt.String, aiAt.String
		out = append(out, m)
	}
	return out, rows.Err()
}

// remove drops a module with both its notes.
func remove(db *sql.DB, module string) error {
	res, err := db.Exec(`DELETE FROM notes WHERE module = ?`, module)
	if err != nil {
		return fmt.Errorf("delete %q: %w", module, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
