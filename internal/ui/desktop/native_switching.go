package desktop

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"zss.local/zai/internal/manager"
)

func (ui *nativeUI) switchTarget() (string, manager.SwitchPreview) {
	if p := ui.selectedAccount(); p != nil && p.Provider == "antigravity" {
		return p.Provider, ui.data.AGYPreview
	}
	return "codex", ui.data.Preview
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

func (ui *nativeUI) previewPanel() {
	id, v := ui.switchTarget()
	active, next := v.Active, v.Candidate
	if active == "" {
		active = "None"
	}
	if next == "" {
		next = "None"
	}
	p := ui.panel("Next switch · "+nativeTitle(id), "Based on the latest cached usage.")
	p.row("Active profile", active, nil)
	p.row("Next eligible profile", next, nil)
	p.row("Would switch now · "+onOff(v.Automatic), strings.ReplaceAll(v.Reason, "_", " "), nil)
}

func (ui *nativeUI) historyPanel() {
	id, _ := ui.switchTarget()
	ui.manage((action{Action: "history", Provider: id}).arguments(), "Switch history", func(raw []byte) {
		var data struct{ History []manager.SwitchEvent }
		if json.Unmarshal(raw, &data) != nil || len(data.History) == 0 {
			ui.panel("Switch history", "No recorded switches for "+nativeTitle(id)+".")
			return
		}
		p := ui.panel("Switch history · "+nativeTitle(id), "Local time")
		for _, e := range data.History {
			from, to := e.NamesAtSwitch()
			if from == "" {
				from = "None"
			}
			if to == "" {
				to = "None"
			}
			p.row(from+" → "+to, e.At.Local().Format("02 Jan 15:04:05")+" · "+strings.ReplaceAll(e.Reason, "_", " "), nil)
		}
	})
}

func (ui *nativeUI) switchMenu() {
	id, v := ui.switchTarget()
	m := ui.dropdown(switchingTab, "Switching · "+nativeTitle(id))
	if id == "codex" && !ui.data.SwitchSupported {
		m.choice("Codex switching", "Unavailable", ui.icons.info, nil)
	} else {
		p := v.Policy
		m.choice("Switch mode", p.Mode, ui.icons.power, ui.policyOptions(id, "Switch mode", "--mode", p.Mode, "manual", "auto"))
		m.choice("Strategy", p.Strategy, ui.icons.swap, ui.policyOptions(id, "Strategy", "--strategy", p.Strategy, "flat", "smart"))
		m.choice("Quota policy", onOff(!p.QuotaPaused), ui.icons.usage, ui.policyOptions(id, "Quota policy", "--quota", onOff(!p.QuotaPaused), "on", "off"))
		m.choice("Quota thresholds and pools", "›", ui.icons.usage, ui.thresholdMenu)
		m.choice("Error failover and routing", "›", ui.icons.cloud, ui.failoverMenu)
		if id == "codex" {
			m.choice("Failover presets", "›", ui.icons.restore, ui.presetMenu)
			m.choice("Daemon policy", p.DaemonPolicy, ui.icons.power, ui.policyOptions(id, "Daemon policy", "--daemon-policy", p.DaemonPolicy, "graceful", "restart", "ignore"))
		}
	}
	m.choice("Preview next switch", "", ui.icons.forward, ui.previewPanel)
	m.choice("Switch history", "", ui.icons.hold, ui.historyPanel)
}

// Send only the edited setting. The CLI validates the new policy against the
// latest saved values without replacing unrelated provider settings.
func (ui *nativeUI) policyOptions(id, title, flag, current string, options ...string) func() {
	return func() {
		m := ui.dropdown(switchingTab, title+" · "+nativeTitle(id))
		m.parent = ui.switchMenu
		for _, value := range options {
			state := ""
			if value == current {
				state = "Current"
				m.index = len(m.items)
			}
			label := nativeTitle(strings.ReplaceAll(value, "-", " "))
			if flag == "--pools" && value == "none" {
				label = "Selected family"
			}
			m.choice(label, state, ui.icons.forward, func() {
				ui.manage([]string{"switch", id, "--policy", flag, value}, "Switch policy update", nil)
			})
		}
		m.choice("Back to Switching", "", ui.icons.back, ui.switchMenu)
	}
}

func (ui *nativeUI) policyNumber(m *accountMenu, id, title, flag string, current float64, low, high int) {
	value := strconv.FormatFloat(current, 'f', -1, 64)
	percent := strings.HasSuffix(flag, "threshold")
	display := value
	if percent {
		display += "%"
	}
	m.choice(title, display, ui.icons.edit, func() {
		note := fmt.Sprintf("Enter a value from %d to %d.", low, high)
		if percent {
			note += " A zero threshold waits for a quota rejection."
		}
		ui.field(title+" · "+nativeTitle(id), note, title, value, func(text string) string {
			n, err := strconv.ParseFloat(text, 64)
			if err != nil || !(n >= float64(low) && n <= float64(high)) {
				return "Check the allowed range."
			}
			if !percent {
				if _, err := strconv.Atoi(text); err != nil {
					return "Enter a whole number."
				}
			}
			ui.manage([]string{"switch", id, "--policy", flag, text}, "Switch policy update", nil)
			return ""
		})
	})
}

func (ui *nativeUI) thresholdMenu() {
	id, v := ui.switchTarget()
	p := v.Policy
	m := ui.dropdown(switchingTab, "Quota · "+nativeTitle(id))
	m.parent = ui.switchMenu
	first, second := "codex", "review"
	if id == "antigravity" {
		first, second = "gemini", "other"
	}
	ui.policyNumber(m, id, nativeTitle(first)+" threshold", "--threshold", p.Threshold, 0, 100)
	ui.policyNumber(m, id, nativeTitle(second)+" threshold", "--"+second+"-threshold", p.AlternateThreshold, 0, 100)
	pools := p.Pools
	if pools == "" {
		pools = "none"
	}
	m.choice("Quota pools", pools, ui.icons.usage, ui.policyOptions(id, "Quota pools", "--pools", pools, "none", first, second, first+","+second))
	m.choice("Match pools", p.Match, ui.icons.edit, ui.policyOptions(id, "Match pools", "--match", p.Match, "any", "all"))
	ui.policyNumber(m, id, "Pool threshold", "--pool-threshold", p.PoolThreshold, 0, 100)
	ui.policyNumber(m, id, "Maximum age (seconds)", "--max-age", float64(p.MaxAgeSeconds), 1, 86400)
	m.choice("Back to Switching", "", ui.icons.back, ui.switchMenu)
}

func (ui *nativeUI) failoverMenu() {
	id, v := ui.switchTarget()
	p := v.Policy
	m := ui.dropdown(switchingTab, "Error failover · "+nativeTitle(id))
	m.parent = ui.switchMenu
	ui.policyNumber(m, id, "Failed checks", "--failures", float64(p.FailureThreshold), 0, 2147483647)
	m.choice("Switch on invalid login", onOff(p.InvalidAuth), ui.icons.key, ui.policyOptions(id, "Switch on invalid login", "--invalid-auth", onOff(p.InvalidAuth), "on", "off"))
	m.choice("Family fallback", p.FamilyFallback, ui.icons.swap, ui.policyOptions(id, "Family fallback", "--fallback", p.FamilyFallback, "strict-family", "same-family-first", "same-account-first"))
	if id == "codex" {
		m.choice("Proxy failover", p.ProxyFailover, ui.icons.cloud, ui.policyOptions(id, "Proxy failover", "--proxy-failover", p.ProxyFailover, "strict", "profile"))
		m.choice("Proxy manager", p.ProxyFallback, ui.icons.key, ui.openProxyManager)
	}
	m.choice("Back to Switching", "", ui.icons.back, ui.switchMenu)
}

func (ui *nativeUI) presetMenu() {
	m := ui.dropdown(switchingTab, "Preview a Codex preset")
	m.parent = ui.switchMenu
	for _, name := range []string{"manual", "balanced", "aggressive"} {
		m.choice(nativeTitle(name), "Review", ui.icons.forward, func() {
			args := []string{"switch", "codex", "--preset", name}
			ui.manage(args, "Preset preview", func(raw []byte) {
				var r manager.PolicyPreset
				if json.Unmarshal(raw, &r) != nil || r.Preset != name || r.BlockedReason != "" {
					ui.panel("Preset unavailable", "Check the number of enabled Codex profiles.")
					return
				}
				details := fmt.Sprintf("Switch mode %s · Threshold %g%% · Daemon %s\nQuota policy will be enabled.", r.Policy.Mode, r.Policy.Threshold, r.Policy.DaemonPolicy)
				if len(r.Warnings) > 0 {
					details += "\n" + strings.Join(r.Warnings, "\n")
				}
				ui.confirm(nativeTitle(name)+" preset", details, "Apply preset", func() { ui.manage(append(args, "--apply"), "Preset update", nil) })
			})
		})
	}
	m.choice("Back to Switching", "", ui.icons.back, ui.switchMenu)
}
