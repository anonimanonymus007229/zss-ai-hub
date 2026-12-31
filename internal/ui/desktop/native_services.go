package desktop

import (
	"fmt"
	"strings"
)

func (ui *nativeUI) serviceMenu() {
	m := ui.dropdown(servicesTab, "Relay and monitor")
	m.choice("Service status", "", ui.icons.info, ui.servicePanel)
	if !ui.data.SwitchSupported {
		m.choice("Background services", "Linux and macOS", ui.icons.cloud, nil)
		return
	}
	enabled := ui.data.AutoStart
	m.choice("Automatic startup", onOff(enabled), ui.icons.power, func() {
		verb := "enable"
		if enabled {
			verb = "disable"
		}
		ui.confirm(nativeTitle(verb)+" automatic startup?", "When enabled, opening the dashboard or starting either service starts both. Current services keep running.", nativeTitle(verb), func() {
			ui.manage((action{Action: "startup", Mode: verb}).arguments(), "Startup update", nil)
		})
	})
	if !ui.data.RelayProxy && !ui.data.RelayTemporary && (ui.data.MonitorStatus != "running" || ui.data.RelayStatus != "running") {
		m.choice("Start both services", "", ui.icons.power, func() {
			ui.manage((action{Action: "start", Service: "both"}).arguments(), "Service start", nil)
		})
	}
	for _, name := range []string{"relay", "monitor"} {
		state, label := ui.data.RelayStatus, "HTTPS relay"
		if name == "monitor" {
			state, label = ui.data.MonitorStatus, "monitor"
		}
		if name == "relay" && (ui.data.RelayProxy || ui.data.RelayTemporary) {
			m.choice("HTTPS relay", "In use", ui.icons.cloud, nil)
			continue
		}
		switch state {
		case "running":
			m.choice("Stop "+label, state, ui.icons.power, func() {
				text := "Scheduled usage checks will pause."
				if name == "relay" {
					text = "Close attached Codex clients first. ZAI will leave a busy relay running."
				}
				ui.confirm("Stop "+label+"?", text, "Stop", func() {
					ui.manage((action{Action: "stop", Service: name}).arguments(), "Service stop", nil)
				})
			})
		case "stopped":
			if !enabled {
				m.choice("Start "+label, state, ui.icons.power, func() {
					ui.manage((action{Action: "start", Service: name, AutoStart: &enabled}).arguments(), "Service start", nil)
				})
				if name == "monitor" {
					m.choice("Start monitor with log watch", "", ui.icons.hold, func() {
						ui.manage([]string{"start", "monitor", "--watch", "--if-auto-start=off"}, "Log watch start", nil)
					})
				}
			}
		default:
			m.choice(nativeTitle(label), "Unavailable", ui.icons.info, nil)
		}
	}
	m.choice("Relay launch options", "", ui.icons.cloud, func() {
		p := ui.panel("Relay launch options", "Run these commands from a terminal after starting the relay.")
		p.row("Use the attached Codex client", "zai launch codex --relay", nil)
		p.row("Resume the last conversation", "zai launch codex --relay -- resume --last", nil)
		p.row("Check local compatibility", "zai status relay --check", nil)
		p.row("See in-chat commands", "//zai help", nil)
	})
}

func (ui *nativeUI) servicePanel() {
	s := ui.data
	if !s.SwitchSupported {
		ui.panel("Service status", "Background relay and monitor controls require Linux or macOS.")
		return
	}
	p := ui.panel("Service status", "From the latest dashboard snapshot.")
	label := "HTTPS relay"
	if s.RelayProxy {
		label = "Legacy HTTP proxy"
	}
	p.row(label, fmt.Sprintf("%s · %d clients · %d requests", s.RelayStatus, s.RelayClients, s.RelayRequests), nil)
	p.row("Monitor", strings.TrimSpace(s.MonitorStatus+" · Log watch "+onOff(s.MonitorWatch)+"  "+s.MonitorError), nil)
	p.row("Automatic startup", nativeTitle(onOff(s.AutoStart)), nil)
}
