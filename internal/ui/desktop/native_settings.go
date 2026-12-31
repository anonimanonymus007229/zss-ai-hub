package desktop

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"
)

func (ui *nativeUI) settingsMenu() {
	m := ui.dropdown(settingsTab, "Settings")
	m.choice("Providers", "", ui.icons.folder, func() { ui.openAccount("provider-path") })
	m.choice("Manager", "›", ui.icons.power, ui.managerMenu)
	m.choice("Switching and quota", "F4", ui.icons.swap, ui.switchMenu)
	m.choice("Relay and monitor", "F6", ui.icons.cloud, ui.serviceMenu)
	m.choice("Daemon and proxies", "›", ui.icons.key, ui.daemonMenu)
	m.choice("Proxy manager", "P", ui.icons.key, ui.openProxyManager)
	m.choice("Display", "›", ui.icons.edit, ui.displayMenu)
}

func (ui *nativeUI) settingsSubmenu(title string) *accountMenu {
	m := ui.dropdown(settingsTab, title)
	m.parent = ui.settingsMenu
	return m
}

func (ui *nativeUI) settingsBack(m *accountMenu) {
	m.choice("Back to Settings", "", ui.icons.back, ui.settingsMenu)
}

func (ui *nativeUI) managerMenu() {
	m := ui.settingsSubmenu("Manager")
	f := ui.data.Features
	entries := []struct {
		key, label string
		enabled    bool
	}{
		{"auto-refresh", "Automatic usage checks", f.AutoRefresh},
		{"weekly-start", "Weekly start pings", f.WeeklyStart},
		{"log-watch", "Log watch", f.LogWatch},
		{"proxy", "Proxy and relay", f.Proxy},
		{"dashboard", "Terminal dashboard", f.Dashboard},
	}
	for _, entry := range entries {
		m.choice(entry.label, onOff(entry.enabled), ui.icons.power, func() {
			verb := "enable"
			if entry.enabled {
				verb = "disable"
			}
			body := "Update this feature for the manager."
			if entry.key == "weekly-start" && !entry.enabled {
				body = "Eligible full profiles can send a small Codex ping. This uses quota."
			}
			ui.confirm(nativeTitle(verb)+" "+strings.ToLower(entry.label)+"?", body, nativeTitle(verb), func() {
				ui.manage([]string{verb, "features", entry.key}, "Feature update", nil)
			})
		})
	}
	m.choice("Paths and credentials", "", ui.icons.folder, ui.pathsPanel)
	if ui.data.SwitchSupported {
		m.choice("Capture live token", "Codex", ui.icons.restore, func() {
			ui.confirm("Capture current Codex login?", "Save refreshed credentials from the working home to the matching active Codex profile.", "Capture", func() { ui.manage([]string{"switch", "codex", "--capture"}, "Credential capture", nil) })
		})
	}
	ui.settingsBack(m)
}

func (ui *nativeUI) pathsPanel() {
	ui.manage([]string{"status", "codex", "--credentials"}, "Credential storage check", func(raw []byte) {
		var storage struct {
			Mode      string
			Supported bool
		}
		if json.Unmarshal(raw, &storage) != nil {
			ui.panel("Paths and credentials", "Could not read the credential storage settings.")
			return
		}
		ui.manage([]string{"switch", "codex", "--home"}, "Working home lookup", func(raw []byte) {
			var home struct{ Home string }
			if json.Unmarshal(raw, &home) != nil {
				return
			}
			p := ui.panel("Paths and credentials", "Local configuration for this installation.")
			p.row("Codex working home", home.Home, nil)
			p.row("Credential storage", storage.Mode+" · Supported "+onOff(storage.Supported), nil)
			for _, provider := range []string{"codex", "antigravity"} {
				t := ui.paths[provider]
				if t.Path != "" {
					p.row(nativeTitle(provider)+" "+t.Version, t.Path, nil)
				}
				if t.Runtime != "" {
					p.row("Node", t.Runtime, nil)
				}
			}
		})
	})
}

func (ui *nativeUI) daemonMenu() {
	m := ui.settingsSubmenu("Codex daemon and proxies")
	m.choice("Proxy manager", "P", ui.icons.key, ui.openProxyManager)
	if ui.data.SwitchSupported {
		m.choice("Restart Codex daemon", "", ui.icons.refresh, func() {
			ui.confirm("Restart the Codex daemon?", "Finish running turns first. ZAI will leave a busy daemon alone.", "Restart", func() { ui.manage([]string{"restart", "daemon"}, "Daemon restart", nil) })
		})
		m.choice("Acknowledge restart", "", ui.icons.done, func() {
			ui.confirm("Acknowledge restart?", "Clear the log watch warning after restarting Codex.", "Acknowledge", func() { ui.manage([]string{"switch", "codex", "--ack-restart"}, "Acknowledgement", nil) })
		})
		for _, op := range []struct{ verb, title, body string }{
			{"start", "Start legacy HTTP proxy", "For clients using the legacy Codex configuration. Stop the HTTPS relay first."},
			{"stop", "Stop legacy HTTP proxy", "Close clients using the legacy HTTP proxy first."},
			{"enable", "Link legacy configuration", "Point the Codex working configuration at the local legacy proxy."},
			{"disable", "Unlink legacy configuration", "Remove the legacy proxy link from the Codex working configuration."},
		} {
			m.choice(op.title, "", ui.icons.cloud, func() {
				ui.confirm(op.title+"?", op.body, nativeTitle(op.verb), func() { ui.manage([]string{op.verb, "proxy"}, "Legacy proxy change", nil) })
			})
		}
	}
	ui.settingsBack(m)
}

type displayOptions struct {
	sort     string
	reverse  bool
	interval time.Duration
}

func (ui *nativeUI) displayMenu() {
	m := ui.settingsSubmenu("Display · This window")
	for _, order := range []string{"Catalog", "Profile", "Provider", "Health", "Role"} {
		state := ""
		if order == cmp.Or(ui.display.sort, "Catalog") {
			state = "Selected"
		}
		m.choice("Sort by "+strings.ToLower(order), state, ui.icons.swap, func() {
			ui.display.sort = order
			ui.filterProfiles()
			ui.list.ScrollTo(0)
		})
	}
	m.choice("Reverse order", onOff(ui.display.reverse), ui.icons.swap, func() {
		ui.display.reverse = !ui.display.reverse
		ui.filterProfiles()
		ui.list.ScrollTo(0)
	})
	m.choice("Dashboard refresh", cmp.Or(ui.display.interval, snapshotInterval).String(), ui.icons.refresh, func() {
		child := ui.settingsSubmenu("Read cached dashboard")
		child.parent = ui.displayMenu
		for _, interval := range []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second} {
			child.choice(interval.String(), "", ui.icons.hold, func() { ui.display.interval = interval; ui.nextPoll = time.Time{} })
		}
		child.choice("Back to Display", "", ui.icons.back, ui.displayMenu)
	})
	ui.settingsBack(m)
}

func (ui *nativeUI) sortProfiles() {
	by := func(p *nativeAccount) string {
		switch ui.display.sort {
		case "Profile":
			return p.Name
		case "Provider":
			return p.Provider
		case "Health":
			return p.Label
		case "Role":
			return p.roleLabel()
		}
		return ""
	}
	if ui.display.sort != "" && ui.display.sort != "Catalog" {
		slices.SortStableFunc(ui.visible, func(a, b *nativeAccount) int { return cmp.Compare(by(a), by(b)) })
	}
	if ui.display.reverse {
		slices.Reverse(ui.visible)
	}
}
