package executable

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

// Finder and LaunchServices do not run the interactive shell's nvm setup.
// Inspect only the user's installed Node releases. Never source a shell
// profile, read a project's .nvmrc or install an npm package.
type installation struct {
	bin      string
	priority int
	parts    []int
}

func nvmInstalls() []installation {
	root := os.Getenv("NVM_DIR")
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil
		}
		root = filepath.Join(home, ".nvm")
	}
	if !filepath.IsAbs(root) {
		return nil
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil || strings.ContainsAny(root, ":\r\n") {
		return nil
	}
	versions := filepath.Join(root, "versions", "node")
	for _, dir := range []string{root, filepath.Dir(versions), versions} {
		if !safeNVMDir(dir) {
			return nil
		}
	}
	entries, err := os.ReadDir(versions)
	if err != nil {
		return nil
	}
	current, _ := filepath.EvalSymlinks(filepath.Join(root, "current"))
	preferred := nvmDefault(root)
	var available []installation
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || !strings.HasPrefix(name, "v") {
			continue
		}
		parts := nodeNumbers(name[1:])
		if len(parts) != 3 {
			continue
		}
		dir := filepath.Join(versions, name)
		bin := filepath.Join(dir, "bin")
		if !safeNVMDir(dir) || !safeNVMDir(bin) || !nvmExecutable(dir, "codex") || !nvmExecutable(dir, "node") {
			continue
		}
		priority := 0
		if bin == os.Getenv("NVM_BIN") {
			priority = 3
		} else if dir == current {
			priority = 2
		} else if len(preferred) != 0 && slices.Equal(parts[:len(preferred)], preferred) {
			priority = 1
		}
		available = append(available, installation{bin, priority, parts})
	}
	slices.SortFunc(available, func(a, b installation) int {
		if a.priority != b.priority {
			return b.priority - a.priority
		}
		return slices.Compare(b.parts, a.parts)
	})
	return available
}

func nodeNumbers(s string) []int {
	fields := strings.Split(s, ".")
	if len(fields) > 3 {
		return nil
	}
	var result []int
	for _, f := range fields {
		n, err := strconv.ParseUint(f, 10, 32)
		if err != nil {
			return nil
		}
		result = append(result, int(n))
	}
	return result
}

func nvmDefault(root string) []int {
	alias := filepath.Join(root, "alias", "default")
	info, err := os.Lstat(alias)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64 {
		return nil
	}
	raw, err := os.ReadFile(alias)
	if err != nil {
		return nil
	}
	return nodeNumbers(strings.TrimPrefix(strings.TrimSpace(string(raw)), "v"))
}

func safeNVMDir(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.IsDir() && ownedByUser(info) && info.Mode().Perm()&0022 == 0
}

func nvmExecutable(dir, name string) bool {
	path, err := filepath.EvalSymlinks(filepath.Join(dir, "bin", name))
	if err != nil || !strings.HasPrefix(path, dir+"/") {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || !ownedByUser(info) ||
		info.Mode().Perm()&0100 == 0 || info.Mode().Perm()&0022 != 0 {
		return false
	}
	for parent := filepath.Dir(path); parent != dir; parent = filepath.Dir(parent) {
		if !safeNVMDir(parent) {
			return false
		}
	}
	return true
}

func ownedByUser(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Uid == uint32(os.Geteuid())
}

func extraCandidates(id string) []Tool {
	var out []Tool
	if id == Codex {
		for _, install := range nvmInstalls() {
			bin := install.bin
			out = append(out, Tool{Path: filepath.Join(bin, "codex"), Runtime: filepath.Join(bin, "node"), Method: "NVM"})
		}
	}
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		dirs := []string{".local/bin", "bin"}
		if id == AGY {
			dirs = append(dirs, ".antigravity/antigravity/bin")
		} else {
			dirs = append(dirs, ".npm-global/bin", ".npm/bin")
		}
		for _, dir := range dirs {
			out = append(out, Tool{Path: filepath.Join(home, dir, name(id)), Method: "home"})
		}
	}
	for _, dir := range []string{"/opt/homebrew/bin", "/usr/local/bin"} {
		out = append(out, Tool{Path: filepath.Join(dir, name(id)), Method: "Homebrew"})
	}
	return out
}
