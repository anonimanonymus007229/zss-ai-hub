package desktop

import (
	"context"
	"slices"
	"strings"
	"testing"

	"gioui.org/widget"
)

func TestLoginFailureProfileExistsMessage(t *testing.T) {
	req := accountRequest{kind: "login", provider: "antigravity", name: "scar17off", method: "paste"}
	got := req.failure(errProfileExists)
	if !strings.Contains(got, "already in use") || !strings.Contains(got, "restore") {
		t.Fatalf("unexpected failure message: %q", got)
	}
}

func TestApplyUpdateAutoChecksEnabledProfile(t *testing.T) {
	called := make(chan []string, 2)
	id := "7E5BI32MJJQKRQHW67TNNW75QG"
	ui := &nativeUI{
		ctx:    context.Background(),
		result: make(chan dashboardUpdate, 1),
		rows:   make(map[profileRef]*widget.Clickable),
		run: func(_ context.Context, args []string) ([]byte, error) {
			called <- args
			return []byte(`{"accounts":[]}`), nil
		},
	}
	update := dashboardUpdate{
		accountAction: true,
		saved:         true,
		focus:         profileRef{"antigravity", id},
		autoCheck:     profileRef{"antigravity", id},
		data: nativeWindowSnapshot{
			Accounts: []nativeAccount{{ID: id, Provider: "antigravity", Name: "scar17off", Enabled: true}},
		},
	}
	ui.applyUpdate(update)
	if ui.busy != "Checking usage…" {
		t.Fatalf("expected busy Checking usage…, got %q", ui.busy)
	}
	args := <-called
	want := []string{"status", "antigravity", "--check", "@" + id}
	if !slices.Equal(args, want) {
		t.Fatalf("unexpected check command: got %v, want %v", args, want)
	}
	// Drain dashboard re-read result from goroutine so test exits cleanly.
	<-ui.result
}

func TestApplyUpdateSkipsAutoCheckForDisabledProfile(t *testing.T) {
	called := false
	id := "7E5BI32MJJQKRQHW67TNNW75QG"
	ui := &nativeUI{
		ctx:    context.Background(),
		result: make(chan dashboardUpdate, 1),
		rows:   make(map[profileRef]*widget.Clickable),
		run: func(_ context.Context, _ []string) ([]byte, error) {
			called = true
			return nil, nil
		},
	}
	update := dashboardUpdate{
		accountAction: true,
		saved:         true,
		autoCheck:     profileRef{"antigravity", id},
		data: nativeWindowSnapshot{
			Accounts: []nativeAccount{{ID: id, Provider: "antigravity", Name: "scar17off", Enabled: false}},
		},
	}
	ui.applyUpdate(update)
	if called || ui.busy != "" {
		t.Fatalf("expected no auto-check for disabled profile (called=%v, busy=%q)", called, ui.busy)
	}
}
