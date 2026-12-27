package manager

import (
	"context"
	"database/sql"
	"time"
)

// SwitchPreview evaluates cached observations only. SwitchNext and automatic
// selection recheck the winning file before committing a change.
type SwitchPreview struct {
	Policy    SwitchPolicy `json:"policy"`
	Family    string       `json:"family,omitempty"`
	Active    string       `json:"active,omitempty"`
	Candidate string       `json:"candidate,omitempty"`
	Automatic bool         `json:"would_switch_automatically"`
	Reason    string       `json:"reason"`
}

func (m *Manager) PreviewSwitch(ctx context.Context) (SwitchPreview, error) {
	snapshot, err := m.DashboardSnapshot(ctx)
	return snapshot.Preview, err
}

// DashboardSnapshot pairs the cached switch decision with the profiles it
// evaluated. EligibleIDs includes every selectable standby, even those
// ranked after CandidateID. IDs stay stable across display name changes.
type DashboardSnapshot struct {
	AutoStart   bool
	Profiles    []Profile
	Preview     SwitchPreview
	CandidateID string
	EligibleIDs map[string]bool `json:"-"`
}

// DashboardSnapshot reads only catalog state. Use one read transaction and
// clock instant so expiring observations agree with the displayed candidate.
func (m *Manager) DashboardSnapshot(ctx context.Context) (DashboardSnapshot, error) {
	tx, err := m.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return DashboardSnapshot{}, err
	}
	defer tx.Rollback()
	return m.dashboardSnapshot(ctx, tx)
}

// DashboardWithLastSwitch reads the provider's latest committed switch and
// account state together so a concurrent switch cannot split the two views.
func (m *Manager) DashboardWithLastSwitch(ctx context.Context) (DashboardSnapshot, *SwitchEvent, error) {
	tx, err := m.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return DashboardSnapshot{}, nil, err
	}
	defer tx.Rollback()
	snapshot, err := m.dashboardSnapshot(ctx, tx)
	if err != nil {
		return DashboardSnapshot{}, nil, err
	}
	events, err := m.readSwitchHistory(ctx, tx, 1)
	if err != nil || len(events) == 0 {
		return snapshot, nil, err
	}
	return snapshot, &events[0], nil
}

func (m *Manager) dashboardSnapshot(ctx context.Context, tx *sql.Tx) (DashboardSnapshot, error) {
	autoStart, err := readAutoStart(ctx, tx)
	if err != nil {
		return DashboardSnapshot{}, err
	}
	s, err := m.profileSnapshot(ctx, tx, time.Now())
	if err != nil {
		return DashboardSnapshot{}, err
	}
	snapshot := DashboardSnapshot{
		AutoStart:   autoStart,
		Profiles:    s.profiles(),
		EligibleIDs: s.eligible,
	}
	preview := SwitchPreview{Policy: s.policy, Active: s.current.Name, Family: s.current.QuotaFamily}
	best := rankStandby(s.records, s.current.Name, s.policy.Strategy, func(r record) (SelectionQuota, bool) {
		if !s.eligible[r.ID] {
			return SelectionQuota{}, false
		}
		return r.standbyBalance(s.policy), true
	})
	if best >= 0 {
		preview.Candidate = s.records[best].Name
		snapshot.CandidateID = s.records[best].ID
	}
	preview.Reason, preview.Automatic = m.automaticTrigger(s.current, s.policy, s.now, s.relay)
	if preview.Automatic && preview.Candidate == "" {
		preview.Reason, preview.Automatic = "no_standby", false
	}
	snapshot.Preview = preview
	return snapshot, nil
}
