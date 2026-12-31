package catalogfile

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// Setting reads an existing private catalog without creating it or running
// migrations. Provider subprocesses can be started inside a manager transaction,
// so never wait for a connection from the manager's single-connection pool.
func Setting(ctx context.Context, key string) (string, error) {
	root, err := Root()
	if err != nil {
		return "", err
	}
	path := filepath.Join(root, "catalog.sqlite3")
	if err := Private(path); errors.Is(err, os.ErrNotExist) {
		return "", nil
	} else if err != nil {
		return "", err
	}
	db, err := sql.Open("sqlite", URI(path)+"?mode=ro&_pragma=busy_timeout(250)")
	if err != nil {
		return "", err
	}
	defer db.Close()
	var value string
	err = db.QueryRowContext(ctx, "SELECT value FROM settings WHERE key=?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}
