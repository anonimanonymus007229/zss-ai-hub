//go:build linux || darwin

package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"zss.local/zai/internal/manager/catalogfile"
)

var zaiShellConflict = regexp.MustCompile(`(?m)^[ \t]*(?:function[ \t]+zai(?:[ \t(]|$)|zai[ \t]*\([ \t]*\)|alias[ \t]+(?:-[a-zA-Z]+[ \t]+)?['"]?zai=)`)

type shellInspection struct {
	app, launcher string
	enabled, path string
	installed     bool
	wrapperIssues []string
	pathIssues    []string
}

func (report *doctorReport) checkShell(ctx context.Context, fix bool) {
	name := defaultShell()
	if name != "bash" && name != "zsh" {
		report.add("shell", "warning", "automatic shell repair supports Bash and Zsh")
		return
	}
	launcher, err := shellLauncher()
	if path, _ := os.Executable(); err != nil || launcher == "" || strings.Contains(path, "/AppTranslocation/") {
		report.add("shell", "error", "start the installed copy of ZAI before checking shell integration")
		return
	}
	report.inspectShell(ctx, name, appCLI(), launcher, fix)
}

func (report *doctorReport) inspectShell(ctx context.Context, name, app, launcher string, fix bool) {
	err := withShellFiles(name, fix, func(files []shellFile) error {
		s := shellInspection{app: app, launcher: launcher}
		for key, dest := range map[string]*string{"enabled": &s.enabled, "app_path": &s.path} {
			value, err := catalogfile.Setting(ctx, "shell."+name+"."+key)
			if err != nil || value != "" && value != "true" && value != "false" {
				level := "warning"
				if fix {
					level = "error"
				}
				report.add("shell", level, "cannot verify saved shell preferences. Startup files left alone.")
				return nil
			}
			*dest = value
		}
		for i := range files {
			if problem := s.plan(&files[i]); problem != "" {
				report.add("shell", "error", filepath.Base(files[i].path)+" — "+problem)
				return nil
			}
		}
		// A standalone copy from a build directory must not take over
		// an existing installation. The app's stable path is independent.
		if app == "" && len(s.wrapperIssues) != 0 {
			if same, err := currentCLIOnPath(); err == nil && !same {
				report.add("shell", "warning", "run doctor from the installed zai on PATH to verify the Codex function")
				return nil
			}
		}
		if fix && (len(s.wrapperIssues) != 0 || len(s.pathIssues) != 0) {
			backup, err := commitShellRepairs(ctx, files)
			if backup != "" {
				report.add("backup", "ok", "original startup files saved privately in ~/"+filepath.Base(backup))
			}
			if err != nil {
				report.add("shell", "error", "could not save and verify shell changes. Check permissions and retry.")
				return nil
			}
		}
		s.results(report, name, fix)
		return nil
	})
	if err != nil {
		report.add("shell", "error", "cannot access or lock shell startup files. Check HOME, ZDOTDIR and ownership.")
	}
}

func (s *shellInspection) plan(f *shellFile) string {
	var err error
	f.before, f.info, err = readShellFile(f.path)
	if err != nil || f.info != nil && f.info.Mode().Perm()&0022 != 0 {
		return "expected a readable startup file you own, without links or group or public write access"
	}
	if match := zaiShellConflict.FindIndex(f.before); match != nil {
		return fmt.Sprintf("line %d has a custom zai alias or function that can override PATH. Review it manually.", bytes.Count(f.before[:match[0]], []byte("\n"))+1)
	}
	after := f.before
	loginSourcesRC := f.kind == "login" && sourcesBashRC.Match(f.before)
	if s.enabled != "false" {
		old, python, err := inspectCodexBlock(f.before, f.kind)
		switch {
		case python:
			return pythonBashHint
		case errors.Is(err, errShellConflict):
			return codexConflictMessage(f.before, old)
		case errors.Is(err, errDuplicateBlocks):
			return "duplicate ZAI Codex blocks. Review the copies and keep one."
		case err != nil:
			return "edited or incomplete ZAI Codex block. Review its start and end markers."
		}
		if old != nil || s.enabled == "true" && !loginSourcesRC {
			s.installed = true
			launcher := s.launcher
			if s.app == "" && bytes.Contains(old, []byte("command "+quotedExecutable()+" _codex")) {
				launcher = quotedExecutable()
			}
			after = replaceManagedBlock(f.before, old, []byte(shellBlock(f.kind, launcher)))
			if !bytes.Equal(after, f.before) {
				var issue string
				switch {
				case old == nil:
					issue = "enabled Codex function is missing"
				case bytes.Contains(old, []byte("command zai _codex")) && s.app != "":
					issue = "Codex uses the first zai on PATH. Bind it to this app."
				default:
					issue = "Codex points to another ZAI executable"
					if bytes.Contains(old, []byte("command "+launcher+" _codex")) {
						issue = "Codex function has outdated line endings"
					}
				}
				s.wrapperIssues = append(s.wrapperIssues, filepath.Base(f.path)+" — "+issue)
			}
		}
	}
	if s.app == "" && bytes.Contains(f.before, []byte(appPathBegin)) {
		return "ZAI app integration found. Run the app's bundled zai doctor to check this file."
	}
	if s.app != "" && s.path != "false" {
		next, err := withAppPath(after, f.kind, s.app)
		if errors.Is(err, errDuplicateBlocks) {
			return "duplicate Z AI Hub PATH blocks. Review the copies and keep one."
		}
		if err != nil {
			return "edited or incomplete Z AI Hub PATH block. Review its start and end markers."
		}
		if !bytes.Equal(next, after) {
			issue := "saved app PATH entry is outdated"
			if !bytes.Contains(after, []byte(appPathBegin)) {
				issue = "app PATH entry missing"
			}
			s.pathIssues = append(s.pathIssues, filepath.Base(f.path)+" — "+issue)
			after = next
		}
	}
	if !bytes.Equal(after, f.before) {
		f.after = after
	}
	return ""
}

// Give a useful location without including shell text (which may contain keys).
func codexConflictMessage(data, managed []byte) string {
	if managed != nil {
		data = bytes.Replace(data, managed, bytes.Repeat([]byte("\n"), bytes.Count(managed, []byte("\n"))), 1)
	}
	match := shellConflict.FindIndex(data)
	if match == nil {
		return "review the old codex-cli-manager markers before running zai enable shell."
	}
	kind := "function"
	switch word := strings.TrimSpace(string(data[match[0]:match[1]])); {
	case strings.HasPrefix(word, "alias"):
		kind = "alias"
	case strings.HasPrefix(word, "source"), strings.HasPrefix(word, "."):
		kind = "shell initializer"
	}
	return fmt.Sprintf("line %d has another codex %s. Review it before running zai enable shell.", bytes.Count(data[:match[0]], []byte("\n"))+1, kind)
}

func (s *shellInspection) results(report *doctorReport, name string, fix bool) {
	switch {
	case s.enabled == "false":
		report.add("shell", "ok", name+" Codex integration disabled by preference")
	case !s.installed:
		report.add("shell", "warning", name+" Codex function absent. Run zai enable shell to install it.")
	case len(s.wrapperIssues) != 0 && fix:
		report.add("shell", "fixed", name+" Codex function repaired. Open a new terminal.")
	case len(s.wrapperIssues) != 0:
		report.fixable("shell", "error", strings.Join(s.wrapperIssues, "  "))
	default:
		report.add("shell", "ok", name+" managed Codex function verified")
	}
	if s.app != "" && s.path != "false" {
		switch {
		case len(s.pathIssues) != 0 && fix:
			report.add("app_path", "fixed", "saved app PATH repaired. Open a new terminal.")
		case len(s.pathIssues) != 0:
			report.fixable("app_path", "error", strings.Join(s.pathIssues, "  "))
		default:
			report.add("app_path", "ok", "installed app is in the saved PATH block")
		}
	}
}
