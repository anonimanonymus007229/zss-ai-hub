//go:build linux || darwin

package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"golang.org/x/sys/unix"
)

const (
	bashBegin = "# >>> zai bash >>>"
	bashEnd   = "# <<< zai bash <<<"
	bashInit  = bashBegin + "\n" + `function codex {
    command zai _codex "$@"
}
` + bashEnd + "\n"
	bashBlock = "\n" + bashInit // Keep the separator reversible even without a final newline.
	// Match the exact block written by codex-cli-manager's Bash installer.
	// A hand-edited wrapper or an alias must still stop the migration.
	pythonBashBlock = `
# >>> codex-cli-manager bash >>>
function codex {
    command codex-cli-manager codex "$@"
}
# <<< codex-cli-manager bash <<<
`
	pythonBashHint = "The codex function in ~/.bashrc uses codex-cli-manager. To switch it to ZAI, run zai enable bash --replace-codex-cli-manager."
)

var (
	shellConflict    = regexp.MustCompile(`(?m)^[ \t]*(?:function[ \t]+codex(?:[ \t(]|$)|codex[ \t]*\([ \t]*\)|alias[ \t]+(?:-[a-zA-Z]+[ \t]+)?['"]?codex=|(?:source|\.)[ \t]+<\((?:zai status (?:bash|shell) --init|codex-cli-manager shell init bash)\))`)
	errShellConflict = errors.New("another codex wrapper or alias exists in your shell startup file, review it before configuring ZAI")
	errShellMarkers  = errors.New("edited or duplicate ZAI markers, review the shell wrapper before retrying")
)

type shellStatus struct {
	Name      string `json:"name,omitempty"`
	Installed bool   `json:"installed"`
	Changed   bool   `json:"changed"`
	Conflict  string `json:"conflict,omitempty"`
	AppPath   bool   `json:"app_path,omitempty"`
}

// Login Bash reads only the first available profile. Do not shadow an
// existing .profile or source a user's entire .bashrc from a login shell.
func shellBlock(kind, launcher string) string {
	block := bashBlock
	switch kind {
	case "zsh":
		block = strings.ReplaceAll(block, "zai bash", "zai zsh")
	case "login":
		block = `
# >>> zai bash login >>>
if [ -n "${BASH_VERSION-}" ]; then
    case $- in
        *i*) codex() { command zai _codex "$@"; } ;;
    esac
fi
# <<< zai bash login <<<
`
	}
	return strings.Replace(block, "command zai ", "command "+launcher+" ", 1)
}

type shellFile struct {
	path, kind    string
	info          os.FileInfo
	before, after []byte
}

func (f *shellFile) plan(command, launcher string, replacePython bool) (shellStatus, error) {
	var err error
	f.before, f.info, err = readShellFile(f.path)
	if err != nil {
		return shellStatus{}, err
	}
	existing, python, err := inspectCodexBlock(f.before, f.kind)
	if err != nil {
		return shellStatus{}, err
	}
	installed := existing != nil
	block := []byte(shellBlock(f.kind, launcher))
	if python {
		if command == "status" {
			return shellStatus{Conflict: "codex-cli-manager"}, nil
		}
		if command != "enable" || !replacePython {
			return shellStatus{}, errors.New(pythonBashHint)
		}
	}
	if command == "status" || installed == (command == "enable") {
		return shellStatus{Installed: installed}, nil
	}
	switch {
	case python:
		f.after = bytes.Replace(f.before, []byte(pythonBashBlock), block, 1)
	case command == "enable":
		if f.kind == "login" && sourcesBashRC.Match(f.before) {
			return shellStatus{}, nil
		}
		f.after = append(bytes.Clone(f.before), block...)
	default:
		f.after = bytes.Replace(f.before, existing, nil, 1)
	}
	return shellStatus{Installed: !installed, Changed: true}, nil
}

func configureShellFiles(ctx context.Context, name, command string, replacePython bool) (shellStatus, error) {
	launcher, err := shellLauncher()
	if err != nil {
		return shellStatus{}, err
	}
	return configureShellBlocks(ctx, name, command != "status", func(f *shellFile) (shellStatus, error) {
		status, err := f.plan(command, launcher, replacePython)
		if cli := appCLI(); cli != "" && command == "status" {
			path, pathErr := managedBlock(f.before, "path")
			if err == nil {
				err = pathErr
			}
			status.AppPath = path != nil && bytes.Equal(bytes.TrimPrefix(path, []byte("\n")), []byte(appPathBlock(cli)[1:]))
		}
		return status, err
	})
}

// Never evaluate a user's startup scripts. Check every target before the
// first write, and leave the operation retryable after an interrupted update.
func configureShellBlocks(ctx context.Context, name string, write bool, plan func(*shellFile) (shellStatus, error)) (shellStatus, error) {
	var result shellStatus
	err := withShellFiles(name, write, func(files []shellFile) error {
		for i := range files {
			status, err := plan(&files[i])
			if err != nil {
				return err
			}
			if i == 0 {
				result = status
			} else if status.Changed {
				result.Changed = true
			}
		}
		for _, file := range files {
			if file.after != nil {
				if err := writeShellFile(ctx, file.path, file.info, file.before, file.after); err != nil {
					return err
				}
			}
		}
		return nil
	})
	return result, err
}

// Hold the home lock across planning and committing every startup file.
func withShellFiles(name string, write bool, edit func([]shellFile) error) error {
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) {
		return errors.New("set HOME to an absolute path before configuring your shell")
	}
	if write {
		dir, err := os.Open(home)
		if err != nil {
			return errors.New("cannot open home directory for shell configuration")
		}
		defer dir.Close()
		if unix.Flock(int(dir.Fd()), unix.LOCK_EX|unix.LOCK_NB) != nil {
			return errors.New("cannot lock home directory for shell configuration, retry later")
		}
	}
	files, err := shellFiles(home, name)
	if err != nil {
		return err
	}
	return edit(files)
}
