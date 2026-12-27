package manager

import (
	"iter"
	"slices"
	"sort"
)

func rankStandby(records []record, current, strategy string, quota func(record) (SelectionQuota, bool)) int {
	for i := range standbyOrder(records, current, strategy, quota) {
		return i
	}
	return -1
}

// Selection takes the first result. Scheduling projects one pass through
// the same name-ordered roster, without predicting future consumption.
func standbyOrder(records []record, current, strategy string, quota func(record) (SelectionQuota, bool)) iter.Seq[int] {
	return func(yield func(int) bool) {
		cursor := current
		for _, priority := range []bool{true, false} {
			if strategy == "flat" || strategy == "round-robin" {
				// Wrap within each group. The last marked profile becomes
				// the starting point for ordinary profiles.
				start := sort.Search(len(records), func(i int) bool { return records[i].Name > cursor })
				for offset := range records {
					i := (start + offset) % len(records)
					if records[i].Priority != priority {
						continue
					}
					if _, ok := quota(records[i]); ok {
						cursor = records[i].Name
						if !yield(i) {
							return
						}
					}
				}
				continue
			}
			var weekly, other []standbyCandidate
			for i, r := range records {
				if r.Priority != priority {
					continue
				}
				q, ok := quota(r)
				if !ok {
					continue
				}
				// Eligibility may use a combined balance. Break ranking ties
				// with the requested family's short window only.
				if q.ShortRemaining != nil {
					q.Remaining = q.ShortRemaining
				}
				if q.WeeklyRemaining != nil {
					weekly = append(weekly, standbyCandidate{i, q})
				} else {
					other = append(other, standbyCandidate{i, q})
				}
			}
			sort.SliceStable(weekly, func(i, j int) bool { return smartWeeklyBetter(weekly[i], weekly[j]) })
			for _, c := range weekly {
				if !yield(c.index) {
					return
				}
			}
			// The short-only cutoff depends on the best remaining balance.
			for len(other) > 0 {
				i := rankSmartShort(other)
				if !yield(other[i].index) {
					return
				}
				other = slices.Delete(other, i, i+1)
			}
		}
	}
}

type standbyCandidate struct {
	index int
	quota SelectionQuota
}

func smartWeeklyBetter(a, b standbyCandidate) bool {
	candidate, current := a.quota, b.quota
	if current.WeeklyRemaining == nil || *candidate.WeeklyRemaining > *current.WeeklyRemaining {
		return true
	}
	if *candidate.WeeklyRemaining < *current.WeeklyRemaining {
		return false
	}
	if candidate.Remaining != nil && (current.Remaining == nil || *candidate.Remaining > *current.Remaining) {
		return true
	}
	if candidate.Remaining == nil || current.Remaining == nil || *candidate.Remaining != *current.Remaining {
		return false
	}
	if candidate.WeeklyResetAt != nil || current.WeeklyResetAt != nil {
		if candidate.WeeklyResetAt == nil {
			return false
		}
		if current.WeeklyResetAt == nil || candidate.WeeklyResetAt.Before(*current.WeeklyResetAt) {
			return true
		}
		if !candidate.WeeklyResetAt.Equal(*current.WeeklyResetAt) {
			return false
		}
	}
	return a.index < b.index
}

func rankSmartShort(candidates []standbyCandidate) int {
	best := -1
	for i, c := range candidates {
		if c.quota.Remaining != nil && (best < 0 || candidates[best].quota.Remaining == nil || *c.quota.Remaining > *candidates[best].quota.Remaining) {
			best = i
		}
	}
	if best < 0 {
		return 0
	}
	cutoff := *candidates[best].quota.Remaining - 10
	for i, c := range candidates {
		if c.quota.Remaining == nil || *c.quota.Remaining < cutoff || c.quota.ResetAt == nil {
			continue
		}
		b := candidates[best]
		if b.quota.ResetAt == nil || c.quota.ResetAt.Before(*b.quota.ResetAt) ||
			(c.quota.ResetAt.Equal(*b.quota.ResetAt) && (*c.quota.Remaining > *b.quota.Remaining ||
				(*c.quota.Remaining == *b.quota.Remaining && i < best))) {
			best = i
		}
	}
	return best
}
