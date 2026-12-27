//go:build linux || darwin

package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"zss.local/zai/internal/manager/provider"
	"zss.local/zai/internal/proxy"
)

// StartWeeklyWindowRouted uses the same verified workspace and transport as
// routed Codex traffic. The native exec client cannot enforce this route.
func (a Adapter) StartWeeklyWindowRouted(ctx context.Context, home string, raw []byte, installationID string, authorize func() error, transport http.RoundTripper) error {
	if transport == nil || authorize == nil {
		return proxy.ErrInvalidRoute
	}
	login, err := renewalLogin(raw)
	if err != nil || login.expiry == nil || !login.expiry.After(time.Now()) {
		return errWeeklyWindowStart
	}
	version, err := a.Version(ctx)
	if err != nil {
		return errWeeklyWindowStart
	}
	grant, err := a.RoutedRelayCredential(ctx, home, raw, transport)
	if err != nil {
		return weeklyTransportError(err)
	}
	model, err := weeklyPingModel(ctx, grant, version, transport)
	if err != nil {
		return err
	}
	// No conversation ID, history, tools or workspace content.
	body := map[string]any{
		"model": model, "instructions": "Reply with exactly PING. Do not use tools.",
		"input": []any{map[string]any{"type": "message", "role": "user",
			"content": []any{map[string]string{"type": "input_text", "text": "ping"}}}},
		"tools": []any{},
	}
	if installationID != "" {
		grant.InstallationID = installationID
		body["client_metadata"] = map[string]string{"x-codex-installation-id": installationID}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return errWeeklyWindowStart
	}
	req, err := a.RelayRequest(ctx, grant, "/v1/responses", payload, http.Header{"User-Agent": {"zai"}, "Version": {version}})
	if err != nil || ctx.Err() != nil || !login.expiry.After(time.Now()) {
		return errWeeklyWindowStart
	}
	if err := authorize(); err != nil {
		_ = req.Body.Close()
		return err
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return weeklyTransportError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusRequestTimeout {
		return provider.ErrWeeklyPingRejected
	}
	if resp.StatusCode != http.StatusOK || !weeklyPingCompleted(resp.Body) {
		return errWeeklyWindowStart
	}
	return nil
}

// Never expose provider bodies, bearer tokens or proxy URLs to the manager.
func weeklyTransportError(err error) error {
	for _, cause := range []error{proxy.ErrProxyBusy, proxy.ErrProxyUnavailable, proxy.ErrInvalidConfig, proxy.ErrInvalidRoute, proxy.ErrUpstreamUnavailable} {
		if errors.Is(err, cause) {
			return cause
		}
	}
	return errWeeklyWindowStart
}

// Use the default visible model offered to this account and installed client.
// Close the discovery response before requesting another proxy slot.
func weeklyPingModel(ctx context.Context, grant provider.RelayCredential, version string, transport http.RoundTripper) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	endpoint := strings.TrimSuffix(grant.Origin, "/") + "/backend-api/codex/models?client_version=" + url.QueryEscape(version)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", errModelList
	}
	setWHAMHeaders(req, grant.AccessToken, grant.WorkspaceID)
	if grant.Override != "NO_CONSTRAINT" {
		req.Header.Set("X-OpenAI-Account-Routing-Override", grant.Override)
	}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		return "", weeklyTransportError(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", errModelList
	}
	const limit = 4 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var catalog struct {
		Models []struct {
			Slug, Visibility string
			Priority         int
		}
	}
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &catalog) != nil {
		return "", errModelList
	}
	var model string
	var priority int
	for _, item := range catalog.Models {
		if item.Visibility == "list" && modelID.MatchString(item.Slug) && (model == "" || item.Priority < priority) {
			model, priority = item.Slug, item.Priority
		}
	}
	if model == "" {
		return "", errModelList
	}
	return model, nil
}

// A 200 alone can still be an error stream or a truncated turn.
func weeklyPingCompleted(body io.Reader) bool {
	scanner := bufio.NewScanner(io.LimitReader(body, 1<<20))
	scanner.Buffer(nil, 256<<10)
	for scanner.Scan() {
		data, ok := bytes.CutPrefix(scanner.Bytes(), []byte("data:"))
		if !ok {
			continue
		}
		var event struct {
			Type     string
			Response struct{ Status string }
		}
		if json.Unmarshal(data, &event) != nil {
			return false
		}
		switch event.Type {
		case "response.completed":
			return event.Response.Status == "completed"
		case "response.failed", "response.incomplete", "error":
			return false
		}
	}
	return false
}
