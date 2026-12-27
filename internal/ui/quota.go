package ui

import (
	"time"

	"zss.local/zai/internal/manager"
)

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
		if w.ResetAt != nil && !w.ResetAt.After(now) {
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
