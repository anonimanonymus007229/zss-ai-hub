package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"zss.local/zai/internal/manager"
	"zss.local/zai/internal/manager/catalogfile"
	"zss.local/zai/internal/providers"
	"zss.local/zai/internal/providers/antigravity"
	"zss.local/zai/internal/providers/codex"
	"zss.local/zai/internal/providers/executable"
)

func listProviders(out io.Writer, jsonOutput bool) error {
	catalog := providers.List()
	if jsonOutput {
		return json.NewEncoder(out).Encode(struct {
			Providers []providers.Info `json:"providers"`
		}{catalog})
	}
	for _, p := range catalog {
		if _, err := fmt.Fprintf(out, "%-12s %-20s %s\n", p.ID, p.Name, p.Status); err != nil {
			return err
		}
	}
	return nil
}

func providerCommand(ctx context.Context, command string, args []string, terminal manager.Terminal) error {
	if len(args) == 0 {
		return errors.New("select a provider, run zai providers")
	}
	c, err := commandsFor(args[0])
	if err != nil {
		return err
	}
	return c.run(ctx, command, args[1:], terminal)
}

// Resolve before parsing provider-specific flags or opening a catalog.
// Each provider owns the initialization of its optional relay.
type providerCommands interface {
	run(context.Context, string, []string, manager.Terminal) error
	openManager() (*manager.Manager, error)
}

func commandsFor(id string) (providerCommands, error) {
	if id == "agy" {
		id = "antigravity"
	}
	adapter, err := providers.Resolve(id)
	if err != nil {
		return nil, err
	}
	switch a := adapter.(type) {
	case antigravity.Adapter:
		return agyCommands{adapter: a}, nil
	case codex.Adapter:
		return codexCommands{adapter: a}, nil
	default:
		return nil, fmt.Errorf("%s commands are unavailable", adapter.ID())
	}
}

func managerRoot() (string, error) { return catalogfile.Root() }

// Commands without a provider argument still target the Codex catalog.
func codexManager() (*manager.Manager, error) {
	c, err := commandsFor("codex")
	if err != nil {
		return nil, err
	}
	return c.openManager()
}

const providerPathUsage = "usage: zai providers [--paths | --detect | codex|agy --path FILE | codex|agy --auto] [--json]"

func providerPathsCommand(ctx context.Context, args []string, out io.Writer, asJSON bool) error {
	list := len(args) == 1 && (args[0] == "--paths" || args[0] == "--detect")
	set := len(args) == 2 && args[1] == "--auto" || len(args) == 3 && args[1] == "--path" && args[2] != ""
	if !list && !set {
		return errors.New(providerPathUsage)
	}
	id := args[0]
	if id == "agy" {
		id = executable.AGY
	}
	if set && id != executable.Codex && id != executable.AGY {
		return errors.New(providerPathUsage)
	}
	m, err := codexManager()
	if err != nil {
		return err
	}
	defer m.Close()
	if set {
		path := ""
		if len(args) == 3 {
			path = args[2]
		}
		if _, err := m.ConfigureProvider(ctx, id, path); err != nil {
			return err
		}
	}
	var paths map[string]executable.Tool
	if args[0] == "--detect" {
		paths, err = m.DetectProviders(ctx)
	} else {
		paths, err = m.ProviderPaths(ctx)
	}
	if err != nil {
		return err
	}
	if asJSON {
		return json.NewEncoder(out).Encode(map[string]any{"provider_paths": paths})
	}
	for _, key := range []string{executable.Codex, executable.AGY} {
		if set && id != key {
			continue
		}
		t := paths[key]
		if t.Path == "" {
			fmt.Fprintf(out, "%s   unavailable\n", key)
			continue
		}
		fmt.Fprintf(out, "%s   %s (%s)", key, t.Version, t.Method)
		if args[0] == "--paths" {
			fmt.Fprintf(out, "   %s", t.Path)
		}
		fmt.Fprintln(out)
	}
	return nil
}
