package store

import (
	"context"
	"time"

	"github.com/oraclepython/mooring/internal/store/ent"
	"github.com/oraclepython/mooring/internal/store/ent/mooringsetting"
)

// mooringSettingsID is the fixed id of the single settings row.
const mooringSettingsID = "mooring"

// MooringSettings are Mooring's own tunables (one row). Version 0 means no row is stored.
type MooringSettings struct {
	ImpactNotes                         bool
	PageSize                            int
	TimeDisplay                         string
	SessionIdleMinutes                  int
	SessionMaxHours                     int
	DriftSafetyPoll                     bool
	DriftSafetyPollSeconds              int
	RestartWaitSeconds                  int
	LeasesStaleMinutes                  int
	DNSWrites                           bool
	DNSSweepHours                       int
	HistoryDays, LeaseHistoryDays       int
	AuditRetentionDays, AuditPruneHours int
	LeasesDebounceMs                    int
	LeasesSafetyNetSeconds              int
	// The retention of deployments (leg 27): 0 switches Days or MaxMonths off.
	DeploymentDays, DeploymentKeep, DeploymentMaxMonths int
	Version                                             int64
	UpdatedAt                                           time.Time
}

// DefaultMooringSettings are the settings of a store without a row.
func DefaultMooringSettings() MooringSettings {
	return MooringSettings{ImpactNotes: true, PageSize: 25, TimeDisplay: "local", SessionIdleMinutes: 30,
		SessionMaxHours: 12, DriftSafetyPoll: true, DriftSafetyPollSeconds: 60, RestartWaitSeconds: 30,
		LeasesStaleMinutes: 12, DNSWrites: false, DNSSweepHours: 24, HistoryDays: 180, LeaseHistoryDays: 90,
		AuditRetentionDays: 365, AuditPruneHours: 24, LeasesDebounceMs: 2000, LeasesSafetyNetSeconds: 300,
		DeploymentDays: 30, DeploymentKeep: 10, DeploymentMaxMonths: 6}
}

func fromMooringSetting(r *ent.MooringSetting) MooringSettings {
	return MooringSettings{ImpactNotes: r.ImpactNotes, PageSize: r.PageSize, TimeDisplay: r.TimeDisplay,
		SessionIdleMinutes: r.SessionIdleMinutes, SessionMaxHours: r.SessionMaxHours,
		DriftSafetyPoll: r.DriftSafetyPoll, DriftSafetyPollSeconds: r.DriftSafetyPollSeconds,
		RestartWaitSeconds: r.RestartWaitSeconds, LeasesStaleMinutes: r.LeasesStaleMinutes,
		DNSWrites: r.DNSWrites, DNSSweepHours: r.DNSSweepHours, HistoryDays: r.HistoryDays,
		LeaseHistoryDays: r.LeaseHistoryDays, AuditRetentionDays: r.AuditRetentionDays,
		AuditPruneHours: r.AuditPruneHours, LeasesDebounceMs: r.LeasesDebounceMs,
		LeasesSafetyNetSeconds: r.LeasesSafetyNetSeconds,
		DeploymentDays:         r.DeploymentDays, DeploymentKeep: r.DeploymentKeep, DeploymentMaxMonths: r.DeploymentMaxMonths, Version: r.Version, UpdatedAt: r.UpdatedAt.UTC()}
}

// MooringSettingsGet returns the stored settings, the defaults when none.
func (s *SQLite) MooringSettingsGet(ctx context.Context) (MooringSettings, error) {
	r, err := s.client.MooringSetting.Get(ctx, mooringSettingsID)
	if ent.IsNotFound(err) {
		return DefaultMooringSettings(), nil
	}
	if err != nil {
		return MooringSettings{}, err
	}
	return fromMooringSetting(r), nil
}

// MooringSettingsPut stores in as version ifVersion+1; ErrStale unless the stored Version is ifVersion.
func (s *SQLite) MooringSettingsPut(ctx context.Context, in MooringSettings, ifVersion int64) (MooringSettings, error) {
	var out MooringSettings
	err := s.tx(ctx, func(tx *ent.Tx) error {
		now := time.Now().UTC()
		r, err := tx.MooringSetting.Query().Where(mooringsetting.ID(mooringSettingsID)).Only(ctx)
		switch {
		case ent.IsNotFound(err):
			if ifVersion != 0 {
				return ErrStale
			}
			r, err = tx.MooringSetting.Create().SetID(mooringSettingsID).
				SetImpactNotes(in.ImpactNotes).SetPageSize(in.PageSize).SetTimeDisplay(in.TimeDisplay).
				SetSessionIdleMinutes(in.SessionIdleMinutes).SetSessionMaxHours(in.SessionMaxHours).
				SetDriftSafetyPoll(in.DriftSafetyPoll).SetDriftSafetyPollSeconds(in.DriftSafetyPollSeconds).
				SetRestartWaitSeconds(in.RestartWaitSeconds).SetLeasesStaleMinutes(in.LeasesStaleMinutes).
				SetDNSWrites(in.DNSWrites).SetDNSSweepHours(in.DNSSweepHours).SetHistoryDays(in.HistoryDays).
				SetLeaseHistoryDays(in.LeaseHistoryDays).SetAuditRetentionDays(in.AuditRetentionDays).
				SetAuditPruneHours(in.AuditPruneHours).
				SetLeasesDebounceMs(in.LeasesDebounceMs).SetLeasesSafetyNetSeconds(in.LeasesSafetyNetSeconds).
				SetDeploymentDays(in.DeploymentDays).SetDeploymentKeep(in.DeploymentKeep).SetDeploymentMaxMonths(in.DeploymentMaxMonths).SetVersion(1).SetUpdatedAt(now).Save(ctx)
		case err != nil:
			return err
		default:
			if r.Version != ifVersion {
				return ErrStale
			}
			r, err = r.Update().
				SetImpactNotes(in.ImpactNotes).SetPageSize(in.PageSize).SetTimeDisplay(in.TimeDisplay).
				SetSessionIdleMinutes(in.SessionIdleMinutes).SetSessionMaxHours(in.SessionMaxHours).
				SetDriftSafetyPoll(in.DriftSafetyPoll).SetDriftSafetyPollSeconds(in.DriftSafetyPollSeconds).
				SetRestartWaitSeconds(in.RestartWaitSeconds).SetLeasesStaleMinutes(in.LeasesStaleMinutes).
				SetDNSWrites(in.DNSWrites).SetDNSSweepHours(in.DNSSweepHours).SetHistoryDays(in.HistoryDays).
				SetLeaseHistoryDays(in.LeaseHistoryDays).SetAuditRetentionDays(in.AuditRetentionDays).
				SetAuditPruneHours(in.AuditPruneHours).
				SetLeasesDebounceMs(in.LeasesDebounceMs).SetLeasesSafetyNetSeconds(in.LeasesSafetyNetSeconds).
				SetDeploymentDays(in.DeploymentDays).SetDeploymentKeep(in.DeploymentKeep).SetDeploymentMaxMonths(in.DeploymentMaxMonths).SetVersion(ifVersion + 1).SetUpdatedAt(now).Save(ctx)
		}
		if err != nil {
			return err
		}
		out = fromMooringSetting(r)
		return nil
	})
	if err != nil {
		return MooringSettings{}, err
	}
	return out, nil
}
