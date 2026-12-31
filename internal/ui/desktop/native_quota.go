package desktop

import (
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"zss.local/zai/internal/manager"
)

func (ui *nativeUI) quotaMenu() {
	a := ui.selectedAccount()
	if a == nil {
		m := ui.dropdown(quotaTab, "Quota")
		m.choice("View quota pools", "Select a profile", ui.icons.usage, nil)
		m.choice("Refresh dashboard", "", ui.icons.refresh, func() { ui.start(action{Action: "snapshot"}) })
		return
	}
	p := *a
	m := ui.dropdown(quotaTab, nativeTitle(p.Provider)+"   /   "+p.Name)
	m.target = p.ref()
	m.choice("View quota pools", "Cached", ui.icons.usage, func() { ui.quotaPanel(p) })
	if p.Enabled {
		m.choice("Refresh live usage", "", ui.icons.refresh, func() {
			ui.confirm("Refresh "+p.Name, "This checks live usage. Automatic switching may select another profile.", "Refresh usage", func() {
				ui.manage([]string{"usage", p.Provider, "@" + p.ID}, "Usage refresh", nil)
			})
		})
		m.choice("Check without switching", "", ui.icons.info, func() { ui.openAccount("check") })
		if p.Provider == "codex" {
			m.choice("Use reset credit", "", ui.icons.restore, func() { ui.creditPanel(p) })
		}
		m.choice("Available models", "", ui.icons.cloud, func() { ui.modelPanel(p) })
	} else {
		m.choice("Refresh live usage", "Disabled", ui.icons.refresh, nil)
	}
	m.choice("Check interval", nativeDuration(time.Duration(p.RefreshIntervalSeconds)*time.Second), ui.icons.hold, func() {
		ui.field("Check interval", "Change scheduled checks for "+p.Name+". The default is 30 minutes.", "Minutes", fmt.Sprint(max(1, p.RefreshIntervalSeconds/60)), func(text string) string {
			minutes, err := strconv.ParseInt(text, 10, 32)
			if err != nil || minutes < 1 || minutes > int64((1<<63-1)/time.Minute) {
				return "Enter a positive number of minutes."
			}
			args := (action{Action: "interval", Provider: p.Provider, ID: p.ID, IntervalSeconds: minutes * 60}).arguments()
			ui.manage(args, "Check interval update", nil)
			return ""
		})
	})
	if p.Provider == "codex" && ui.data.SwitchSupported {
		m.choice("Start weekly windows", "", ui.icons.usage, func() { ui.openAccount("start-weekly") })
	}
	m.choice("Preview next switch", "", ui.icons.swap, ui.previewPanel)
}

func (ui *nativeUI) quotaPanel(a nativeAccount) {
	if a.Quota == nil || len(a.Quota.Windows) == 0 {
		ui.panel("Quota · "+a.Name, "No saved quota. Check live usage to get a reading.")
		return
	}
	note := "Last successful reading"
	if !a.Quota.ObservedAt.IsZero() {
		note += " · " + a.Quota.ObservedAt.Local().Format("02 Jan 15:04")
	}
	if !a.showQuotaValues() {
		note += " · Stale"
	}
	if a.Quota.ResetCredits != nil {
		note += fmt.Sprintf(" · %d reset credits", *a.Quota.ResetCredits)
	}
	p := ui.panel("Quota · "+a.Name, note)
	now := time.Now().Add(time.Duration(a.QuotaOffsetSeconds) * time.Second)
	for _, w := range a.Quota.Windows {
		pool, label := w.PoolLabel, w.Label
		if pool == "" {
			pool = nativeTitle(w.Pool)
		}
		if label == "" {
			label = nativeTitle(w.Window)
		}
		p.row(pool+" · "+label, w.percent()+" remaining    ·    Reset "+w.reset(now), nil)
	}
}

func (ui *nativeUI) modelPanel(a nativeAccount) {
	ui.manage([]string{"models", a.Provider, "@" + a.ID}, "Model lookup", func(raw []byte) {
		var result struct{ Models []manager.Model }
		if json.Unmarshal(raw, &result) != nil || len(result.Models) == 0 {
			ui.panel("Available models", "No models reported for "+a.Name+".")
			return
		}
		p := ui.panel("Available models", a.Name)
		for _, model := range result.Models {
			label := model.Name
			if model.IsDefault {
				label += " · Default"
			}
			p.row(label, model.ID, nil)
		}
	})
}

func (ui *nativeUI) creditPanel(a nativeAccount) {
	args := []string{"usage", "codex", "@" + a.ID, "--refill"}
	ui.manage(args, "Reset credit check", func(raw []byte) {
		var preview struct {
			manager.RefillResult
			Available []manager.RefillCredit `json:"usable_credits"`
		}
		if json.Unmarshal(raw, &preview) != nil || preview.ProfileID != a.ID || preview.Name != a.Name || preview.AvailableCount == nil {
			ui.panel("Reset credits", "Could not verify available credits. Check this profile again.")
			return
		}
		if len(preview.Available) == 0 {
			ui.panel("Reset credits", "No usable credits for "+a.Name+".")
			return
		}
		p := ui.panel("Reset credits · "+a.Name, "Select a credit to review before spending it.")
		deadline := time.Now().Add(5 * time.Minute)
		for i, c := range preview.Available {
			detail := "No expiration reported"
			if c.ExpiresAt != nil {
				detail = "Expires " + c.ExpiresAt.Local().Format("02 Jan 2006 15:04")
			}
			if c.GrantedAt != nil {
				detail += " · Granted " + c.GrantedAt.Local().Format("02 Jan 2006")
			}
			label := fmt.Sprintf("Credit %d · %s", i+1, c.ResetType)
			p.row(label, detail, func() {
				ui.confirm("Use one credit for "+a.Name+"?", label+"\n"+detail+"\nThis action cannot be undone.", "Use credit", func() {
					if time.Now().After(deadline) {
						ui.panel("Preview expired", "Check credits again before spending.")
						return
					}
					ui.manage(append(args, "--credit-id", c.ID, "--confirm"), "Credit redemption", func(raw []byte) {
						var result manager.RefillResult
						note := "Outcome unknown. Check credits before retrying."
						if json.Unmarshal(raw, &result) == nil && result.ProfileID == a.ID && result.CreditID == c.ID {
							switch result.Outcome {
							case "reset":
								note = "Usage refilled."
							case "alreadyRedeemed":
								note = "This credit was already used."
							case "noCredit":
								note = "No credit is available."
							case "nothingToReset":
								note = "No usage window needs a reset."
							}
						}
						ui.panel("Reset credit · "+a.Name, note)
					})
				})
			})
		}
	})
}
