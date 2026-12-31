// Package executable resolves provider CLIs independently of account homes.
// It never runs a shell startup script or changes the manager's environment.
package executable

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"unicode"

	"zss.local/zai/internal/manager/catalogfile"
)

const (
	Codex = "codex"
	AGY   = "antigravity"
)

type Tool struct {
	Path    string `json:"path"`
	Runtime string `json:"runtime,omitempty"`
	Version string `json:"version"`
	Method  string `json:"method"`
}

func Key(id string) string { return "provider.cli." + id }

func name(id string) string {
	n := id
	if id == AGY {
		n = "agy"
	}
	if runtime.GOOS == "windows" {
		n += ".exe"
	}
	return n
}

func regular(path string) bool {
	if !filepath.IsAbs(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0111 == 0 {
		return false
	}
	if self, err := os.Executable(); err == nil {
		if current, err := os.Stat(self); err == nil && os.SameFile(current, info) {
			return false
		}
	}
	return true
}

func (t Tool) available(id string) bool {
	base := filepath.Base(t.Path)
	if !strings.EqualFold(base, name(id)) && !(id == Codex && runtime.GOOS != "windows" && base == "codex.js") {
		return false
	}
	if !regular(t.Path) {
		return false
	}
	if t.Runtime != "" && (id != Codex || runtime.GOOS == "windows" || filepath.Base(t.Runtime) != "node" || !regular(t.Runtime)) {
		return false
	}
	return true
}

// Saved paths are re-read on launch, including by an already running monitor.
// The ordinary PATH lookup remains available before the first dashboard run.
func Saved(id string) (Tool, bool) {
	raw, err := catalogfile.Setting(context.Background(), Key(id))
	var t Tool
	if err != nil || raw == "" || json.Unmarshal([]byte(raw), &t) != nil || !t.available(id) {
		return Tool{}, false
	}
	return t, true
}

func (t Tool) Command(ctx context.Context, args ...string) *exec.Cmd {
	if t.Runtime != "" {
		return exec.CommandContext(ctx, t.Runtime, append([]string{t.Path}, args...)...)
	}
	return exec.CommandContext(ctx, t.Path, args...)
}

func (t Tool) npmLauncher() bool {
	if runtime.GOOS == "windows" {
		return false
	}
	f, err := os.Open(t.Path)
	if err != nil {
		return false
	}
	defer f.Close()
	var b [128]byte
	n, _ := f.Read(b[:])
	line, _, _ := strings.Cut(string(b[:n]), "\n")
	return strings.TrimSpace(line) == "#!/usr/bin/env node" || strings.HasSuffix(t.Path, "/codex.js")
}

// npm normally places the launcher beside node. macOS file pickers may
// resolve the symlink to <prefix>/lib/node_modules/@openai/codex/bin/codex.js.
func nodeFor(path string) string {
	candidates := []string{filepath.Join(filepath.Dir(path), "node")}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		if prefix, ok := strings.CutSuffix(resolved, "/lib/node_modules/@openai/codex/bin/codex.js"); ok {
			candidates = append(candidates, filepath.Join(prefix, "bin", "node"))
		}
	}
	if node, err := exec.LookPath("node"); err == nil {
		candidates = append(candidates, node)
	}
	if runtime.GOOS == "darwin" {
		candidates = append(candidates, "/opt/homebrew/bin/node", "/usr/local/bin/node")
	}
	for _, node := range candidates {
		if regular(node) {
			return node
		}
	}
	return ""
}

func Candidates(id string) []Tool {
	var all []Tool
	if path, err := exec.LookPath(name(id)); err == nil && filepath.IsAbs(path) {
		all = append(all, Tool{Path: path, Method: "PATH"})
	}
	return append(all, extraCandidates(id)...)
}

var ErrUnavailable = errors.New("no working provider CLI found")
var ErrInvalid = errors.New("choose the provider executable and check that --version works")

// Discover verifies the configured path first. An explicit manual selection
// never falls through to a different program if validation fails.
func Discover(ctx context.Context, id string, saved Tool, manual string) (Tool, error) {
	if id != Codex && id != AGY {
		return Tool{}, ErrInvalid
	}
	var candidates []Tool
	if manual != "" {
		if !filepath.IsAbs(manual) {
			return Tool{}, ErrInvalid
		}
		candidates = []Tool{{Path: filepath.Clean(manual), Method: "manual"}}
	} else if saved.Path != "" {
		candidates = append(candidates, saved)
	}
	seen := map[[2]string]bool{}
	try := func(candidates []Tool) (Tool, bool) {
		for _, t := range candidates {
			if ctx.Err() != nil {
				break
			}
			if id == Codex && regular(t.Path) && t.npmLauncher() {
				if filepath.Base(t.Runtime) != "node" || !regular(t.Runtime) {
					t.Runtime = nodeFor(t.Path)
				}
				if t.Runtime == "" {
					continue
				}
			} else {
				t.Runtime = ""
			}
			key := [2]string{t.Path, t.Runtime}
			if seen[key] || !t.available(id) {
				continue
			}
			seen[key] = true
			if version, err := t.CheckVersion(ctx, id); err == nil {
				t.Version = version
				return t, true
			}
		}
		return Tool{}, false
	}
	if t, ok := try(candidates); ok {
		return t, nil
	}
	if manual == "" {
		if t, ok := try(Candidates(id)); ok {
			return t, nil
		}
	}
	if ctx.Err() != nil {
		return Tool{}, ctx.Err()
	}
	if manual != "" {
		return Tool{}, ErrInvalid
	}
	return Tool{}, ErrUnavailable
}

// Lookup keeps the provider's ordinary PATH behavior for existing installs.
// Windows AGY must resolve to agy.exe, never ZAI's agy.cmd wrapper.
func Lookup(id string) (Tool, error) {
	if t, ok := Saved(id); ok {
		return t, nil
	}
	path, err := exec.LookPath(name(id))
	if runtime.GOOS == "windows" && id == Codex && err != nil {
		path, err = exec.LookPath("codex")
	}
	if err == nil && filepath.IsAbs(path) && (id != AGY || strings.EqualFold(filepath.Base(path), name(id))) {
		return Tool{Path: path, Method: "PATH"}, nil
	}
	if err == nil {
		return Tool{}, exec.ErrNotFound
	}
	if tool, err := Discover(context.Background(), id, Tool{}, ""); err == nil {
		return tool, nil
	}
	return Tool{}, exec.ErrNotFound
}
