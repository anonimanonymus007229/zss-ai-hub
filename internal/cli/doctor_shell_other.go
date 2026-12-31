//go:build !linux && !darwin

package cli

import "context"

func (report *doctorReport) checkShell(_ context.Context, _ bool) {
	report.add("shell", "info", "automatic Codex shell repair is available on Linux and macOS")
}
