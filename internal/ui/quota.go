package ui

import (
	"fmt"
	"time"

	"zss.local/zai/internal/manager"
)

// Show a single actionable notice for a large UTC discrepancy. A time-zone
// or daylight saving change does not affect the UTC offset measurement.
func QuotaClockWarning(profiles []manager.Profile) string {
	for _, p := range profiles {
		if !p.Enabled {
			continue
		}
		diff := time.Duration(p.QuotaOffsetSeconds) * time.Second
		if diff.Abs() < 2*time.Minute {
			continue
		}
		direction := "slow"
		if diff < 0 {
			direction = "fast"
		}
		minutes := int(diff.Abs().Round(time.Minute) / time.Minute)
		return fmt.Sprintf("Clock %dh%02dm %s. Resets use provider time.", minutes/60, minutes%60, direction)
	}
	return ""
}

// QuotaLabel is for display only. A partially used five-hour window can
// still be eligible for selection. Only a weekly zero means depleted.
func QuotaLabel(p manager.Profile, now time.Time) string {
	// The manager groups exhausted windows and uses cooldown for a hold.
	// Neither alone establishes which quota window is in effect.
	var fallback string
	switch p.Health {
	case "deferred":
		if p.Live == nil || !p.Live.NextCheckAt.After(now) {
			return "stale"
		}
		if p.Live.DeferredFor == "short_reset" {
			return "cooldown"
		}
		return "deferred"
	case "ready", "stale":
		fallback = p.Health
	case "depleted":
		fallback = "blocked"
	case "cooldown":
		fallback = "on hold"
		if CachedQuota(p) {
			return fallback
		}
	default:
		return ""
	}
	if p.Quota == nil || p.Provider != "codex" && p.Provider != "antigravity" {
		return fallback
	}
	var usedShort, emptyShort bool
	for _, w := range p.Quota.Windows {
		if w.Pool != p.PrimaryFamily() || w.RemainingPercent == nil {
			continue
		}
		if w.ResetAt != nil && !w.ResetAt.After(p.QuotaNow(now)) {
			continue
		}
		left := *w.RemainingPercent
		switch w.Window {
		case "weekly":
			if left == 0 {
				return "depleted"
			}
		case "short":
			usedShort = left >= 0 && left < 100
			emptyShort = left == 0
		}
	}
	// A known weekly zero is authoritative until reset. An old short
	// balance cannot hide a missed refresh.
	if p.Health == "stale" {
		return "stale"
	}
	// A provider can deny access without identifying the exhausted window.
	if p.Health != "cooldown" && (emptyShort || usedShort && p.Health != "depleted") {
		return "cooldown"
	}
	return fallback
}
