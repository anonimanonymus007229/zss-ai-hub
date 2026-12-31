package manager

import (
	"context"
	"database/sql"
	"time"
)

// A known weekly zero remains authoritative until its reset.
func (p Profile) weeklyDepletedUntil(now time.Time) time.Time {
	var until time.Time
	if p.Quota == nil || p.Quota.ObservedAt.IsZero() || p.Quota.ObservedAt.After(now) {
		return until
	}
	for _, window := range p.Quota.Windows {
		if window.Pool == p.PrimaryFamily() && window.Window == "weekly" &&
			window.RemainingPercent != nil && *window.RemainingPercent == 0 && window.ResetAt != nil {
			if reset := p.localReset(*window.ResetAt); reset.After(now) && reset.After(until) {
				until = reset
			}
		}
	}
	return until
}

// Health and scheduling are independent. An empty primary family can
// coexist with a usable alternate family that needs a fresh observation.
func (r record) weeklyDeferral(now time.Time) time.Time {
	if !r.deferWeeklyChecks {
		return time.Time{}
	}
	return r.weeklyDepletedUntil(now)
}

// Other quota families can expire sooner than this scheduled check, and a
// provider's retry deadline can extend past reset.
func (r record) scheduledCheckAt(now time.Time) time.Time {
	if r.Live == nil {
		return time.Time{}
	}
	// A ready status without its quota snapshot still needs an initial
	// check. Treat a clock rollback the same way and respect Retry-After.
	if r.Live.CheckedAt.After(now) || r.Live.Health == "ready" && r.Quota == nil {
		if retry := r.Live.RetryAt; retry != nil && retry.After(now) {
			return *retry
		}
		return now
	}
	next := r.Live.NextCheckAt
	reset := r.weeklyDeferral(now)
	if reset.IsZero() {
		return next
	}
	// A new signal can advance a healthy schedule, including a long
	// custom interval. Failures still wait for their own retry deadline.
	if r.weeklyHint.After(r.lastWeeklyCheck()) && !r.weeklyHint.After(now) && !r.familyHeld(r.PrimaryFamily(), now) {
		if r.Live.Health == "ready" || next.Before(r.weeklyHint) {
			next = r.weeklyHint
		}
	} else if reset.After(next) {
		next = reset
	}
	if retry := r.Live.RetryAt; retry != nil && retry.After(next) {
		return *retry
	}
	return next
}

func (m *Manager) dueProfile(ctx context.Context, tx *sql.Tx, now time.Time) (record, error) {
	// Most ticks have no expired observations. Avoid loading quota JSON or
	// inspecting the relay lease until a check could actually be due.
	var pending bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM profiles p
		LEFT JOIN live_checks l ON l.profile_id=p.id
		LEFT JOIN usage_jobs j ON j.profile_id=p.id
		LEFT JOIN settings hint ON hint.key=p.provider||'.weekly_reset_hint'
		WHERE p.provider=? AND p.enabled=1 AND p.removed_at IS NULL
		AND (p.cooldown_until IS NULL OR julianday(p.cooldown_until)<=julianday(?))
		AND (l.next_check_at IS NULL OR julianday(l.next_check_at)<=julianday(?)
			OR julianday(l.checked_at)>julianday(?)
			OR (l.health='ready' AND (julianday(l.checked_at)<=julianday(hint.value)
				OR NOT EXISTS (SELECT 1 FROM quota_snapshots q WHERE q.profile_id=p.id))))
		AND (j.expires_at IS NULL OR julianday(j.expires_at)<=julianday(?))
	)`, m.provider.ID(), now, now, now, now).Scan(&pending)
	if err != nil {
		return record{}, err
	}
	if !pending {
		return record{}, sql.ErrNoRows
	}
	s, err := m.profileSnapshot(ctx, tx, now)
	if err != nil {
		return record{}, err
	}
	var best, sample record
	var priority int
	var earliest time.Time
	for _, r := range s.records {
		if !r.Enabled || r.cooling(now) || r.busy(now) {
			continue
		}
		plan := s.plans[r.ID]
		next := plan.nextCheck(r, now)
		if !next.After(now) {
			if idle, err := m.probeIdle(r); err != nil {
				return record{}, err
			} else if !idle {
				continue
			}
			order := plan.checkPriority(r, now)
			if best.ID == "" || order < priority || order == priority &&
				(next.Before(earliest) || next.Equal(earliest) && r.Active && !best.Active) {
				best, priority, earliest = r, order, next
			}
			continue
		}
		// Prefer regular work and signaled checks over an exploratory
		// check. Rotate by oldest attempt, even if the active is empty.
		if r.Live.NextCheckAt.After(now) || r.weeklyDeferral(now).IsZero() ||
			r.familyHeld(r.PrimaryFamily(), now) || r.Live.RetryAt != nil && r.Live.RetryAt.After(now) {
			continue
		}
		if last := r.lastWeeklyCheck(); now.Sub(last) >= weeklyProbeInterval &&
			(sample.ID == "" || last.Before(sample.lastWeeklyCheck())) {
			sample = r
		}
	}
	if best.ID != "" {
		return best, nil
	}
	if sample.ID != "" {
		return sample, sample.checkWeeklyBudget(tx, now)
	}
	return record{}, sql.ErrNoRows
}

// Keep active checks and urgent relay rechecks ahead of a newly promoted
// standby, then drain ordinary work by actual deadline and name.
func (p refreshPlan) checkPriority(r record, now time.Time) int {
	switch {
	case r.Active && (r.Live == nil || now.Sub(r.Live.CheckedAt) >= time.Minute):
		return 0
	case r.Live != nil && r.Relay != nil && r.Live.CheckedAt.Equal(r.Relay.CheckedAt) &&
		r.Live.NextCheckAt.Sub(r.Live.CheckedAt) < time.Minute:
		return 1
	case p.position > 0 && p.position <= nearStandbys:
		return 1 + p.position
	default:
		return 2 + nearStandbys
	}
}
