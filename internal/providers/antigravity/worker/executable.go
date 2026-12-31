package worker

import "zss.local/zai/internal/providers/executable"

// NativeExecutable locates the CLI used by private workers, probes and login.
func NativeExecutable() (string, error) {
	tool, err := executable.Lookup(executable.AGY)
	return tool.Path, err
}
