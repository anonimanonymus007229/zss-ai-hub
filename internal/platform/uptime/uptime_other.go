//go:build !linux && !darwin && !windows

package uptime

func bootID() string               { return "" }
func uptimeMillis() (int64, error) { return 0, nil }
