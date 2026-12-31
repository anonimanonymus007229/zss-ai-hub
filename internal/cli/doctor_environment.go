package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"

	"zss.local/zai/internal/diagnostics"
	"zss.local/zai/internal/manager/catalogfile"
	"zss.local/zai/internal/providers/codex"
	"zss.local/zai/internal/providers/executable"
)

// Compare file identities so a symlink to this binary counts as a match.
// Do not run an unknown copy of zai or print either installation path.
func (report *doctorReport) checkCLIPath() {
	report.add("zai", "ok", "ZAI "+diagnostics.Version)
	switch same, err := currentCLIOnPath(); {
	case errors.Is(err, exec.ErrNotFound):
		report.add("path", "warning", "this process cannot find zai on PATH. Check again in a new terminal.")
	case err != nil:
		report.add("path", "warning", "could not compare this CLI with zai on PATH")
	case !same:
		report.add("path", "warning", "PATH selects a different ZAI executable. Check command order in a new terminal.")
	default:
		report.add("path", "ok", "PATH selects this ZAI executable")
	}
}

func currentCLIOnPath() (bool, error) {
	path, err := exec.LookPath("zai")
	if err != nil {
		return false, err
	}
	self, err := os.Executable()
	if err != nil {
		return false, err
	}
	current, err := os.Stat(self)
	if err != nil {
		return false, err
	}
	found, err := os.Stat(path)
	return err == nil && os.SameFile(current, found), err
}

func (report *doctorReport) checkCodex(ctx context.Context) {
	tool, err := executable.Lookup(executable.Codex)
	if err != nil {
		report.add("codex", "error", "cannot find Codex. Install it or choose the executable in Settings > Providers.")
		return
	}
	version, err := tool.CheckVersion(ctx, executable.Codex)
	if err != nil {
		report.add("codex", "error", "Codex failed its version check. Check Node for npm installs and run zai providers --detect.")
		return
	}
	report.add("codex", "ok", "Codex "+version)
	// Method may have come from a saved setting. Only print known labels.
	source := "configured executable"
	switch tool.Method {
	case "NVM", "Homebrew", "PATH":
		source = tool.Method
	case "manual":
		source = "your selected executable"
	case "home":
		source = "your home directory"
	}
	if tool.Runtime != "" {
		source += " with Node.js"
	}
	report.add("launcher", "ok", "Codex found via "+source)
}

func (report *doctorReport) checkCodexHome(ctx context.Context, fix bool) {
	home, err := catalogfile.Setting(ctx, "codex.working_home")
	if err != nil {
		report.add("codex_home", "warning", "cannot read the working home setting")
		return
	}
	if home == "" {
		home, err = (codex.Adapter{}).DefaultHome()
	}
	if err != nil || !filepath.IsAbs(home) {
		report.add("codex_home", "error", "check the Codex working home and CODEX_HOME")
		return
	}
	info, err := os.Stat(home)
	if errors.Is(err, os.ErrNotExist) {
		// A configured location may be an unmounted drive. Only create the
		// default directory, never its parents or a credential file.
		user, userErr := os.UserHomeDir()
		if userErr != nil || home != filepath.Join(user, ".codex") {
			report.add("codex_home", "warning", "custom working home missing. Check its location before launch.")
			return
		}
		if !fix {
			report.fixable("codex_home", "warning", "default working home missing. ZAI can create it now or at launch.")
			return
		}
		if ctx.Err() != nil || os.Mkdir(home, 0700) != nil || !directoryAccess(home) {
			report.add("codex_home", "error", "cannot create the default Codex home. Check permissions.")
			return
		}
		report.add("codex_home", "fixed", "created the private default Codex home")
		return
	}
	if err != nil || !info.IsDir() || !directoryAccess(home) {
		report.add("codex_home", "error", "working home is inaccessible. Check its location and permissions.")
		return
	}
	report.add("codex_home", "ok", "working home is accessible")
}
