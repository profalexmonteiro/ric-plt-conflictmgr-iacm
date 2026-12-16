package cmf

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func newGroupTest(t *testing.T, groupDetection bool) (*Framework, *time.Time) {
	t.Helper()
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	cfg := DefaultConfig()
	cfg.CR.Priority = []string{"MRO", "MLB"}
	cfg.GroupDetection = groupDetection
	cfg.Intent.Scopes = map[string][]string{
		"MRO": {"HOHysteresis", "HOTimeToTrigger"}, "MLB": {"HOMeasurementOffset"},
		"ES": {"TxPower", "ElectricalTilt"},
	}
	if !groupDetection {
		cfg.Intent.Scopes = defaultIntentScopes()
	}
	f, err := New(NewMemoryDatabase(), cfg, WithClock(func() time.Time { return now }))
	if err != nil {
		t.Fatal(err)
	}
	return f, &now
}

func tableLen(t *testing.T, f *Framework, table string) int {
	t.Helper()
	td, err := f.Table(table)
	if err != nil {
		t.Fatal(err)
	}
	return len(td.Records)
}

// WP6: alterar um grupo muda a detecção.
func TestGroupDetectionFollowsParameterGroups(t *testing.T) {
	f, _ := newGroupTest(t, true)
	intentControl(t, f, "MRO", "1", "HOHysteresis", "2")
	v := intentControl(t, f, "MLB", "1", "HOMeasurementOffset", "3")
	if len(v.Conflicts) != 1 || v.Conflicts[0].Source != SourceICD || v.Conflicts[0].GroupName != handoverGroup {
		t.Fatalf("default groups: %+v", v)
	}
	if err := f.SetParameterGroups([]ParameterGroup{
		{GroupName: "Mobility", Parameters: []GroupParameter{{ChangeTarget: TargetCell, ParameterName: "HOHysteresis"}, {ChangeTarget: TargetCell, ParameterName: "HOTimeToTrigger"}}},
		{GroupName: "Load", Parameters: []GroupParameter{{ChangeTarget: TargetCell, ParameterName: "HOMeasurementOffset"}, {ChangeTarget: TargetCell, ParameterName: "TxPower"}}},
	}); err != nil {
		t.Fatal(err)
	}
	if v := intentControl(t, f, "MLB", "1", "HOMeasurementOffset", "4"); len(v.Conflicts) != 0 {
		t.Fatalf("separate groups still conflict: %+v", v.Conflicts)
	}
	v = intentControl(t, f, "ES", "1", "TxPower", "30")
	if len(v.Conflicts) != 1 || v.Conflicts[0].GroupName != "Load" {
		t.Fatalf("TxPower vs CIO in group Load: %+v", v.Conflicts)
	}
}

// WP6: TxPower e ElectricalTilt só são aceitos com a detecção por grupos.
func TestGroupDetectionAcceptsGroupParameters(t *testing.T) {
	legacy, _ := newGroupTest(t, false)
	if _, err := legacy.EvaluateControl(ControlMessage{Source: "MLB", TargetCell: "1", TargetParameter: "TxPower", TargetValue: "30"}); !errors.Is(err, ErrInvalidMessage) {
		t.Fatalf("legacy accepted TxPower: %v", err)
	}
	f, _ := newGroupTest(t, true)
	if v := intentControl(t, f, "ES", "1", "ElectricalTilt", "-3"); !v.Allowed {
		t.Fatalf("negative tilt: %+v", v)
	}
	if _, err := f.EvaluateControl(ControlMessage{Source: "ES", TargetCell: "1", TargetParameter: "Unknown", TargetValue: "1"}); !errors.Is(err, ErrInvalidMessage) {
		t.Fatal(err)
	}
}

// WP2: a guidance não altera tabelas nem o estado; seguir a recomendação
// resulta em veredito permitido.
func TestPreviewIsSideEffectFreeAndRecommends(t *testing.T) {
	f, _ := newIntentTest(t)
	intentControl(t, f, "MRO", "1", "HOHysteresis", "2")
	before := tableLen(t, f, TableRecentlyChangedParameters)
	signals := len(f.RecentSignals())
	proposals, evidence := len(f.intent.db.proposals), len(f.intent.db.evidence)

	msg := ControlMessage{Source: "MLB", TargetCell: "1", TargetParameter: "HOHysteresis", TargetValue: "5", ControlTimespan: "3000"}
	g, err := f.PreviewControl(msg)
	if err != nil {
		t.Fatal(err)
	}
	if g.Allowed || g.Reason != "priority" || g.Winner != "MRO" || g.Recommendation == nil || g.Recommendation.TargetValue != "2" {
		t.Fatalf("%+v", g)
	}
	g2, _ := f.PreviewControl(msg)
	a, _ := json.Marshal(g)
	b, _ := json.Marshal(g2)
	if string(a) != string(b) {
		t.Fatalf("guidance changed between calls:\n%s\n%s", a, b)
	}
	if tableLen(t, f, TableRecentlyChangedParameters) != before || len(f.RecentSignals()) != signals ||
		len(f.intent.db.proposals) != proposals || len(f.intent.db.evidence) != evidence {
		t.Fatal("preview changed CM state")
	}
	msg.TargetValue = g.Recommendation.TargetValue
	if v := intentControl(t, f, msg.Source, msg.TargetCell, msg.TargetParameter, msg.TargetValue); !v.Allowed {
		t.Fatalf("recommendation not admitted: %+v", v)
	}
	// Ator não registrado: nenhuma recomendação.
	if g, _ := f.PreviewControl(ControlMessage{Source: "Ghost", TargetCell: "1", TargetParameter: "HOHysteresis", TargetValue: "1"}); g.Allowed || g.Recommendation != nil {
		t.Fatalf("%+v", g)
	}
}

// WP7: avaliação atômica de um RIC Control com vários parâmetros.
func TestControlSetIsAtomic(t *testing.T) {
	f, _ := newIntentTest(t)
	intentControl(t, f, "MRO", "1", "HOTimeToTrigger", "0.1")
	before := tableLen(t, f, TableRecentlyChangedParameters)
	set := []ControlMessage{
		{Source: "Focused", TargetCell: "1", TargetParameter: "HOMeasurementOffset", TargetValue: "2", ControlTimespan: "3000"},
		{Source: "Focused", TargetCell: "1", TargetParameter: "HOTimeToTrigger", TargetValue: "0.5", ControlTimespan: "3000"},
	}
	v, err := f.EvaluateControlSet(set)
	if err != nil {
		t.Fatal(err)
	}
	if v.Allowed || v.Failed != 1 || v.Reason != "priority" || v.Winner != "MRO" {
		t.Fatalf("%+v", v)
	}
	if tableLen(t, f, TableRecentlyChangedParameters) != before {
		t.Fatal("rejected set stored a parameter")
	}
	ok, err := f.EvaluateControlSet([]ControlMessage{
		{Source: "MRO", TargetCell: "2", TargetParameter: "HOHysteresis", TargetValue: "1", ControlTimespan: "3000"},
		{Source: "MRO", TargetCell: "2", TargetParameter: "HOTimeToTrigger", TargetValue: "0.2", ControlTimespan: "3000"},
	})
	if err != nil || !ok.Allowed || ok.Failed != -1 || len(ok.Verdicts) != 2 {
		t.Fatalf("%+v %v", ok, err)
	}
	if tableLen(t, f, TableRecentlyChangedParameters) != before+2 {
		t.Fatal("admitted set not stored")
	}
	for _, bad := range [][]ControlMessage{
		nil,
		{set[0], set[0]},
		{set[0], {Source: "MRO", TargetCell: "1", TargetParameter: "HOHysteresis", TargetValue: "1"}},
	} {
		if _, err := f.EvaluateControlSet(bad); !errors.Is(err, ErrInvalidMessage) {
			t.Errorf("%+v: %v", bad, err)
		}
	}
}

// WP2: a decisão admitida dispara a notificação de mudança da orientação.
func TestGuidanceChangeHandler(t *testing.T) {
	var cells []string
	f, err := New(NewMemoryDatabase(), DefaultConfig(), WithGuidanceChangeHandler(func(c string) { cells = append(cells, c) }))
	if err != nil {
		t.Fatal(err)
	}
	intentControl(t, f, "MRO", "9", "HOHysteresis", "2")
	if len(cells) != 1 || cells[0] != "9" {
		t.Fatal(cells)
	}
}
