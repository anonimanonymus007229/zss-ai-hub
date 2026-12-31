package manager

import "database/sql"

const proxyCooldownVersion = 17

// Keep retry_at for older relay processes. Any replacement of that deadline
// invalidates its elapsed timer, including a successful check or proxy edit.
const schemaV17 = `
CREATE TABLE IF NOT EXISTS proxy_cooldowns (
	proxy_id TEXT PRIMARY KEY NOT NULL REFERENCES outbound_proxies(id) ON DELETE CASCADE,
	boot_id TEXT NOT NULL,
	started_ms INTEGER NOT NULL CHECK (started_ms >= 0),
	duration_ms INTEGER NOT NULL CHECK (duration_ms >= 0)
);
CREATE TRIGGER IF NOT EXISTS reset_proxy_cooldown AFTER UPDATE OF retry_at ON outbound_proxies
BEGIN
	DELETE FROM proxy_cooldowns WHERE proxy_id=NEW.id;
END;
`

// Old timestamps have no boot ID. Carry over only a plausible remainder,
// recording expired timers as zero so winding the clock back cannot revive
// them. Clear impossible future timestamps for any still-running old relay.
func migrateProxyCooldowns(tx *sql.Tx, now proxyClock) error {
	if _, err := tx.Exec("UPDATE outbound_proxies SET retry_at=0 WHERE retry_at>?",
		now.wallMS+proxyFailureCooldown.Milliseconds()); err != nil || now.bootID == "" {
		return err
	}
	_, err := tx.Exec(`INSERT INTO proxy_cooldowns(proxy_id,boot_id,started_ms,duration_ms)
		SELECT id,?,?,max(0,retry_at-?) FROM outbound_proxies WHERE retry_at>0
		ON CONFLICT(proxy_id) DO NOTHING`, now.bootID, now.uptimeMS, now.wallMS)
	return err
}
