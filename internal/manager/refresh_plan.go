package manager

import "time"

const (
	nearStandbys           = 2
	distantRefreshInterval = 2 * time.Hour
)

// A single projected queue is meaningful only for automatic switching
// on a provider's ordinary pool. Other family routes keep their cadence.
func (m *Manager) adaptiveRefresh(policy SwitchPolicy) bool {
	families := quotaFamilies(m.provider)
	return families.AdaptiveStandbyRefresh && policy.Mode == "auto" && !policy.QuotaPaused &&
		(policy.Pools == "" || policy.Pools == families.Primary)
}

// A forecast is advisory. In particular, a stale high-balance profile can
// become due immediately on promotion but cannot become the next selection.
type refreshPlan struct {
	position int
	until    time.Time
	reason   string
}

func (s *profileSnapshot) planRefreshes(forecast map[string]bool) {
	s.plans = make(map[string]refreshPlan, len(forecast))
	position := 0
	for i := range standbyOrder(s.records, s.current.Name, s.policy.Strategy, func(r record) (SelectionQuota, bool) {
		if !forecast[r.ID] {
			return SelectionQuota{}, false
		}
		return r.standbyBalance(s.policy), true
	}) {
		r := s.records[i]
		position++
		plan := refreshPlan{position: position}
		if position > nearStandbys && r.canDeferCheck(s.now) {
			plan.deferCheck(r, s.now, r.Live.CheckedAt.Add(distantRefreshInterval), "standby")
		}
		s.plans[r.ID] = plan
	}
	for _, r := range s.records {
		if !r.canDeferCheck(s.now) || !r.Quota.Selection.Exhausted || *r.Quota.Selection.Remaining != 0 ||
			*r.Quota.Selection.WeeklyRemaining <= 0 {
			continue
		}
		var plan refreshPlan
		plan.deferCheck(r, s.now, r.localReset(*r.Quota.Selection.ResetAt), "short_reset")
		s.plans[r.ID] = plan
	}
}

func (r record) cachedStandby(policy SwitchPolicy, now time.Time) bool {
	return r.canDeferCheck(now) && !r.Live.NextCheckAt.After(now) &&
		!r.Quota.Selection.Exhausted && r.selectionBalanceAllowed(policy, now)
}

// Only an ordinary successful observation may be spaced out. Preserve
// explicit intervals, accelerated rechecks, resets, and weekly verification.
func (r record) canDeferCheck(now time.Time) bool {
	if r.Active || !r.Enabled || r.RemovedAt != nil || r.Status != "saved" ||
		r.cooling(now) || r.busy(now) || r.familyHeld(r.PrimaryFamily(), now) ||
		r.RefreshInterval() != DefaultRefreshInterval || r.ExpiresAt != nil && !r.ExpiresAt.After(now) {
		return false
	}
	live, q := r.Live, r.Quota
	if live == nil || live.Health != "ready" || live.HTTPStatus >= 300 || live.ConsecutiveFailures != 0 ||
		live.RetryAt != nil || live.CheckedAt.IsZero() || live.CheckedAt.After(now) ||
		!live.NextCheckAt.Equal(live.CheckedAt.Add(DefaultRefreshInterval)) ||
		q == nil || !q.ObservedAt.Equal(live.CheckedAt) || q.Selection.Incomplete ||
		r.weeklyCountdown.AwaitingConfirmation {
		return false
	}
	now = r.QuotaNow(now)
	b := q.Selection
	if b.Remaining == nil || b.WeeklyRemaining == nil || b.ResetAt == nil || !b.ResetAt.After(now) ||
		b.WeeklyResetAt == nil || !b.WeeklyResetAt.After(now) || b.ValidUntil != nil && !b.ValidUntil.After(now) {
		return false
	}
	if !hasRefreshWindows(q.Windows, r.PrimaryFamily(), now) {
		return false
	}
	// A confirmed date from an earlier week cannot establish that the
	// current full window is counting down.
	state := r.weeklyCountdown
	return !fullCodexQuota(q) || state.Anchored && state.ResetAt != nil && state.ResetAt.After(now) &&
		state.ResetAt.Sub(*b.WeeklyResetAt).Abs() <= weeklyResetTolerance
}

// Check the provider readings as well as the saved ranking. An incomplete
// snapshot must stay on the normal schedule until both windows are known.
func hasRefreshWindows(windows []QuotaWindow, family string, now time.Time) bool {
	var short, weekly bool
	for _, w := range windows {
		if w.Pool != family || w.Window != "short" && w.Window != "weekly" {
			continue
		}
		if w.RemainingPercent == nil || w.ResetAt == nil || !w.ResetAt.After(now) {
			return false
		}
		short = short || w.Window == "short"
		weekly = weekly || w.Window == "weekly"
	}
	return short && weekly
}

func (p *refreshPlan) deferCheck(r record, now, until time.Time, reason string) {
	// A provider-wide reset signal cancels the delay, not the forecast.
	if r.weeklyHint.After(r.Live.CheckedAt) && !r.weeklyHint.After(now) {
		return
	}
	if r.ExpiresAt != nil && r.ExpiresAt.Before(until) {
		until = *r.ExpiresAt
	}
	for _, limit := range []*time.Time{r.Quota.Selection.ValidUntil, r.Quota.Selection.ResetAt, r.Quota.Selection.WeeklyResetAt} {
		if limit != nil && r.localReset(*limit).Before(until) {
			until = r.localReset(*limit)
		}
	}
	if until.After(r.Live.NextCheckAt) {
		p.until, p.reason = until, reason
	}
}

func (p refreshPlan) nextCheck(r record, now time.Time) time.Time {
	if !p.until.IsZero() {
		return p.until
	}
	return r.scheduledCheckAt(now)
}
