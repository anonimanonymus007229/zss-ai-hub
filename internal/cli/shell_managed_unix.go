//go:build linux || darwin

package cli

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
)

var errDuplicateBlocks = fmt.Errorf("duplicate ZAI shell blocks: %w", errShellMarkers)

// Read the literal launcher from a previous installation without evaluating
// shell syntax. Accept it only if regenerating the entire block reproduces it.
func managedBlock(data []byte, kind string) ([]byte, error) {
	begin, end := "# >>> zai bash", "# <<< zai bash"
	command, suffix := "command ", ` _codex "$@"`
	switch kind {
	case "zsh":
		begin, end = "# >>> zai zsh", "# <<< zai zsh"
	case "login":
		suffix += "; } ;;"
	case "path":
		begin, end = appPathBegin, appPathEnd
		command, suffix = "if [ -x ", " ]; then"
	}
	start, finish := bytes.Index(data, []byte(begin)), bytes.Index(data, []byte(end))
	if start == -1 && finish == -1 {
		return nil, nil
	}
	if bytes.Count(data, []byte(begin)) > 1 || bytes.Count(data, []byte(end)) > 1 {
		return nil, errDuplicateBlocks
	}
	if start < 0 || finish <= start || start > 0 && data[start-1] != '\n' {
		return nil, errShellMarkers
	}
	if start > 0 {
		start-- // include the separator added by the installer
	}
	if n := bytes.IndexByte(data[finish:], '\n'); n >= 0 {
		finish += n + 1
	} else {
		finish = len(data)
	}
	block := data[start:finish]
	text := strings.ReplaceAll(string(block), "\r\n", "\n")
	text = "\n" + strings.TrimSuffix(strings.TrimPrefix(text, "\n"), "\n") + "\n"
	_, tail, found := strings.Cut(text, command)
	line, _, _ := strings.Cut(tail, "\n")
	launcher, ok := strings.CutSuffix(line, suffix)
	if !found || !ok {
		return nil, errShellMarkers
	}
	path := strings.ReplaceAll(strings.TrimSuffix(strings.TrimPrefix(launcher, "'"), "'"), "'\\''", "'")
	if launcher != "zai" && launcher != quotedExecutable() &&
		(!filepath.IsAbs(path) || filepath.Base(path) != "zai" ||
			strings.ContainsAny(path, "\r\n\x00") || shellQuote(path) != launcher) {
		return nil, errShellMarkers
	}
	want := shellBlock(kind, launcher)
	if kind == "path" {
		if !strings.HasSuffix(path, ".app/Contents/MacOS/zai") {
			return nil, errShellMarkers
		}
		want = appPathBlock(path)
	}
	if text != want {
		return nil, errShellMarkers
	}
	return block, nil
}

// A block at byte zero has no separator. Keep everything outside it intact.
func replaceManagedBlock(data, old, block []byte) []byte {
	if old == nil {
		return append(bytes.Clone(data), block...)
	}
	if old[0] != '\n' {
		block = bytes.TrimPrefix(block, []byte("\n"))
	}
	return bytes.Replace(data, old, block, 1)
}

func inspectCodexBlock(data []byte, kind string) (block []byte, python bool, err error) {
	block, err = managedBlock(data, kind)
	if err != nil {
		return nil, false, err
	}
	remaining := data
	if block != nil {
		remaining = bytes.Replace(data, block, []byte("\n"), 1)
	} else if kind == "bash" && bytes.Contains(data, []byte(pythonBashBlock)) {
		python = true
		remaining = bytes.Replace(data, []byte(pythonBashBlock), []byte("\n"), 1)
	}
	// The independent AGY integration can share this startup file. A
	// mismatched shell or an unknown marker still needs manual review.
	if bytes.Contains(bytes.ReplaceAll(remaining, []byte(agyBegin), nil), []byte("# >>> zai ")) ||
		bytes.Contains(bytes.ReplaceAll(remaining, []byte(agyEnd), nil), []byte("# <<< zai ")) {
		return nil, false, errShellMarkers
	}
	if bytes.Contains(remaining, []byte("codex-cli-manager bash >>>")) ||
		bytes.Contains(remaining, []byte("codex-cli-manager bash <<<")) || shellConflict.Match(remaining) {
		return block, false, errShellConflict
	}
	return block, python, nil
}
