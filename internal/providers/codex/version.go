package codex

import (
	"context"
	"zss.local/zai/internal/providers/executable"
)

// Version never opens the user's Codex home or forwards arbitrary output.
func (Adapter) Version(ctx context.Context) (string, error) {
	tool, err := executable.Lookup(executable.Codex)
	if err != nil {
		return "", err
	}
	return tool.CheckVersion(ctx, executable.Codex)
}
