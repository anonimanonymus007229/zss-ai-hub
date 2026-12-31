package tui

import (
	"context"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"zss.local/zai/internal/manager"
	"zss.local/zai/internal/providers/executable"
)

func providerID(key byte) string {
	if key == 'A' {
		return executable.AGY
	}
	return executable.Codex
}

func (d *dashboard) providerPathView() string {
	v := &d.panel
	label := "Codex"
	if v.provider == agyID {
		label = "AGY"
	}
	t := d.providerPaths[v.provider]
	title := label + " CLI"
	body := "No verified executable."
	if t.Path != "" {
		title += "  " + clean(t.Version) + "  (" + clean(t.Method) + ")"
		body = "Current   " + clean(t.Path)
		if t.Runtime != "" {
			body += "\nNode      " + clean(t.Runtime)
		}
	}
	hint := "Paste the full path, or leave blank to detect automatically. Ctrl+U clears."
	if v.name != "" {
		hint = v.name
	}
	if v.action != 0 {
		hint = "Verifying " + label + "..."
	}
	return d.prompt(title, body+"\n"+hint, v.text)
}

func (d *dashboard) providerPathPaste(data []byte, overflow bool) {
	v := &d.panel
	if v.kind != panelProviderPath || d.busy {
		return
	}
	path := strings.TrimSpace(string(data))
	if len(path) > 1 && (path[0] == '"' || path[0] == '\'') && path[len(path)-1] == path[0] {
		path = path[1 : len(path)-1]
	}
	if overflow || len(path) > importPathLimit || !utf8.ValidString(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 || !filepath.IsAbs(path) {
		v.name = "Paste one absolute executable path."
		return
	}
	v.text, v.name = path, ""
}

func (d *dashboard) providerPathKey(key byte) operation {
	v := &d.panel
	if v.action != 0 {
		return nil
	}
	if key == 27 {
		d.menu(menuProviders)
		return nil
	}
	if d.busy {
		return nil
	}
	v.name = ""
	switch key {
	case 21:
		v.text = ""
	case 8, 127:
		_, size := utf8.DecodeLastRuneInString(v.text)
		v.text = v.text[:len(v.text)-size]
	case '\r', '\n':
		path, id := strings.TrimSpace(v.text), v.provider
		if path != "" && !filepath.IsAbs(path) {
			v.name = "Enter an absolute path."
			return nil
		}
		d.busy, v.action = true, 1
		return func(ctx context.Context, m *manager.Manager) string {
			tool, err := m.ConfigureProvider(ctx, id, path)
			if err != nil {
				return ""
			}
			return tool.Version
		}
	default:
		if key >= ' ' && key <= '~' && len(v.text) < importPathLimit {
			v.text += string(key)
		}
	}
	return nil
}

func (d *dashboard) finishProviderPath(version string) {
	v := &d.panel
	if version == "" {
		v.action = 0
		v.name = "CLI unavailable. Check the path and --version."
		return
	}
	label := "Codex"
	if v.provider == agyID {
		label = "AGY"
	}
	d.message = label + " " + version + " verified and saved."
	d.panel = panel{}
}
