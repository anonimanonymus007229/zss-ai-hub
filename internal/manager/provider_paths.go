package manager

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"zss.local/zai/internal/providers/executable"
)

// ProviderPaths is a cached, local settings read. Redraws never run a CLI.
func (m *Manager) ProviderPaths(ctx context.Context) (map[string]executable.Tool, error) {
	paths := make(map[string]executable.Tool)
	if m.db == nil {
		return paths, nil
	}
	rows, err := m.db.QueryContext(ctx, "SELECT key,value FROM settings WHERE key IN (?,?)", executable.Key(executable.Codex), executable.Key(executable.AGY))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, err
		}
		id := executable.Codex
		if key == executable.Key(executable.AGY) {
			id = executable.AGY
		}
		var t executable.Tool
		if json.Unmarshal([]byte(raw), &t) == nil && t.Path != "" {
			paths[id] = t
		}
	}
	return paths, rows.Err()
}

// ConfigureProvider validates before writing. A failed manual selection or
// explicit rescan leaves the previous working choice intact.
func (m *Manager) ConfigureProvider(ctx context.Context, id, path string) (executable.Tool, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	t, err := executable.Discover(ctx, id, executable.Tool{}, path)
	if err != nil {
		return t, err
	}
	raw, err := json.Marshal(t)
	if err != nil {
		return t, err
	}
	_, err = m.db.ExecContext(ctx, `INSERT INTO settings(key,value) VALUES(?,?)
 ON CONFLICT(key) DO UPDATE SET value=excluded.value`, executable.Key(id), string(raw))
	return t, err
}

// DetectProviders checks both installations on startup. Never hold a catalog
// transaction across a subprocess or overwrite a concurrent manual selection.
func (m *Manager) DetectProviders(ctx context.Context) (map[string]executable.Tool, error) {
	paths, err := m.ProviderPaths(ctx)
	if err != nil {
		return nil, err
	}
	for _, id := range []string{executable.Codex, executable.AGY} {
		old := paths[id]
		probe, cancel := context.WithTimeout(ctx, 8*time.Second)
		next, err := executable.Discover(probe, id, old, "")
		cancel()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil && !errors.Is(err, executable.ErrUnavailable) {
			continue
		}
		if old == next {
			continue
		}
		before, _ := json.Marshal(old)
		after, _ := json.Marshal(next)
		switch {
		case old.Path == "":
			_, err = m.db.ExecContext(ctx, "INSERT OR IGNORE INTO settings(key,value) VALUES(?,?)", executable.Key(id), string(after))
		case next.Path == "":
			_, err = m.db.ExecContext(ctx, "DELETE FROM settings WHERE key=? AND value=?", executable.Key(id), string(before))
		default:
			_, err = m.db.ExecContext(ctx, "UPDATE settings SET value=? WHERE key=? AND value=?", string(after), executable.Key(id), string(before))
		}
		if err != nil {
			return nil, err
		}
	}
	return m.ProviderPaths(ctx)
}
