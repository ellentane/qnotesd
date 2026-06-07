package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"sort"
	"strconv"
	"strings"

	"github.com/ellentane/qnotesd/migrations"
)

func (s *Store) Migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version INTEGER PRIMARY KEY,
		filename TEXT,
		checksum TEXT,
		applied_at TEXT NOT NULL
	)`); err != nil {
		return err
	}
	if err := s.ensureMigrationMetadataColumns(ctx); err != nil {
		return err
	}

	files, err := fs.Glob(migrations.FS, "*.up.sql")
	if err != nil {
		return err
	}
	sort.Strings(files)

	for _, file := range files {
		version, err := migrationVersion(file)
		if err != nil {
			return err
		}
		sqlText, err := migrations.FS.ReadFile(file)
		if err != nil {
			return err
		}
		checksum := sha256Hex(sqlText)
		applied, err := s.migrationApplied(ctx, version)
		if err != nil {
			return err
		}
		if applied {
			if err := s.verifyOrBackfillMigration(ctx, version, file, checksum); err != nil {
				return err
			}
			continue
		}
		if err := s.applyMigration(ctx, version, file, checksum, string(sqlText)); err != nil {
			return fmt.Errorf("apply migration %d: %w", version, err)
		}
	}
	return nil
}

func (s *Store) ensureMigrationMetadataColumns(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "PRAGMA table_info(schema_migrations)")
	if err != nil {
		return err
	}
	defer rows.Close()
	columns := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, typ string
		var notNull int
		var defaultValue any
		var pk int
		if err := rows.Scan(&cid, &name, &typ, &notNull, &defaultValue, &pk); err != nil {
			return err
		}
		columns[name] = true
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, column := range []string{"filename", "checksum"} {
		if columns[column] {
			continue
		}
		if _, err := s.db.ExecContext(ctx, "ALTER TABLE schema_migrations ADD COLUMN "+column+" TEXT"); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) migrationApplied(ctx context.Context, version int) (bool, error) {
	var n int
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM schema_migrations WHERE version = ?", version).Scan(&n)
	return n > 0, err
}

func (s *Store) verifyOrBackfillMigration(ctx context.Context, version int, filename, checksum string) error {
	var recordedFilename, recordedChecksum string
	err := s.db.QueryRowContext(ctx, `SELECT COALESCE(filename, ''), COALESCE(checksum, '')
		FROM schema_migrations WHERE version = ?`, version).Scan(&recordedFilename, &recordedChecksum)
	if err != nil {
		return err
	}
	if recordedChecksum == "" {
		_, err := s.db.ExecContext(ctx, `UPDATE schema_migrations SET filename = ?, checksum = ?
			WHERE version = ? AND COALESCE(checksum, '') = ''`, filename, checksum, version)
		return err
	}
	if recordedChecksum != checksum {
		return fmt.Errorf("migration %d checksum mismatch: database has %s, embedded %s", version, recordedChecksum, checksum)
	}
	if recordedFilename != "" && recordedFilename != filename {
		return fmt.Errorf("migration %d filename mismatch: database has %q, embedded %q", version, recordedFilename, filename)
	}
	if recordedFilename == "" {
		_, err := s.db.ExecContext(ctx, "UPDATE schema_migrations SET filename = ? WHERE version = ?", filename, version)
		return err
	}
	return nil
}

func (s *Store) applyMigration(ctx context.Context, version int, filename, checksum, sqlText string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, sqlText); err != nil {
		_ = tx.Rollback()
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO schema_migrations(version, filename, checksum, applied_at)
		VALUES (?, ?, ?, strftime('%Y-%m-%dT%H:%M:%fZ', 'now'))`, version, filename, checksum); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}

func (s *Store) CurrentSchemaVersion(ctx context.Context) (int, error) {
	var version int
	err := s.db.QueryRowContext(ctx, "SELECT COALESCE(MAX(version), 0) FROM schema_migrations").Scan(&version)
	if err != nil {
		return 0, err
	}
	return version, nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func migrationVersion(name string) (int, error) {
	base := name
	if idx := strings.IndexByte(name, '_'); idx >= 0 {
		base = name[:idx]
	}
	version, err := strconv.Atoi(base)
	if err != nil {
		return 0, fmt.Errorf("invalid migration filename %q", name)
	}
	return version, nil
}
