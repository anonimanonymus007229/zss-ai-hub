// Package catalogfile shares the location and access checks for the manager catalog.
package catalogfile

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func Root() (string, error) {
	root := os.Getenv("ZAI_HOME")
	if root == "" {
		configDir, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		root = filepath.Join(configDir, "zai")
	}
	return filepath.Abs(root)
}

// Escape query characters in the directory and keep Windows drive letters
// inside the path component of the URI.
func URI(path string) string {
	uri := url.URL{Scheme: "file", Path: "/" + strings.TrimPrefix(filepath.ToSlash(path), "/")}
	return uri.String()
}

func Private(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return fmt.Errorf("%s must be a private regular file", filepath.Base(path))
	}
	return nil
}
