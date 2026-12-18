package store

import (
	"context"
	"errors"
	"testing"
)

func TestMooringSettingsDefaults(t *testing.T) {
	s, _ := openTest(t)
	got, err := s.MooringSettingsGet(context.Background())
	if err != nil || got != DefaultMooringSettings() || got.Version != 0 {
		t.Fatalf("get = %+v, %v", got, err)
	}
}

func TestMooringSettingsPutGet(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	in := MooringSettings{ImpactNotes: false, PageSize: 50, TimeDisplay: "utc", SessionIdleMinutes: 10,
		SessionMaxHours: 4, DriftSafetyPoll: false, DriftSafetyPollSeconds: 120, RestartWaitSeconds: 45,
		LeasesStaleMinutes: 20, DNSWrites: true, DNSSweepHours: 12, HistoryDays: 100, LeaseHistoryDays: 30,
		AuditRetentionDays: 200, AuditPruneHours: 6, LeasesDebounceMs: 700, LeasesSafetyNetSeconds: 90}
	out, err := s.MooringSettingsPut(ctx, in, 0)
	if err != nil || out.Version != 1 || out.UpdatedAt.IsZero() {
		t.Fatalf("put = %+v, %v", out, err)
	}
	want := in
	want.Version, want.UpdatedAt = 1, out.UpdatedAt
	got, err := s.MooringSettingsGet(ctx)
	if err != nil || got != want {
		t.Fatalf("get = %+v, %v; want %+v", got, err, want)
	}
	in.PageSize = 100
	out, err = s.MooringSettingsPut(ctx, in, 1)
	if err != nil || out.Version != 2 || out.PageSize != 100 {
		t.Fatalf("second put = %+v, %v", out, err)
	}
}

func TestMooringSettingsLeasesDefaults(t *testing.T) {
	s, _ := openTest(t)
	got, err := s.MooringSettingsGet(context.Background())
	if err != nil || got.LeasesDebounceMs != 2000 || got.LeasesSafetyNetSeconds != 300 {
		t.Fatalf("get = %+v, %v", got, err)
	}
}

func TestMooringSettingsStale(t *testing.T) {
	s, _ := openTest(t)
	ctx := context.Background()
	if _, err := s.MooringSettingsPut(ctx, DefaultMooringSettings(), 5); !errors.Is(err, ErrStale) {
		t.Fatalf("empty store, ifVersion 5 = %v", err)
	}
	if _, err := s.MooringSettingsPut(ctx, DefaultMooringSettings(), 0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MooringSettingsPut(ctx, DefaultMooringSettings(), 0); !errors.Is(err, ErrStale) {
		t.Fatalf("ifVersion 0 after create = %v", err)
	}
}
