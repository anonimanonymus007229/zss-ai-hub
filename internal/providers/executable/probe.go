package executable

import (
	"context"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"time"
)

var codexVersion = regexp.MustCompile(`(?i)^codex(?:-cli)?[ \t]+([0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5})(?:[-+][A-Za-z0-9.-]{1,48})?$`)
var agyVersion = regexp.MustCompile(`(?i)^(?:(?:agy|antigravity)(?: cli)?[ \t]+)?v?([0-9]{1,5}\.[0-9]{1,5}\.[0-9]{1,5})(?:[-+][A-Za-z0-9.-]{1,48})?$`)

type versionOutput []byte

func (v *versionOutput) Write(p []byte) (int, error) {
	if len(*v)+len(p) > 128 {
		return 0, io.ErrShortWrite
	}
	*v = append(*v, p...)
	return len(p), nil
}

// Version checks use a disposable working directory and an allowlisted
// environment. Ignore stderr and never forward unrecognized stdout.
func (t Tool) CheckVersion(ctx context.Context, id string) (string, error) {
	home, err := os.MkdirTemp("", "zai-version-")
	if err != nil {
		return "", errors.New("cannot create an isolated test home")
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	cmd := t.Command(ctx, "--version")
	cmd.Dir = home
	for _, key := range []string{"HOME", "CODEX_HOME", "USERPROFILE", "LOCALAPPDATA", "APPDATA", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "TMPDIR", "TMP", "TEMP"} {
		cmd.Env = append(cmd.Env, key+"="+home)
	}
	for _, key := range []string{"PATH", "SystemRoot", "WINDIR", "PATHEXT", "COMSPEC"} {
		if v, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	var output versionOutput
	cmd.Stdout = &output
	cmd.WaitDelay = 500 * time.Millisecond
	if err := cmd.Run(); err != nil {
		return "", ErrInvalid
	}
	pattern := codexVersion
	if id == AGY {
		pattern = agyVersion
	}
	match := pattern.FindStringSubmatch(strings.TrimSpace(string(output)))
	if match == nil {
		return "", ErrInvalid
	}
	return match[1], nil
}
