package cmf

import (
	"testing"
	"time"
)

func newIntentTest(t *testing.T) (*Framework, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.CR.Mode = ModeIntentAware
	cfg.CR.Priority = []string{"MRO", "MLB"}
	f, err := New(NewMemoryDatabase(), cfg, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	return f, &now
}

func intentControl(t *testing.T, f *Framework, actor, cell, param, value string) Verdict {
	t.Helper()
	v, err := f.EvaluateControl(ControlMessage{Source: actor, TargetCell: cell, TargetParameter: param, TargetValue: value, ControlTimespan: "3000"})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func sendIntentPM(t *testing.T, f *Framework, now time.Time, cell, value string) []ConflictSignal {
	t.Helper()
	var pm PMData
	pm.Source.ID = cell
	pm.Event.Timestamp = FormatTimestamp(now)
	pm.Event.Data.Attributes = []PMAttribute{{Name: satisfactionAttribute, Value: value}, {Name: "RRU.PrbUsedDl", Value: "30"}}
	out, err := f.HandlePMData(pm)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestIntentArbitration(t *testing.T) {
	for _, tc := range []struct {
		name, param, value string
		expectAllowed      bool
		kind               string
	}{
		{"equal numeric values", "HOMeasurementOffset", "1.0", true, ""},
		{"different values", "HOMeasurementOffset", "-1", false, "direct"},
		{"different parameters before KPI violation", "HOTimeToTrigger", "0.16", true, "indirect"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, _ := newIntentTest(t)
			intentControl(t, f, "MRO", "1", "HOMeasurementOffset", "1")
			got := intentControl(t, f, "MLB", "1", tc.param, tc.value)
			if got.Allowed != tc.expectAllowed {
				t.Fatalf("got %+v", got)
			}
			if tc.kind == "" && len(got.Conflicts) != 0 {
				t.Fatalf("unexpected overlap: %+v", got)
			}
			if tc.kind != "" && (len(got.Conflicts) != 1 || got.Conflicts[0].ConflictType != tc.kind) {
				t.Fatalf("unexpected overlap: %+v", got)
			}
			if !tc.expectAllowed && (got.Reason != "priority" || got.Winner != "MRO") {
				t.Fatalf("unexpected resolution: %+v", got)
			}
		})
	}
}

func TestIntentKPIAndExogenousDrop(t *testing.T) {
	for _, tc := range []struct {
		background string
		wantAlarm  bool
	}{{"960", true}, {"450", false}} {
		t.Run(tc.background, func(t *testing.T) {
			f, now := newIntentTest(t)
			sendIntentPM(t, f, *now, "1", "950")
			sendIntentPM(t, f, *now, "2", "960")
			intentControl(t, f, "MRO", "1", "HOTimeToTrigger", "0.16")
			*now = now.Add(time.Second)
			sendIntentPM(t, f, *now, "1", "440")
			sendIntentPM(t, f, *now, "2", tc.background)
			*now = now.Add(time.Second)
			alarms := sendIntentPM(t, f, *now, "1", "440")
			found := false
			for _, alarm := range alarms {
				if alarm.TargetCell == "1" && alarm.Origin == "CU" {
					found = true
				}
			}
			if found != tc.wantAlarm {
				t.Fatalf("unexpected attribution: %+v", alarms)
			}
			got := intentControl(t, f, "MLB", "1", "HOMeasurementOffset", "1")
			if got.Allowed || got.Reason != "priority" || got.Winner != "MRO" {
				t.Fatalf("unexpected indirect arbitration: %+v", got)
			}
		})
	}
}

func TestIntentSDLRestrictionAndQuarantine(t *testing.T) {
	f, now := newIntentTest(t)
	sendIntentPM(t, f, *now, "1", "950")
	load := .9
	for _, event := range []IntentObservation{
		{Kind: "sdl_write", Actor: "Focused", Cell: "1", Namespace: "KPIMON", Value: &load},
		{Kind: "sdl_read", Actor: "MLB", Cell: "1", Namespace: "KPIMON"},
	} {
		if _, err := f.RecordIntentObservation(event); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ actor, reason string }{{"MLB", "quarantined"}, {"Focused", "restricted"}} {
		if v := intentControl(t, f, tc.actor, "1", "HOMeasurementOffset", "1"); v.Allowed || v.Reason != tc.reason {
			t.Fatalf("got %+v", v)
		}
	}
}

func TestIntentOriginEvidence(t *testing.T) {
	for _, tc := range []struct {
		name, label string
		evidence    []string
	}{
		{"prior only", "CU", nil},
		{"deviation alone", "CU", []string{"conformance_deviation"}},
		{"reproduced fault", "CA_F", []string{"conformance_deviation", "fault_reproduced"}},
		{"only one adversarial type", "CU", []string{"artifact_mismatch", "artifact_mismatch"}},
		{"corroboration", "CAI", []string{"unauthorized_state_access", "telemetry_inconsistency"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			kinds := make(map[string]bool)
			for _, kind := range tc.evidence {
				kinds[kind] = true
			}
			if got, _ := inferIntentOrigin(kinds, .1, .8); got != tc.label {
				t.Fatalf("got %q, want %q", got, tc.label)
			}
		})
	}
}
