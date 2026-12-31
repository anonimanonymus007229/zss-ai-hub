package manager

import (
	"context"
	"time"

	"zss.local/zai/internal/platform/uptime"
	"zss.local/zai/internal/proxy"
)

const proxyFailureCooldown = 30 * time.Second

// Capture one reading for the entire snapshot, including both sides of a
// dynamic assignment. Wall time is used for display and legacy rows only.
type proxyClock struct {
	wallMS   int64
	bootID   string
	uptimeMS int64
	version  int
}

func proxyClockAt(now time.Time, version int) proxyClock {
	id, ms := uptime.Now()
	return proxyClock{wallMS: now.UnixMilli(), bootID: id, uptimeMS: ms, version: version}
}

func proxyNow() proxyClock {
	return proxyClockAt(time.Now(), len(migrations))
}

// A preview may open a pre-upgrade catalog. Read its version in the same
// transaction as its proxy data.
func readProxyClock(ctx context.Context, q rowQuerier, now time.Time) (proxyClock, error) {
	var version int
	if err := q.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil {
		return proxyClock{}, err
	}
	return proxyClockAt(now, version), nil
}

// A different boot ends the short backoff. The next operation still has to
// use the assigned proxy. Without a boot reading, an absolute deadline more
// than one full delay ahead is impossible and must not block that operation.
// Keep the timer lookup inside the expression so a fixed assignment uses
// the proxy ID index without materializing the entire pool.
const timedProxies = `
proxy_clock(wall_ms,boot_id,uptime_ms,limit_ms) AS (VALUES(?,?,?,?)),
timed_proxies AS NOT MATERIALIZED (
	SELECT p.*, CASE WHEN p.retry_at=0 THEN 0 ELSE (
		SELECT CASE
			WHEN c.proxy_id IS NULL OR t.boot_id='' THEN
				CASE WHEN p.retry_at BETWEEN t.wall_ms+1 AND t.wall_ms+t.limit_ms
					THEN p.retry_at-t.wall_ms ELSE 0 END
			WHEN c.boot_id=t.boot_id AND c.started_ms<=t.uptime_ms
				THEN max(0,min(c.duration_ms,t.limit_ms)-(t.uptime_ms-c.started_ms))
			ELSE 0 END
		FROM proxy_clock t LEFT JOIN proxy_cooldowns c ON c.proxy_id=p.id
	) END AS remaining_ms FROM outbound_proxies p
) `

func (t proxyClock) query(query string, args ...any) (string, []any) {
	prefix := "WITH "
	if t.version < proxyCooldownVersion {
		// Read-only previews must also work before the next catalog upgrade.
		prefix += "proxy_cooldowns(proxy_id,boot_id,started_ms,duration_ms) AS (SELECT NULL,NULL,NULL,NULL WHERE 0),"
	}
	return prefix + timedProxies + query, append([]any{t.wallMS, t.bootID, t.uptimeMS, proxyFailureCooldown.Milliseconds()}, args...)
}

// The catalog takes the writer lock on BeginTx. Sample time after acquiring
// it so two concurrent failures cannot restore an earlier deadline.
func (m *Manager) setProxyCooldown(ctx context.Context, config proxy.Config, failed bool) (*time.Time, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := proxyNow()
	var retryAt int64
	var retry *time.Time
	if failed {
		retryAt = now.wallMS + proxyFailureCooldown.Milliseconds()
		at := time.UnixMilli(retryAt).UTC()
		retry = &at
	}
	result, err := tx.ExecContext(ctx, "UPDATE outbound_proxies SET retry_at=? WHERE id=? AND revision=?", retryAt, config.ID, config.Revision)
	if err != nil {
		return nil, err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return nil, err
	}
	if changed == 0 {
		return nil, ErrProxyConflict
	}
	if failed && now.bootID != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO proxy_cooldowns(proxy_id,boot_id,started_ms,duration_ms)
			VALUES(?,?,?,?)`, config.ID, now.bootID, now.uptimeMS, proxyFailureCooldown.Milliseconds()); err != nil {
			return nil, err
		}
	}
	return retry, tx.Commit()
}
