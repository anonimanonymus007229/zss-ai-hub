package manager

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"zss.local/zai/internal/manager/provider"
)

// The daemon, the manager's current work and the cached account health
// are independent. A busy daemon can belong to a disabled profile.
type RuntimeStatus struct {
	Account         Profile `json:"account"`
	Daemon          string  `json:"daemon"`
	CheckInProgress bool    `json:"check_in_progress"`
}

func daemonState(ctx context.Context, adapter Provider, home string) string {
	p, ok := adapter.(provider.DaemonState)
	if !ok {
		return "unsupported"
	}
	switch state := p.DaemonState(ctx, home); state {
	case "idle", "busy", "stopped", "unsupported":
		return state
	default:
		return "unknown"
	}
}

// ReadRuntime opens only an existing catalog. Using New here would migrate
// old catalogs and inspect credentials on first use.
func ReadRuntime(ctx context.Context, root string, adapter Provider, name string) (RuntimeStatus, error) {
	return ReadRuntimeWithRelay(ctx, root, adapter, name, nil)
}

// ReadRuntimeWithRelay uses the same route-aware schedule as the dashboard.
// The daemon probe runs after the catalog snapshot has been released.
func ReadRuntimeWithRelay(ctx context.Context, root string, adapter Provider, ref string, running func(string) (bool, error)) (RuntimeStatus, error) {
	name, id, err := splitProfileRef(ref)
	if err != nil {
		return RuntimeStatus{}, err
	}
	db, err := openRuntimeCatalog(root)
	if err != nil {
		return RuntimeStatus{}, err
	}
	defer db.Close()
	m := Manager{root: root, provider: adapter, db: db, relayRunning: running}
	s, err := m.readProfileSnapshot(ctx)
	if err != nil {
		return RuntimeStatus{}, err
	}
	r := s.find(name, id)
	if r.ID == "" {
		if ref == "" {
			return RuntimeStatus{}, errors.New("no active profile, specify a name or select one with zai switch")
		}
		return RuntimeStatus{}, ErrProfileUnavailable
	}
	if !profileName.MatchString(r.Name) {
		return RuntimeStatus{}, errors.New("invalid profile name in catalog")
	}
	return RuntimeStatus{
		Account:         r.displayPlanned(s.now, s.plans[r.ID]),
		Daemon:          daemonState(ctx, adapter, r.home),
		CheckInProgress: r.busy(s.now),
	}, ctx.Err()
}

func openRuntimeCatalog(root string) (*sql.DB, error) {
	path, err := filepath.Abs(filepath.Join(root, "catalog.sqlite3"))
	if err != nil {
		return nil, errors.New("cannot locate profile catalog")
	}
	if err := privateFile(path); errors.Is(err, os.ErrNotExist) {
		return nil, errors.New("no catalog yet, sign in or import a profile first")
	} else if err != nil {
		return nil, errors.New("cannot read private profile catalog")
	}
	db, err := sql.Open("sqlite", catalogURI(path)+"?mode=ro&_pragma=busy_timeout(5000)&_time_format=sqlite")
	if err != nil {
		return nil, errors.New("cannot open profile catalog")
	}
	return db, nil
}

func readRuntimeRecord(ctx context.Context, root string, adapter Provider, ref string) (record, error) {
	name, id, err := splitProfileRef(ref)
	if err != nil {
		return record{}, err
	}
	db, err := openRuntimeCatalog(root)
	if err != nil {
		return record{}, err
	}
	defer db.Close()
	query := profileQuery + " AND p.removed_at IS NULL"
	args := []any{adapter.ID()}
	switch {
	case id != "":
		query += " AND p.id=?"
		args = append(args, id)
	case name == "":
		query += " AND a.profile_id IS NOT NULL"
	default:
		query += " AND p.name=?"
		args = append(args, name)
	}
	r, err := scanRecord(adapter, db.QueryRowContext(ctx, query, args...))
	if ctx.Err() != nil {
		return record{}, ctx.Err()
	}
	if errors.Is(err, sql.ErrNoRows) {
		if ref == "" {
			return record{}, errors.New("no active profile, specify a name or select one with zai switch")
		}
		return record{}, ErrProfileUnavailable
	}
	if err != nil || !profileName.MatchString(r.Name) {
		return record{}, errors.New("cannot read profile catalog, run zai accounts to check or migrate it")
	}
	return r, nil
}
