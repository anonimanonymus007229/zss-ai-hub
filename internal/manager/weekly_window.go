package manager

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"zss.local/zai/internal/manager/provider"
)

// WeeklyWindowResult only exposes safe, user-facing failure reasons.
type WeeklyWindowResult struct {
	Account Profile `json:"account"`
	Outcome string  `json:"outcome"` // started, unverified, skipped, failed
	Stage   string  `json:"stage,omitempty"`
	Reason  string  `json:"reason,omitempty"`
}

type WeeklyWindowReport struct {
	Results []WeeklyWindowResult `json:"results"`
}

// Keep the original event identifier for existing catalogs and reports.
// There is a single ping, triggered by a moving weekly reset date.
const weeklyPingStage = "defensive"

// Allow for server rounding and the latency of a quota request.
const weeklyResetTolerance = 2 * time.Minute

func (r record) weeklyStartDue(now time.Time) bool {
	state := r.weeklyCountdown
	quotaNow := r.QuotaNow(now)
	if r.Provider != "codex" || !r.Enabled || r.RemovedAt != nil || len(r.identity) == 0 ||
		state.Refreshes < 2 || state.Anchored || state.PingSent || state.ResetAt == nil || !state.ResetAt.After(quotaNow) ||
		state.RetryAt != nil && state.RetryAt.After(now) || r.Live == nil || r.Live.RetryAt != nil && r.Live.RetryAt.After(now) ||
		r.familyHeld(r.PrimaryFamily(), now) || r.health(now) != "ready" || !fullCodexQuota(r.Quota) {
		return false
	}
	reset := codexWeeklyReset(r.Quota)
	return reset != nil && reset.After(quotaNow)
}

func fullCodexQuota(q *Quota) bool {
	if q == nil {
		return false
	}
	short, weekly := false, false
	for _, w := range q.Windows {
		if w.Pool != "codex" || w.Window != "short" && w.Window != "weekly" {
			continue
		}
		if w.RemainingPercent == nil || *w.RemainingPercent != 100 {
			return false
		}
		switch w.Window {
		case "short":
			short = true
		case "weekly":
			weekly = true
		}
	}
	return short && weekly
}

func codexWeeklyReset(q *Quota) *time.Time {
	if q == nil {
		return nil
	}
	for i := range q.Windows {
		w := &q.Windows[i]
		if w.Pool == "codex" && w.Window == "weekly" && w.ResetAt != nil && !w.ResetAt.IsZero() {
			return w.ResetAt
		}
	}
	return nil
}

func (r *record) updateWeeklyCountdown(tx *sql.Tx, previous *Quota, now time.Time, afterPing bool) error {
	// A ping can reduce the balance. Keep tracking its timestamp even if
	// the next quota observation no longer shows two full windows.
	state := r.weeklyCountdown
	if r.Provider != "codex" || r.Quota == nil || !r.Quota.ObservedAt.Equal(now) ||
		!afterPing && !state.AwaitingConfirmation && !fullCodexQuota(r.Quota) {
		return nil
	}
	reset := codexWeeklyReset(r.Quota)
	quotaNow := r.QuotaNow(now)
	if reset == nil || !reset.After(quotaNow) {
		// A missing date provides no evidence of drift. Retain any ping
		// reservation until the next usable observation.
		return nil
	}
	outcome, reason := "observed", "initial full quota"
	// A provider-wide reset can replenish the weekly balance before the old
	// date. The first full observation starts a fresh comparison even when
	// the preceding cycle was already pinged. A five-hour refill alone cannot.
	before := r.weeklyBalance(previous, now)
	replenished := before != nil && *before.RemainingPercent < 100 && fullCodexQuota(r.Quota) &&
		before.ResetAt != nil && reset.Sub(*before.ResetAt) > weeklyResetTolerance
	if afterPing || replenished || state.ResetAt == nil || !state.ResetAt.After(quotaNow) ||
		!state.PingSent && (!fullCodexQuota(previous) || codexWeeklyReset(previous) == nil) {
		// A single seven-day timestamp is only a baseline. Compare a later
		// reading with this one, not with the moving date before the ping.
		state = weeklyCountdownState{Refreshes: 1, PingSent: afterPing, AwaitingConfirmation: afterPing}
		if afterPing {
			reason = "post-ping reset timestamp"
		}
	} else {
		elapsed := quotaNow.Sub(state.ObservedAt)
		if elapsed <= 0 {
			return nil
		}
		// Allow for rounding and network latency without hiding movement
		// on profiles configured for one-minute refresh intervals.
		tolerance := min(weeklyResetTolerance, elapsed/3)
		spanChange := reset.Sub(quotaNow) - time.Duration(state.SpanSeconds)*time.Second
		anchored := (spanChange + elapsed).Abs() <= tolerance
		// An extra usage read may confirm an existing countdown early.
		// Only separate full observations can make a ping due.
		if !(state.AwaitingConfirmation && elapsed > weeklyResetTolerance && anchored) &&
			(elapsed < r.RefreshInterval() || !fullCodexQuota(previous) || !fullCodexQuota(r.Quota)) {
			return nil
		}
		state.AwaitingConfirmation = false
		state.Refreshes++
		switch {
		case anchored:
			state.Anchored = true
			outcome, reason = "verified", "reset timestamp is counting down"
		case state.Anchored || spanChange.Abs() > tolerance:
			// An early reset or a corrected date is a new baseline. Only
			// a second reading with the same remaining span shows drift.
			state = weeklyCountdownState{Refreshes: 1, PingSent: state.PingSent && !state.Anchored}
			reason = "weekly reset date changed"
		default:
			outcome, reason = "unanchored", "reset timestamp moves with the observation"
		}
	}
	state.ObservedAt, state.ResetAt = quotaNow, reset
	state.SpanSeconds = int64(reset.Sub(quotaNow) / time.Second)
	r.weeklyCountdown = state
	if err := r.saveWeeklyCountdown(tx); err != nil {
		return err
	}
	_, err := tx.Exec(`INSERT INTO weekly_window_events(provider,profile_id,stage,outcome,observed_at,reset_at,reason)
		VALUES(?,?,?,?,?,?,?)`, r.Provider, r.ID, "observation", outcome, now, reset, reason)
	return err
}

func (r record) saveWeeklyCountdown(tx *sql.Tx) error {
	data, err := json.Marshal(r.weeklyCountdown)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO settings(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, r.Provider+".weekly_countdown."+r.ID, string(data))
	return err
}

func (m *Manager) recordWeeklyWindowEvent(profileID, outcome string, resetAt *time.Time, reason string) {
	if outcome != "started" && outcome != "unverified" && outcome != "failed" && outcome != "skipped" {
		return
	}
	_, _ = m.db.Exec(`INSERT INTO weekly_window_events(provider,profile_id,stage,outcome,observed_at,reset_at,reason)
		VALUES(?,?,?,?,?,?,?)`, m.provider.ID(), profileID, weeklyPingStage, outcome, time.Now().UTC(), resetAt, reason)
}

// StartWeeklyWindows explicitly starts all eligible idle Codex profiles. It
// never changes the active profile or evaluates automatic switching.
func (m *Manager) StartWeeklyWindows(ctx context.Context) (WeeklyWindowReport, error) {
	return m.startWeeklyWindows(ctx, false)
}

func (m *Manager) monitorWeeklyStart(ctx context.Context) (bool, error) {
	if _, supported := m.provider.(provider.WeeklyWindowStarter); !supported {
		return false, nil
	}
	features, err := m.Features(ctx)
	if err != nil || !features.WeeklyStart {
		return false, err
	}
	report, err := m.startWeeklyWindows(ctx, true)
	var firstFailure error
	var ran bool
	for _, result := range report.Results {
		switch result.Outcome {
		case "started":
			ran = true
		case "failed", "unverified":
			ran = true
			if result.Account.Live != nil && result.Account.Live.ConsecutiveFailures > 0 {
				if firstFailure == nil {
					firstFailure = ErrUsageUnhealthy
				}
				continue
			}
			if firstFailure == nil {
				firstFailure = errors.New("weekly window " + result.Reason)
			}
		}
	}
	if err != nil {
		return ran, err
	}
	return ran, firstFailure
}

func (m *Manager) startWeeklyWindows(ctx context.Context, automatic bool) (WeeklyWindowReport, error) {
	starter, ok := m.provider.(provider.WeeklyWindowStarter)
	if !ok {
		return WeeklyWindowReport{}, errors.New("starting an idle weekly window is unsupported on this platform")
	}
	records, err := m.records(m.db, false)
	if err != nil {
		return WeeklyWindowReport{}, err
	}
	report := WeeklyWindowReport{Results: make([]WeeklyWindowResult, 0)}
	for _, candidate := range records {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if now := time.Now(); candidate.busy(now) || !candidate.weeklyStartDue(now) {
			continue
		}
		result, route := m.pingWeeklyWindow(ctx, starter, candidate, automatic)
		if result.Outcome == "unverified" {
			// The ping has released its lease. Verification claims its own
			// lease and may use a newly rotated login for the same account.
			m.verifyWeeklyWindow(ctx, &result, route)
		}
		resetAt := candidate.weeklyCountdown.ResetAt
		if result.Account.Quota != nil {
			if window := result.Account.weeklyBalance(result.Account.Quota, time.Now()); window != nil {
				resetAt = window.ResetAt
			}
		}
		m.recordWeeklyWindowEvent(candidate.ID, result.Outcome, resetAt, result.Reason)
		report.Results = append(report.Results, result)
	}
	return report, ctx.Err()
}
