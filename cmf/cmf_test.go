package cmf

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestIntentControlValidation(t *testing.T) {
	f, now := newIntentTest(t)
	if f.Mode() != ModeIntentAware {
		t.Fatal(f.Mode())
	}
	base := ControlMessage{Source: "MLB", TargetParameter: "HOMeasurementOffset", TargetValue: "2", TargetCell: "1"}
	for _, change := range []func(*ControlMessage){
		func(m *ControlMessage) { m.Source = "" },
		func(m *ControlMessage) { m.TargetCell = ""; m.TargetUE = "2" },
		func(m *ControlMessage) { m.ControlTimespan = "0" },
		func(m *ControlMessage) { m.ControlTimespan = "999999999" },
		func(m *ControlMessage) { m.TargetValue = "NaN" },
		func(m *ControlMessage) { m.Timestamp = "yesterday" },
	} {
		msg := base
		change(&msg)
		if _, err := f.EvaluateControl(msg); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("%+v: %v", msg, err)
		}
	}
	base.Timestamp = FormatTimestamp(now.Add(-time.Hour))
	got, err := f.EvaluateControl(base)
	if err != nil || !got.Allowed {
		t.Fatal(got, err)
	}
	td, err := f.Table(TableRecentlyChangedParameters)
	if err != nil || len(td.Records) != 1 {
		t.Fatal(td, err)
	}
	var stored ControlMessage
	if err := json.Unmarshal(td.Records[0].Content, &stored); err != nil {
		t.Fatal(err)
	}
	if stored.Command != CommandModify || stored.ControlTimespan != "500" || stored.Timestamp != FormatTimestamp(*now) {
		t.Fatal(stored)
	}
}

func TestIntentRejectsOtherModes(t *testing.T) {
	for _, mode := range []string{"disabled", "none", "priority", "bogus"} {
		cfg := DefaultConfig()
		cfg.CR.Mode = mode
		if _, err := New(NewMemoryDatabase(), cfg); err == nil {
			t.Errorf("accepted %q", mode)
		}
	}
}

func TestParameterGroupsReplace(t *testing.T) {
	f, _ := newIntentTest(t)
	if err := f.SetParameterGroups([]ParameterGroup{{GroupName: "G", Parameters: []GroupParameter{{ChangeTarget: "Cell", ParameterName: "A"}}}}); err != nil {
		t.Fatal(err)
	}
	g, err := f.ParameterGroups()
	if err != nil || len(g) != 1 || g[0].GroupName != "G" {
		t.Fatal(g, err)
	}
	if err := f.SetParameterGroups([]ParameterGroup{{GroupName: "G"}, {GroupName: "G"}}); err == nil {
		t.Fatal("duplicate group accepted")
	}
}

func TestIntentStoredControlExpiry(t *testing.T) {
	f, now := newIntentTest(t)
	intentControl(t, f, "MRO", "1", "HOHysteresis", "2")
	*now = now.Add(12 * time.Second)
	intentControl(t, f, "MLB", "2", "HOMeasurementOffset", "1")
	td, err := f.Table(TableRecentlyChangedParameters)
	if err != nil || len(td.Records) != 2 {
		t.Fatal(td, err)
	}
	*now = now.Add(2 * time.Second)
	intentControl(t, f, "MLB", "3", "HOMeasurementOffset", "1")
	td, err = f.Table(TableRecentlyChangedParameters)
	if err != nil || len(td.Records) != 2 {
		t.Fatal(td, err)
	}
	var oldest ControlMessage
	if err := json.Unmarshal(td.Records[0].Content, &oldest); err != nil || oldest.TargetCell != "2" {
		t.Fatal(oldest, err)
	}
}

func TestRecentSignalsAreIndependentOfVerdicts(t *testing.T) {
	f, _ := newIntentTest(t)
	intentControl(t, f, "MRO", "1", "HOMeasurementOffset", "1")
	verdict := intentControl(t, f, "MLB", "1", "HOMeasurementOffset", "2")
	if len(verdict.Conflicts) != 1 || len(verdict.Conflicts[0].Decisions) == 0 {
		t.Fatal(verdict)
	}
	verdict.Conflicts[0].Decisions[0].Content.Source = "changed"
	history := f.RecentSignals()
	if history[0].Decisions[0].Content.Source != "MRO" {
		t.Fatal(history)
	}
	history[0].Decisions[0].Content.Source = "changed again"
	if f.RecentSignals()[0].Decisions[0].Content.Source != "MRO" {
		t.Fatal("mutable history")
	}
}
