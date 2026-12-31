package desktop

import (
	"context"
	"errors"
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
	if ui.busy != "Syncing usage…" {
		t.Fatalf("expected busy Syncing usage…, got %q", ui.busy)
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

func TestStartSyncAllSyncsEnabledAccountsSequentially(t *testing.T) {
	var calls [][]string
	id1 := "7E5BI32MJJQKRQHW67TNNW75QG"
	id2 := "7E5BI32MJJQKRQHW67TNNW75QH"
	id3 := "7E5BI32MJJQKRQHW67TNNW75QI"
	ui := &nativeUI{
		ctx:          context.Background(),
		result:       make(chan dashboardUpdate, 1),
		syncProgress: make(chan dashboardUpdate, 1),
		rows:         make(map[profileRef]*widget.Clickable),
		data: nativeWindowSnapshot{
			Accounts: []nativeAccount{
				{ID: id1, Provider: "antigravity", Name: "first", Enabled: true},
				{ID: id2, Provider: "codex", Name: "disabled", Enabled: false},
				{ID: id3, Provider: "antigravity", Name: "third", Enabled: true},
			},
		},
		run: func(_ context.Context, args []string) ([]byte, error) {
			calls = append(calls, args)
			if args[0] == "accounts" {
				return []byte(`{"accounts":[]}`), nil
			}
			return []byte(`{}`), nil
		},
	}

	ui.startSyncAll()
	if ui.busy != "Syncing usage (1/2)…" {
		t.Fatalf("expected busy Syncing usage (1/2)…, got %q", ui.busy)
	}
	update := <-ui.result
	ui.applyUpdate(update)

	want := [][]string{
		{"status", "antigravity", "--check", "@" + id1},
		{"accounts", "--dashboard"},
		{"status", "antigravity", "--check", "@" + id3},
		{"accounts", "--dashboard"},
	}
	if len(calls) != len(want) {
		t.Fatalf("unexpected call count: got %v, want %v", calls, want)
	}
	for i := range want {
		if !slices.Equal(calls[i], want[i]) {
			t.Fatalf("call %d: got %v, want %v", i, calls[i], want[i])
		}
	}
	if ui.err != "" {
		t.Fatalf("unexpected error: %q", ui.err)
	}
	if ui.accounts.notice != "Synced 2 profiles" {
		t.Fatalf("expected notice %q, got %q", "Synced 2 profiles", ui.accounts.notice)
	}
}

func TestStartSyncAllContinuesAfterFailure(t *testing.T) {
	id1 := "7E5BI32MJJQKRQHW67TNNW75QG"
	id2 := "7E5BI32MJJQKRQHW67TNNW75QH"
	var checked []string
	ui := &nativeUI{
		ctx:          context.Background(),
		result:       make(chan dashboardUpdate, 1),
		syncProgress: make(chan dashboardUpdate, 1),
		rows:         make(map[profileRef]*widget.Clickable),
		data: nativeWindowSnapshot{
			Accounts: []nativeAccount{
				{ID: id1, Provider: "antigravity", Name: "bad", Enabled: true},
				{ID: id2, Provider: "antigravity", Name: "good", Enabled: true},
			},
		},
		run: func(_ context.Context, args []string) ([]byte, error) {
			if args[0] == "status" {
				checked = append(checked, args[3])
				if args[3] == "@"+id1 {
					return nil, errors.New("boom")
				}
				return []byte(`{}`), nil
			}
			return []byte(`{"accounts":[]}`), nil
		},
	}

	ui.startSyncAll()
	update := <-ui.result
	ui.applyUpdate(update)

	if !slices.Equal(checked, []string{"@" + id1, "@" + id2}) {
		t.Fatalf("expected both accounts checked, got %v", checked)
	}
	if ui.err != "Synced 1 of 2 profiles (1 failed)." {
		t.Fatalf("unexpected error message: %q", ui.err)
	}
}

func TestApplyUpdateTriggersSyncOnStartOnce(t *testing.T) {
	called := make(chan []string, 2)
	id := "7E5BI32MJJQKRQHW67TNNW75QG"
	ui := &nativeUI{
		ctx:          context.Background(),
		syncOnStart:  true,
		result:       make(chan dashboardUpdate, 1),
		syncProgress: make(chan dashboardUpdate, 1),
		rows:         make(map[profileRef]*widget.Clickable),
		run: func(_ context.Context, args []string) ([]byte, error) {
			called <- args
			if args[0] == "accounts" {
				return []byte(`{"accounts":[]}`), nil
			}
			return []byte(`{}`), nil
		},
	}
	update := dashboardUpdate{
		data: nativeWindowSnapshot{
			Accounts: []nativeAccount{{ID: id, Provider: "antigravity", Name: "first", Enabled: true}},
		},
	}

	ui.applyUpdate(update)
	if ui.syncOnStart {
		t.Fatalf("expected syncOnStart to be cleared")
	}
	if ui.busy != "Syncing usage…" {
		t.Fatalf("expected busy Syncing usage…, got %q", ui.busy)
	}
	args := <-called
	want := []string{"status", "antigravity", "--check", "@" + id}
	if !slices.Equal(args, want) {
		t.Fatalf("unexpected sync command: got %v, want %v", args, want)
	}
	final := <-ui.result
	ui.applyUpdate(final)
	if ui.busy != "" {
		t.Fatalf("expected idle after sync, got busy=%q", ui.busy)
	}
}

func TestStartSyncAllNoEnabledAccounts(t *testing.T) {
	ui := &nativeUI{
		ctx:          context.Background(),
		result:       make(chan dashboardUpdate, 1),
		syncProgress: make(chan dashboardUpdate, 1),
		rows:         make(map[profileRef]*widget.Clickable),
		data: nativeWindowSnapshot{
			Accounts: []nativeAccount{{ID: "7E5BI32MJJQKRQHW67TNNW75QG", Provider: "antigravity", Name: "off", Enabled: false}},
		},
		run: func(_ context.Context, _ []string) ([]byte, error) {
			t.Fatal("run should not be called when no accounts are enabled")
			return nil, nil
		},
	}
	ui.startSyncAll()
	if ui.busy != "" {
		t.Fatalf("expected empty busy state, got %q", ui.busy)
	}
}
