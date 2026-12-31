package desktop

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
)

// Provider paths are installation settings. They do not depend on the
// selected profile and are only editable in the native desktop client.
type nativeTool struct {
	Path, Runtime, Method, Version string
}

type providerPaths map[string]nativeTool

func (t nativeTool) description() string {
	if t.Path == "" {
		return "Not found · choose an executable"
	}
	return t.Version + " · " + t.Method
}

func (a accountRequest) providerArguments() []string {
	if a.id != "" || a.name != "" || a.shared {
		return nil
	}
	if a.method == "auto" {
		return []string{"providers", a.provider, "--auto"}
	}
	if a.method != "manual" || !filepath.IsAbs(a.path) || strings.ContainsAny(a.path, "\x00\r\n") {
		return nil
	}
	return []string{"providers", a.provider, "--path", a.path}
}

func (u *dashboardUpdate) providerResult(raw []byte, a accountRequest) {
	var result struct {
		Paths providerPaths `json:"provider_paths"`
	}
	if json.Unmarshal(raw, &result) == nil {
		t := result.Paths[a.provider]
		if filepath.IsAbs(t.Path) && t.Version != "" && (a.method != "manual" || t.Path == filepath.Clean(a.path)) {
			u.paths = result.Paths
			u.saved = true
			return
		}
	}
	u.err = errors.New("Could not confirm the provider path. Reopen Providers to check it.")
}
