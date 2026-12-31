package manager

import (
	"context"
	"database/sql"
	"time"
)

// A provider's catalog state at one instant. Queue positions are derived
// from the current policy and observations, never saved as a second source
// of truth. Activation still checks the winning file and route independently.
type profileSnapshot struct {
	now      time.Time
	policy   SwitchPolicy
	records  []record
	current  record
	relay    bool
	eligible map[string]bool
	plans    map[string]refreshPlan
}

func (m *Manager) readProfileSnapshot(ctx context.Context) (profileSnapshot, error) {
	tx, err := m.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return profileSnapshot{}, err
	}
	defer tx.Rollback()
	return m.profileSnapshot(ctx, tx, time.Now())
}

// Attach a schedule to a completed operation only for the same observation.
// A concurrent refresh or a failed preview must not replace the result or
// turn an already committed update into an apparent failure.
func (m *Manager) committedProfile(ctx context.Context, r record) Profile {
	if !r.Active && r.Enabled && r.RemovedAt == nil && r.Live != nil && r.Live.Health == "ready" &&
		quotaFamilies(m.provider).AdaptiveStandbyRefresh {
		if s, err := m.readProfileSnapshot(ctx); err == nil {
			current := s.find("", r.ID)
			if current.Live != nil && current.Live.CheckedAt.Equal(r.Live.CheckedAt) &&
				current.Live.NextCheckAt.Equal(r.Live.NextCheckAt) {
				return r.displayPlanned(s.now, s.plans[r.ID])
			}
		}
	}
	return r.display()
}

func (m *Manager) profileSnapshot(ctx context.Context, tx *sql.Tx, now time.Time) (profileSnapshot, error) {
	s := profileSnapshot{now: now, eligible: make(map[string]bool)}
	var err error
	s.policy, err = m.readPolicy(tx)
	if err != nil {
		return s, err
	}
	s.records, err = m.records(tx, false)
	if err != nil {
		return s, err
	}
	for _, r := range s.records {
		if r.Active {
			s.current = r
			break
		}
	}
	routes, err := m.standbyRoutes(ctx, tx, now)
	if err != nil {
		return s, err
	}
	s.relay = m.relayActive()
	_, assigned := routes[s.current.ID]
	requireProxy := assigned && s.policy.ProxyFailover != ProxyFailoverProfile
	adaptive := m.adaptiveRefresh(s.policy)
	forecast := make(map[string]bool)
	for _, r := range s.records {
		available, assigned := routes[r.ID]
		if assigned && (!s.relay || !available) || !assigned && requireProxy {
			continue
		}
		if r.eligibleStandby(s.current.Name, s.policy, now) {
			s.eligible[r.ID] = true
			forecast[r.ID] = true
		} else if adaptive && r.cachedStandby(s.policy, now) {
			forecast[r.ID] = true
		}
	}
	if adaptive {
		s.planRefreshes(forecast)
	}
	return s, ctx.Err()
}

// An empty selector refers to the active profile in the same snapshot.
func (s profileSnapshot) find(name, id string) record {
	if name == "" && id == "" {
		return s.current
	}
	for _, r := range s.records {
		if id != "" && r.ID == id || id == "" && r.Name == name {
			return r
		}
	}
	return record{}
}

func (s profileSnapshot) profiles() []Profile {
	profiles := make([]Profile, len(s.records))
	for i, r := range s.records {
		profiles[i] = r.displayPlanned(s.now, s.plans[r.ID])
	}
	return profiles
}

// Read all assignments in one query. An absent row is direct. An assigned
// route with a missing or cooling endpoint stays assigned and unavailable.
func (m *Manager) standbyRoutes(ctx context.Context, tx *sql.Tx, now time.Time) (map[string]bool, error) {
	clock, err := readProxyClock(ctx, tx, now)
	if err != nil || clock.version < 13 {
		return nil, err // Read-only previews can predate proxy support.
	}
	query, args := clock.query(`SELECT a.profile_id,`+proxyAvailability+`
		FROM profile_proxy_assignments a JOIN profiles pr ON pr.id=a.profile_id
		LEFT JOIN timed_proxies p ON p.id=a.proxy_id
		WHERE pr.provider=? AND pr.removed_at IS NULL`, m.provider.ID())
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	routes := make(map[string]bool)
	for rows.Next() {
		var id string
		var available bool
		if err := rows.Scan(&id, &available); err != nil {
			return nil, err
		}
		routes[id] = available
	}
	return routes, rows.Err()
}
