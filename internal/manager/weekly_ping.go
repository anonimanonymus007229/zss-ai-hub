package manager

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"errors"
	"time"

	"zss.local/zai/internal/manager/provider"
	"zss.local/zai/internal/proxy"
)

// Discovery, the prompt and the subsequent quota read share one route. Never
// grant a native process access to a profile that requires an outbound proxy.
func (m *Manager) pingWeeklyWindow(ctx context.Context, starter provider.WeeklyWindowStarter, candidate record, automatic bool) (WeeklyWindowResult, proxy.Route) {
	result := WeeklyWindowResult{Account: candidate.display(), Outcome: "skipped", Stage: weeklyPingStage}
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	routed, supportsRoute := starter.(provider.RoutedWeeklyWindowStarter)
	var route proxy.Route
	var installationID string
	job, err := m.claimUsage(ctx, "", candidate.ID, func(tx *sql.Tx, r record) error {
		now := time.Now()
		if !r.weeklyStartDue(now) || !hmac.Equal(candidate.digest, r.digest) {
			return ErrUsageDiscarded
		}
		var err error
		route, err = m.proxyRoute(ctx, tx, r.ID)
		if route.DirectFallback {
			return proxy.ErrProxyUnavailable
		}
		if err != nil || route.Proxy == nil {
			return err
		}
		if !supportsRoute {
			return errProxyNativeOperation
		}
		installationID, err = m.profileInstallationID(tx, r.ID)
		return err
	})
	if err != nil {
		switch {
		case errors.Is(err, errProxyNativeOperation):
			result.Reason = "proxy-routed ping is unsupported"
			m.deferWeeklyPing(candidate.ID, nil)
		case proxyRequestFailed(err):
			result.Reason = "assigned proxy unavailable"
			m.deferWeeklyPing(candidate.ID, nil)
		case errors.Is(err, ErrProfileBusy):
			result.Reason = "profile busy"
		case errors.Is(err, ErrProfileUnavailable), errors.Is(err, ErrUsageDiscarded):
			result.Reason = "profile or weekly settings changed"
		default:
			result.Outcome, result.Reason = "failed", "could not reserve weekly start"
		}
		return result, route
	}
	defer m.db.Exec("DELETE FROM usage_jobs WHERE profile_id=? AND job_id=?", job.record.ID, job.token)
	result.Account = job.record.display()
	if job.raw == nil || !job.record.weeklyStartDue(time.Now()) {
		result.Reason = "profile changed"
		return result, route
	}
	job.egress = route
	authorized := false
	authorize := func() error {
		if authorized {
			return ErrUsageDiscarded
		}
		if err := m.authorizeWeeklyPing(ctx, job, automatic); err != nil {
			return err
		}
		authorized = true
		return nil
	}
	if route.Proxy != nil {
		err = routed.StartWeeklyWindowRouted(ctx, job.record.home, job.raw, installationID, authorize, profileTransport{m, route})
	} else if err = authorize(); err == nil {
		err = starter.StartWeeklyWindow(ctx, job.record.home, job.raw)
	}
	switch {
	case errors.Is(err, ErrUsageDiscarded):
		result.Reason = "profile or weekly settings changed"
	case !authorized || errors.Is(err, provider.ErrWeeklyPingRejected) || errors.Is(err, proxy.ErrProxyUnavailable) ||
		errors.Is(err, proxy.ErrProxyBusy) || errors.Is(err, proxy.ErrInvalidRoute) || errors.Is(err, proxy.ErrInvalidConfig):
		// No inference was accepted. Do not consume the single attempt
		// or hammer the provider on every one-second monitor tick.
		m.deferWeeklyPing(job.record.ID, job)
		result.Outcome, result.Reason = "failed", "could not prepare ping"
		if proxyRequestFailed(err) {
			result.Reason = "assigned proxy unavailable"
		} else if errors.Is(err, provider.ErrWeeklyPingRejected) {
			result.Reason = "provider rejected ping"
		}
	case err != nil:
		// The request may have reached the provider. Keep the reservation.
		result.Outcome, result.Reason = "failed", "ping completion unknown"
	default:
		result.Outcome = "unverified"
	}
	return result, route
}

// A workspace or model lookup may take seconds. Recheck the current lease,
// login, user settings and route just before committing to a metered request.
func (m *Manager) authorizeWeeklyPing(ctx context.Context, job *usageJob, automatic bool) error {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	r, err := m.lookupID(tx, job.record.ID)
	if err != nil || !jobActive(ctx, tx, job) || !r.weeklyStartDue(now) ||
		!hmac.Equal(job.record.digest, r.digest) || m.unchanged(r, job.raw) != nil {
		return ErrUsageDiscarded
	}
	if current, err := m.proxyRouteCurrent(ctx, tx, job.egress); err != nil || !current {
		return proxy.ErrProxyUnavailable
	}
	if automatic {
		var enabled bool
		if err := tx.QueryRowContext(ctx, `SELECT COALESCE((SELECT value FROM settings WHERE key='feature.weekly-start'),'true')='true'`).Scan(&enabled); err != nil {
			return err
		}
		if !enabled {
			return ErrUsageDiscarded
		}
	}
	r.weeklyCountdown.PingSent = true
	r.weeklyCountdown.RetryAt = nil
	if err := r.saveWeeklyCountdown(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// Keep retry scheduling separate from successful sends. For a definite
// rejection only the owner of the current lease can undo its reservation.
func (m *Manager) deferWeeklyPing(id string, job *usageJob) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return
	}
	defer tx.Rollback()
	r, err := m.lookupID(tx, id)
	if err != nil || job == nil && r.busy(time.Now()) || job != nil && !jobActive(ctx, tx, job) {
		return
	}
	if job != nil {
		r.weeklyCountdown.PingSent = job.record.weeklyCountdown.PingSent
	}
	retry := time.Now().UTC().Add(5 * time.Minute)
	r.weeklyCountdown.RetryAt = &retry
	if err := r.saveWeeklyCountdown(tx); err == nil {
		_ = tx.Commit()
	}
}

func (m *Manager) verifyWeeklyWindow(ctx context.Context, result *WeeklyWindowResult, route proxy.Route) {
	started := time.Now()
	updated, err := m.usageByID(ctx, result.Account.ID, usageOptions{pinnedRoute: &route, admit: func(_ *sql.Tx, r record) error {
		now := time.Now()
		if r.cooling(now) || r.familyHeld(r.PrimaryFamily(), now) || r.Live != nil && r.Live.RetryAt != nil && r.Live.RetryAt.After(now) {
			return ErrUsageDiscarded
		}
		return nil
	}})
	if err == nil {
		result.Account = updated
	}
	now := time.Now()
	if err != nil || !updated.freshQuota(now) || updated.Quota.ObservedAt.Before(started) || updated.Live.Health != "ready" {
		result.Reason = "ping sent, quota refresh failed"
		return
	}
	if w := weeklyBalance(updated.PrimaryFamily(), updated.Quota, now); w == nil || w.ResetAt == nil {
		result.Reason = "ping sent, weekly reset still unknown"
		return
	}
	result.Outcome = "started"
}
