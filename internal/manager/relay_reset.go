package manager

import (
	"context"
	"database/sql"
	"time"

	"zss.local/zai/internal/manager/provider"
)

// A confirmed 429 may arrive after a reset or queue promotion, before the
// monitor checks the standby. Either event authorizes a check only. The
// original rejection and fresh observation must still pass relay selection.
type relayReset struct {
	rejected time.Time
	policy   SwitchPolicy
	profiles []string
}

func (s relayReset) current(target RelayBinding, r record, activation int64) bool {
	return target.accepts(r, activation, s.rejected) && r.relayWaiting(time.Now()) &&
		r.Relay.Health == RelayQuotaExhausted && r.Relay.CheckedAt.Equal(s.rejected)
}

func (m *Manager) relayStandbyDue(r record, policy SwitchPolicy, now time.Time) bool {
	if r.Active || !r.Enabled || r.busy(now) || r.cooling(now) || r.familyHeld(r.PrimaryFamily(), now) || !r.relayLoginValid(m.provider, now) {
		return false
	}
	// A succession of failures can consume both fresh standbys in one
	// monitor tick. Only recheck within the ordinary deferral window.
	if m.adaptiveRefresh(policy) && r.cachedStandby(policy, now) && now.Sub(r.Live.CheckedAt) <= distantRefreshInterval {
		return true
	}
	live, q := r.Live, r.Quota
	quotaNow := r.QuotaNow(now)
	if live == nil || q == nil || !live.CheckedAt.Equal(q.ObservedAt) ||
		!q.Selection.Exhausted || q.Selection.ValidUntil == nil || q.Selection.ValidUntil.After(quotaNow) ||
		live.RetryAt != nil && live.RetryAt.After(now) {
		return false
	}
	if live.Health != "ready" && !(live.Health == "stale" && !live.NextCheckAt.After(now)) {
		return false
	}
	adapter, ok := m.provider.(provider.Usage)
	if !ok {
		return false
	}
	// An empty weekly window can still block an elapsed short window.
	// Ask the adapter about the remaining windows independently of the
	// expired snapshot's overall allowance.
	var remaining UsageResult
	for _, w := range q.Windows {
		if w.ResetAt == nil || w.ResetAt.After(quotaNow) {
			remaining.Windows = append(remaining.Windows, w)
		}
	}
	return !adapter.SelectionQuota(remaining).Exhausted
}

func (m *Manager) refreshRelayStandbys(ctx context.Context, target RelayBinding, reset relayReset, confirmedUntil time.Time) {
	deadline := time.Now().Add(10 * time.Second)
	if !confirmedUntil.IsZero() && confirmedUntil.Before(deadline) {
		deadline = confirmedUntil
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()
	admit := func(tx *sql.Tx, r record) error {
		current, err := m.active(tx)
		if err != nil {
			return ErrUsageDiscarded
		}
		activation, err := m.relayActivation(tx)
		if err != nil || !reset.current(target, current, activation) || !m.relayActive() {
			return ErrUsageDiscarded
		}
		policy, err := m.readPolicy(tx)
		if err != nil || policy != reset.policy || !m.relayStandbyDue(r, policy, time.Now()) {
			return ErrUsageDiscarded
		}
		requireProxy, err := m.retryNeedsProxy(ctx, tx, target, policy)
		if err != nil {
			return err
		}
		usable, err := m.proxyStandbyEligible(ctx, tx, r.ID, true, requireProxy)
		if err != nil || !usable {
			return ErrUsageDiscarded
		}
		return nil
	}
	for _, id := range reset.profiles {
		// Each check claims its own short lease. Auto-refresh can be
		// disabled by another client while an earlier check is in flight.
		if features, err := m.Features(ctx); err != nil || !features.AutoRefresh {
			break
		}
		p, err := m.usageByID(ctx, id, usageOptions{admit: admit})
		if err == nil && (record{Profile: p}).eligibleForSelection(reset.policy, time.Now()) {
			break
		}
	}
}
