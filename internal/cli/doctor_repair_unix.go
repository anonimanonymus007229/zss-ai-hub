//go:build linux || darwin

package cli

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
)

// The caller holds the home lock. Back up every original before replacing
// any file. Startup files may contain secrets, so never put them in reports.
func commitShellRepairs(ctx context.Context, files []shellFile) (string, error) {
	var backup string
	for _, f := range files {
		if f.after == nil || f.info == nil {
			continue
		}
		if backup == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", err
			}
			backup, err = os.MkdirTemp(home, ".zai-doctor-")
			if err != nil {
				return "", err
			}
		}
		path := filepath.Join(backup, filepath.Base(f.path))
		if err := writeShellFile(ctx, path, nil, nil, f.before); err != nil {
			return "", err
		}
	}
	for i, f := range files {
		if f.after == nil {
			continue
		}
		if err := writeShellFile(ctx, f.path, f.info, f.before, f.after); err != nil {
			return backup, errors.Join(err, restoreShellFiles(context.WithoutCancel(ctx), files[:i]))
		}
		got, _, err := readShellFile(f.path)
		if err != nil || !bytes.Equal(got, f.after) {
			return backup, errors.Join(errShellFile, restoreShellFiles(context.WithoutCancel(ctx), files[:i+1]))
		}
	}
	return backup, nil
}

// Never undo an intervening editor change when rolling back a partial repair.
func restoreShellFiles(ctx context.Context, files []shellFile) error {
	var result error
	for _, f := range files {
		if f.after == nil {
			continue
		}
		got, current, err := readShellFile(f.path)
		switch {
		case err != nil || current == nil || !bytes.Equal(got, f.after):
			err = errShellFile
		case f.info == nil:
			err = os.Remove(f.path)
		default:
			err = writeShellFile(ctx, f.path, current, f.after, f.before)
		}
		result = errors.Join(result, err)
	}
	return result
}
