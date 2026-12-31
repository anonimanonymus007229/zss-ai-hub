//go:build linux || darwin

package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"

	"zss.local/zai/internal/manager"
	"zss.local/zai/internal/manager/catalogfile"
)

// Finder and Terminal do not share PATH. Only a bundled CLI has a stable
// app directory to add. Never persist a quarantined app's temporary path.
func appCLI() string {
	path, err := os.Executable()
	if err != nil || !filepath.IsAbs(path) || !strings.HasSuffix(path, ".app/Contents/MacOS/zai") ||
		strings.ContainsAny(path, ":\r\n") || strings.Contains(path, "/AppTranslocation/") {
		return ""
	}
	return path
}

// Keep the app command available independently of the Codex wrapper.
// Existing installations have already completed their Codex setup.
func setupAppPath(ctx context.Context, m *manager.Manager, name string) (bool, error) {
	cli := appCLI()
	if cli == "" {
		return false, nil
	}
	var status shellStatus
	_, err := m.ConfigureShellIntegration(ctx, "shell."+name+".app_path", true, true, func() error {
		enabled, err := catalogfile.Setting(ctx, "shell."+name+".enabled")
		if err != nil {
			return err
		}
		status, err = configureShellBlocks(ctx, name, true, func(f *shellFile) (shellStatus, error) {
			return f.planAppPath(cli, enabled == "true")
		})
		return err
	})
	return status.Changed, err
}

const (
	appPathBegin = "# >>> Z AI Hub PATH >>>"
	appPathEnd   = "# <<< Z AI Hub PATH <<<"
)

func appPathBlock(cli string) string {
	dir := shellQuote(filepath.Dir(cli))
	return "\n" + appPathBegin + "\n" + `if [ -x ` + shellQuote(cli) + ` ]; then
    case "${PATH-}" in
        ` + dir + `|` + dir + `:*) ;;
        *) export PATH=` + dir + `"${PATH:+:$PATH}" ;;
    esac
fi
` + appPathEnd + "\n"
}

func (f *shellFile) planAppPath(cli string, bindCodex bool) (shellStatus, error) {
	var err error
	f.before, f.info, err = readShellFile(f.path)
	if err != nil {
		return shellStatus{}, err
	}
	after, err := withAppPath(f.before, f.kind, cli)
	if err != nil {
		return shellStatus{}, err
	}
	if bindCodex {
		if old, _, err := inspectCodexBlock(after, f.kind); err == nil && old != nil {
			after = replaceManagedBlock(after, old, []byte(shellBlock(f.kind, shellQuote(cli))))
		}
	}
	if !bytes.Equal(after, f.before) {
		f.after = after
	}
	return shellStatus{AppPath: bytes.Contains(after, []byte(appPathBegin)), Changed: f.after != nil}, nil
}

func withAppPath(data []byte, kind, cli string) ([]byte, error) {
	old, err := managedBlock(data, "path")
	if err != nil {
		return nil, err
	}
	if old == nil && kind == "login" && sourcesBashRC.Match(data) {
		return data, nil
	}
	return replaceManagedBlock(data, old, []byte(appPathBlock(cli))), nil
}
