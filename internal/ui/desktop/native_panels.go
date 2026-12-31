package desktop

import (
	"errors"
	"strings"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Management panels use the same overlay and focus boundary as account forms.
// The CLI owns all provider operations, including final eligibility checks.
type managementPanel struct {
	title, body, confirm, field string
	list                        widget.List
	rows                        []*panelEntry
	submit                      func(string) string
}
type panelEntry struct {
	label, description string
	click              widget.Clickable
	choose             func()
}

func (p *managementPanel) row(label, description string, choose func()) {
	p.rows = append(p.rows, &panelEntry{label: label, description: description, choose: choose})
}

func (ui *nativeUI) panel(title, body string) *managementPanel {
	p := &managementPanel{title: title, body: body}
	p.list.Axis = layout.Vertical
	ui.accounts.menu = nil
	ui.accounts.dialog = &profileDialog{kind: "management", panel: p, initialFocus: true}
	return p
}

func (ui *nativeUI) confirm(title, body, button string, run func()) {
	p := ui.panel(title, body)
	p.confirm = button
	p.submit = func(string) string { run(); return "" }
}

func (ui *nativeUI) field(title, body, label, value string, submit func(string) string) {
	p := ui.panel(title, body)
	p.field, p.confirm, p.submit = label, "Save", submit
	editor := &ui.accounts.dialog.path
	editor.SingleLine, editor.Submit = true, true
	editor.SetText(value)
	editor.SetCaret(editor.Len(), 0)
}

func (ui *nativeUI) panelInput(gtx layout.Context, d *profileDialog) {
	p := d.panel
	if d.cancel.Clicked(gtx) || d.close.Clicked(gtx) || pressed(gtx, key.NameEscape, 0) {
		ui.accounts.dialog = nil
		return
	}
	for _, r := range p.rows {
		if r.choose != nil && r.click.Clicked(gtx) {
			r.choose()
			return
		}
	}
	submit := d.apply.Clicked(gtx)
	if p.field != "" {
		for {
			ev, ok := d.path.Update(gtx)
			if !ok {
				break
			}
			switch ev.(type) {
			case widget.SubmitEvent:
				submit = true
			case widget.ChangeEvent:
				d.err = ""
			}
		}
	}
	if submit && p.submit != nil {
		if msg := p.submit(strings.TrimSpace(d.path.Text())); msg != "" {
			d.err = msg
		}
	}
}

func (ui *nativeUI) panelView(gtx layout.Context, d *profileDialog) layout.Dimensions {
	p := d.panel
	if d.initialFocus {
		d.initialFocus = false
		var focus any = &d.cancel
		if p.field != "" {
			focus = &d.path
		}
		gtx.Execute(key.FocusCmd{Tag: focus})
	}
	buttons := []layout.Widget{ui.button(&d.cancel, nil, "Close", false, true)}
	if p.submit != nil {
		buttons = []layout.Widget{ui.button(&d.cancel, nil, "Cancel", false, true), ui.button(&d.apply, ui.icons.done, p.confirm, true, true)}
	}
	var content []layout.FlexChild
	add := func(w layout.Widget) { content = append(content, layout.Rigid(w)) }
	add(ui.strong(p.title, 19, ui.theme.Fg))
	if p.body != "" {
		add(ui.paragraph(p.body, ui.muted))
	}
	if len(p.rows) > 0 {
		content = append(content, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(350), gtx.Dp(57)*len(p.rows))
			gtx.Constraints.Min.Y = gtx.Constraints.Max.Y
			return material.List(ui.theme, &p.list).Layout(gtx, len(p.rows), func(gtx layout.Context, i int) layout.Dimensions {
				entry := p.rows[i]
				render := func(gtx layout.Context) layout.Dimensions {
					bg, fg := ui.bar, ui.theme.Fg
					if entry.choose != nil {
						fg = ui.green
						if entry.click.Hovered() {
							bg = ui.hover
						}
					}
					return surface(gtx, bg, ui.line, 5, padded(12, 7, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical, Gap: gtx.Dp(3)}.Layout(gtx,
							layout.Rigid(ui.strong(entry.label, 14, fg)), layout.Rigid(ui.paragraph(entry.description, ui.muted)))
					}))
				}
				if entry.choose == nil {
					return render(gtx)
				}
				return entry.click.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					semantic.Button.Add(gtx.Ops)
					semantic.LabelOp(entry.label).Add(gtx.Ops)
					pointer.CursorPointer.Add(gtx.Ops)
					return render(gtx)
				})
			})
		}))
	}
	if p.field != "" {
		add(ui.formField(p.field, &d.path, "", false))
	}
	if d.err != "" {
		add(ui.paragraph(d.err, ui.red))
	}
	add(align(layout.E, row(9, buttons...)))
	return layout.Flex{Axis: layout.Vertical, Gap: gtx.Dp(12)}.Layout(gtx, content...)
}

// Only the UI thread invokes result handlers. Provider stderr and raw JSON
// never go into the dashboard. A failed read after a write cannot repeat it.
func (ui *nativeUI) manage(args []string, title string, show func([]byte)) {
	if ui.busy != "" || len(args) == 0 {
		return
	}
	ui.accounts.dialog, ui.accounts.menu, ui.poll = nil, nil, nil
	ui.busy, ui.err, ui.startup = title+"…", "", ""
	ui.accounts.notice = ""
	redeeming := len(args) == 7 && args[0] == "usage" && args[3] == "--refill" && args[6] == "--confirm"
	go func() {
		raw, err := ui.run(ui.ctx, args)
		var update dashboardUpdate
		if err != nil {
			update.err = errors.New(title + " failed. Check profile health and service status.")
			if redeeming {
				update.err = errors.New("Outcome unknown. Check credits before retrying.")
			}
		} else if show != nil {
			update.show = func() { show(raw) }
		} else {
			update.show = func() {
				ui.accounts.notice = title + " complete"
				ui.accounts.noticeUntil = time.Now().Add(5 * time.Second)
			}
		}
		if show == nil || err != nil || redeeming {
			var readErr error
			update.data, readErr = ui.readDashboard()
			if readErr != nil && err == nil {
				update.err = errors.New("Action completed. Refresh to reload the dashboard.")
			}
		}
		ui.sendUpdate(update)
	}()
}

func (ui *nativeUI) helpPanel() {
	p := ui.panel("Dashboard shortcuts", "Select a profile to manage its provider. Right-click a row for quick actions.")
	for _, r := range [][2]string{
		{"F2   Accounts", "N sign in   ·   I import   ·   Shift+J re-login   ·   L rename"},
		{"F3   Quota", "View balances, check a profile, inspect credits or list models."},
		{"F4   Switching", "Set the strategy and thresholds for the selected provider."},
		{"F5   Settings", "Choose provider CLIs, change features and manage proxies."},
		{"F6   Services", "Start or stop the HTTPS relay and background monitor."},
		{"Navigation", "↑ ↓ select   ·   Ctrl+F find   ·   Esc close   ·   P proxy manager"},
	} {
		p.row(r[0], r[1], nil)
	}
}
