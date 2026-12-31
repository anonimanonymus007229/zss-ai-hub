package manager

import (
	"context"
	"crypto/hmac"
	"database/sql"
	"time"

	"zss.local/zai/internal/manager/provider"
)

// ProbeRelayQuota checks an ambiguous pre-stream 429 using the exact grant
// that sent the request. A confirmed rejection can be recorded even when
// there is no eligible replacement.
func (m *Manager) ProbeRelayQuota(ctx context.Context, target RelayBinding, started time.Time, retry *time.Time) (RelayGrant, bool) {
	if !target.AllowsQuotaRetry() || !target.validRequestStart(started) {
		return RelayGrant{}, false
	}
	until := m.confirmRelayQuota(ctx, &target, started)
	if until.IsZero() {
		return RelayGrant{}, false
	}
	replacement, confirmed, err := m.selectRelayRetry(ctx, target, started, retry, until)
	if err != nil {
		return RelayGrant{}, confirmed
	}
	grant, err := m.relayGrant(ctx, replacement)
	if err != nil {
		return RelayGrant{}, confirmed
	}
	return grant, confirmed
}

func (m *Manager) confirmRelayQuota(ctx context.Context, target *RelayBinding, started time.Time) time.Time {
	adapter, ok := m.provider.(provider.Usage)
	if !ok {
		return time.Time{}
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	job, err := m.claimUsage(ctx, "", target.ID, func(tx *sql.Tx, r record) error {
		activation, err := m.relayActivation(tx)
		now := time.Now()
		if err != nil || !target.accepts(r, activation, started) || !m.relayQuotaAllowed(tx) ||
			!m.relayActive() || !r.relayLoginValid(m.provider, now) || r.cooling(now) || r.familyHeld(r.PrimaryFamily(), now) ||
			!r.weeklyDepletedUntil(now).IsZero() {
			return ErrUsageDiscarded
		}
		if target.egress.ProfileID != "" {
			if current, err := m.proxyRouteCurrent(ctx, tx, target.egress); err != nil || !current {
				return ErrUsageDiscarded
			}
		}
		return nil
	})
	if err != nil {
		return time.Time{}
	}
	defer m.db.Exec("DELETE FROM usage_jobs WHERE profile_id=? AND job_id=?", target.ID, job.token)
	if job.raw == nil || !hmac.Equal(job.record.digest, target.digest) {
		return time.Time{}
	}

	// Keep this observation local to the rejected request. Normal usage
	// checks can renew or reschedule accounts. A probe only reads quota.
	var result UsageResult
	ctx = provider.WithQuotaOffset(ctx, job.record.quotaOffset())
	if target.egress.Proxy != nil {
		result, err = m.routedUsage(ctx, job.raw, target.egress)
	} else {
		result, err = adapter.CheckUsage(ctx, job.raw)
	}
	if err != nil || ctx.Err() != nil || result.Health != "ready" || !jobActive(ctx, m.db, job) {
		return time.Time{}
	}
	quota := adapter.SelectionQuota(result)
	if !quota.Exhausted {
		return time.Time{}
	}
	now := time.Now()
	if !result.ServerTime.IsZero() {
		job.record.QuotaOffsetSeconds = quotaOffset(result.ServerNow(), now)
	}
	until := now.Add(20 * time.Second)
	if quota.ValidUntil != nil && job.record.localReset(*quota.ValidUntil).Before(until) {
		until = job.record.localReset(*quota.ValidUntil)
	}
	if !until.After(now) {
		return time.Time{}
	}
	target.limitReason, target.limitResetAt = exhaustedWindow(quotaFamilies(m.provider).Primary, result.Windows, job.record.QuotaNow(now))
	return until
}
