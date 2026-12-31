// Package uptime supplies elapsed time shared by processes on the same boot.
package uptime

import "sync"

var currentBoot = sync.OnceValue(bootID)

// Now returns the OS boot identifier and milliseconds since boot, including
// sleep. An empty ID means a persisted reading cannot safely be compared.
func Now() (string, int64) {
	id := currentBoot()
	if id == "" {
		return "", 0
	}
	ms, err := uptimeMillis()
	if err != nil || ms < 0 {
		return "", 0
	}
	return id, ms
}
