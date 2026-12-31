//go:build !darwin

package executable

func extraCandidates(id string) []Tool { return nil }
