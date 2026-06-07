package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type DBConfig struct {
	Path        string
	ReadOnly    bool
	BusyTimeout time.Duration
}

type Store struct {
	db   *sql.DB
	path string
}

type Tx struct {
	tx *sql.Tx
}

func Open(ctx context.Context, cfg DBConfig) (*Store, error) {
	if cfg.Path == "" {
		return nil, fmt.Errorf("database path is empty")
	}
	if cfg.BusyTimeout == 0 {
		cfg.BusyTimeout = 250 * time.Millisecond
	}
	if cfg.Path != ":memory:" && !cfg.ReadOnly {
		if err := os.MkdirAll(filepath.Dir(cfg.Path), 0o755); err != nil {
			return nil, err
		}
	}
	dsn := cfg.Path
	if cfg.ReadOnly && cfg.Path != ":memory:" {
		u := url.URL{Scheme: "file", Path: cfg.Path}
		q := u.Query()
		q.Set("mode", "ro")
		dsn = u.String() + "?" + q.Encode()
	}
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)

	store := &Store{db: db, path: cfg.Path}
	if err := store.configure(ctx, cfg); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

func (s *Store) configure(ctx context.Context, cfg DBConfig) error {
	if _, err := s.db.ExecContext(ctx, "PRAGMA foreign_keys = ON"); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout = %d", int(cfg.BusyTimeout.Milliseconds()))); err != nil {
		return err
	}
	if !cfg.ReadOnly {
		if _, err := s.db.ExecContext(ctx, "PRAGMA journal_mode = WAL"); err != nil && cfg.Path != ":memory:" {
			return err
		}
	}
	return nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) Path() string {
	return s.path
}

func (s *Store) WithTx(ctx context.Context, fn func(*Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	wrapped := &Tx{tx: tx}
	if err := fn(wrapped); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *Store) DB() *sql.DB {
	return s.db
}
