package manager

import (
	"context"
	"database/sql"
	"errors"

	"zss.local/zai/internal/proxy"
)

// CheckProxy performs a safe first-hop reachability check and updates the
// endpoint's short quarantine window. It never sends a provider request.
func (m *Manager) CheckProxy(ctx context.Context, name string) (ProxyEndpoint, error) {
	if !profileName.MatchString(name) {
		return ProxyEndpoint{}, errInvalidProxyName
	}
	if m.db == nil {
		return ProxyEndpoint{}, ErrProfileUnavailable
	}
	tx, err := m.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return ProxyEndpoint{}, err
	}
	endpoint, err := readProxyEndpoint(ctx, tx, name)
	if err != nil {
		tx.Rollback()
		if errors.Is(err, sql.ErrNoRows) {
			return ProxyEndpoint{}, errUnknownProxy
		}
		return ProxyEndpoint{}, err
	}
	var config proxy.Config
	config, err = scanProxyConfig(tx.QueryRowContext(ctx, `SELECT id,url,ip,username,password,max_concurrent,revision
		FROM outbound_proxies WHERE name=?`, name))
	tx.Rollback()
	if err != nil {
		return endpoint, err
	}
	if !endpoint.Enabled {
		endpoint.Status = "disabled"
		endpoint.Available = false
		return endpoint, nil
	}
	probeErr := proxy.Probe(ctx, config)
	retry, err := m.setProxyCooldown(ctx, config, probeErr != nil)
	if err != nil {
		return endpoint, err
	}
	if probeErr != nil {
		endpoint.Available = false
		endpoint.Status = "cooldown"
		endpoint.RetryAt = retry
		return endpoint, probeErr
	}
	endpoint.Available = true
	endpoint.Status = "ready"
	endpoint.RetryAt = nil
	return endpoint, nil
}

// CheckProxies checks every saved endpoint without sending a provider
// request. Individual reachability failures are returned in the endpoint
// status so a dashboard can report the complete result in one pass.
func (m *Manager) CheckProxies(ctx context.Context) ([]ProxyEndpoint, error) {
	endpoints, err := m.ProxyEndpoints(ctx)
	if err != nil {
		return nil, err
	}
	checked := make([]ProxyEndpoint, 0, len(endpoints))
	for _, endpoint := range endpoints {
		result, checkErr := m.CheckProxy(ctx, endpoint.Name)
		if checkErr != nil && !errors.Is(checkErr, proxy.ErrProxyUnavailable) {
			return nil, checkErr
		}
		checked = append(checked, result)
	}
	return checked, nil
}
