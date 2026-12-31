package manager

import (
	"database/sql"
	"encoding/json"
	"time"

	"zss.local/zai/internal/platform/uptime"
)

// A UTC sample is shared by a provider's profiles. Boot-relative elapsed
// time keeps it usable across manager restarts and wall-clock corrections.
// No host identifiers or boot metadata are exposed by the dashboard.
type quotaClock struct {
	UTC      time.Time `json:"utc"`
	BootID   string    `json:"boot_id"`
	UptimeMS int64     `json:"uptime_ms"`
}

func quotaOffset(server, local time.Time) int64 {
	if server.IsZero() {
		return 0
	}
	diff := server.Sub(local)
	// HTTP Date has second precision and arrives after network transit.
	if diff.Abs() < 5*time.Second {
		return 0
	}
	return int64(diff.Round(time.Second) / time.Second)
}

func (c quotaClock) offset(now time.Time, boot string, ms int64) int64 {
	if c.UTC.IsZero() || boot == "" || c.BootID != boot || c.UptimeMS < 0 || ms < c.UptimeMS {
		return 0
	}
	return quotaOffset(c.UTC.Add(time.Duration(ms-c.UptimeMS)*time.Millisecond), now)
}

func savedQuotaOffset(data string) int64 {
	var c quotaClock
	if data == "" || json.Unmarshal([]byte(data), &c) != nil {
		return 0
	}
	boot, ms := uptime.Now()
	return c.offset(time.Now(), boot, ms)
}

func (r *record) observeQuotaClock(tx *sql.Tx, result UsageResult, now time.Time) error {
	if result.ServerTime.IsZero() || result.HTTPStatus != 200 || result.Health != "ready" {
		return nil
	}
	server := result.ServerNow()
	r.QuotaOffsetSeconds = quotaOffset(server, now)
	boot, ms := uptime.Now()
	if boot == "" {
		return nil
	}
	data, err := json.Marshal(quotaClock{UTC: server.UTC(), BootID: boot, UptimeMS: ms})
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO settings(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, r.Provider+".quota_clock", string(data))
	return err
}

func (p Profile) quotaOffset() time.Duration {
	return time.Duration(p.QuotaOffsetSeconds) * time.Second
}

// QuotaNow is for comparing provider reset dates only. Check times, job
// leases and local holds continue to use the manager's own timeline.
func (p Profile) QuotaNow(now time.Time) time.Time {
	return now.Add(p.quotaOffset())
}

// localReset converts an absolute provider date to a local scheduler
// deadline. Keep the original timestamp intact for history and display.
func (p Profile) localReset(reset time.Time) time.Time {
	return reset.Add(-p.quotaOffset())
}
