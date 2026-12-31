package desktop

import (
	"image"

	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget"
)

const (
	accountsTab = iota
	quotaTab
	switchingTab
	settingsTab
	servicesTab
	helpTab
)

var dashboardTabs = [...]struct {
	title string
	key   key.Name
	width unit.Dp
}{
	{"Accounts", key.NameF2, 118}, {"Quota", key.NameF3, 91}, {"Switching", key.NameF4, 119},
	{"Settings", key.NameF5, 106}, {"Services", key.NameF6, 109}, {"Help", key.NameF1, 82},
}

type navigation struct {
	triggers [len(dashboardTabs)]widget.Clickable
	x        [len(dashboardTabs)]int
	bottom   int
	compact  bool
}

func (ui *nativeUI) topBar(gtx layout.Context) layout.Dimensions {
	compact := gtx.Constraints.Max.X < gtx.Dp(1200)
	ui.nav.compact = compact
	var result layout.Dimensions
	if compact && ui.proxy == nil {
		result = layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(ui.header), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return ui.strip(gtx, ui.surface, ui.line, padded(18, 3, ui.tabBar))
		}))
	} else {
		result = ui.header(gtx)
	}
	ui.nav.bottom = result.Size.Y
	return result
}

func (ui *nativeUI) brand(gtx layout.Context) layout.Dimensions {
	title := row(10, ui.mark, ui.strong("Z AI Hub", 19, ui.theme.Fg))
	if ui.proxy != nil || ui.nav.compact {
		return title(gtx)
	}
	return row(18, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Dp(118)
		return title(gtx)
	}, ui.tabBar)(gtx)
}

func (ui *nativeUI) tabBar(gtx layout.Context) layout.Dimensions {
	x := gtx.Dp(18)
	if !ui.nav.compact {
		x += gtx.Dp(136)
	}
	var tabs []layout.FlexChild
	for i, tab := range dashboardTabs {
		ui.nav.x[i] = x
		x += gtx.Dp(tab.width)
		tabs = append(tabs, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = min(gtx.Constraints.Max.X, gtx.Dp(tab.width))
			gtx.Constraints.Max.X = gtx.Constraints.Min.X
			button := &ui.nav.triggers[i]
			return button.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				semantic.Button.Add(gtx.Ops)
				semantic.LabelOp(tab.title).Add(gtx.Ops)
				pointer.CursorPointer.Add(gtx.Ops)
				bg, fg := ui.surface, ui.theme.Fg
				if menu := ui.accounts.menu; menu != nil && menu.anchor == nil && menu.tab == i || button.Hovered() {
					bg, fg = ui.hover, ui.green
				}
				return surface(gtx, bg, bg, 6, padded(7, 7, row(6, ui.strong(tab.title, 14, fg), ui.label(string(tab.key), 12, ui.muted))))
			})
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, tabs...)
}

func (ui *nativeUI) tabInput(gtx layout.Context) bool {
	if ui.busy != "" {
		return false
	}
	for i, tab := range dashboardTabs {
		if ui.nav.triggers[i].Clicked(gtx) || pressed(gtx, tab.key, 0) {
			gtx.Execute(key.FocusCmd{})
			if m := ui.accounts.menu; m != nil && m.anchor == nil && m.tab == i {
				ui.accounts.menu = nil
			} else {
				ui.openTab(i)
			}
			return true
		}
	}
	return false
}

func (ui *nativeUI) openTab(tab int) {
	ui.accounts.menu = nil
	switch tab {
	case accountsTab:
		ui.openMenu()
	case quotaTab:
		ui.quotaMenu()
	case switchingTab:
		ui.switchMenu()
	case settingsTab:
		ui.settingsMenu()
	case servicesTab:
		ui.serviceMenu()
	case helpTab:
		ui.helpPanel()
	}
}

func (ui *nativeUI) dropdown(tab int, title string) *accountMenu {
	m := &accountMenu{tab: tab, selection: title}
	ui.accounts.menu = m
	return m
}

func (m *accountMenu) choice(label, value string, icon *widget.Icon, selectItem func()) {
	item := &menuItem{title: label, value: value, icon: icon, choose: selectItem}
	if selectItem == nil {
		item.reason = value
	}
	m.items = append(m.items, item)
}

func (ui *nativeUI) chooseItem(item *menuItem) {
	if item.reason != "" {
		return
	}
	if item.choose != nil {
		ui.accounts.menu = nil
		item.choose()
		return
	}
	ui.openAccount(item.kind)
}

func (ui *nativeUI) menuOrigin(m *accountMenu) image.Point {
	return image.Pt(ui.nav.x[m.tab], ui.nav.bottom)
}
