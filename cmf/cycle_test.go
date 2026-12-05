package cmf

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func cycleForTest(t *testing.T, database Database, policies ...A1Envelope) *Framework {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Intent = IntentConfig{CycleOnly: true, Policies: policies, Scopes: map[string][]string{
		"MRO": {"HOMeasurementOffset", "HOTimeToTrigger"}, "MLB": {"HOMeasurementOffset"},
	}}
	f, err := New(database, cfg, WithCycleJournalKey(bytes.Repeat([]byte{7}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func desire(id, actor, cell, parameter string, v float64) CycleProposal {
	return CycleProposal{ID: id, Actor: actor, Cell: cell, DurationMS: 10000, Controls: []ControlValue{{Parameter: parameter, Value: v}}}
}

func number(v float64) *float64 { return &v }

func begin(t *testing.T, f *Framework, req CycleRequest) CycleStatus {
	t.Helper()
	out, err := f.BeginCycle(req)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func confirm(t *testing.T, f *Framework, s CycleStatus, outcome string, old ...ControlValue) CycleStatus {
	t.Helper()
	if s.Pending == nil {
		t.Fatal("missing pending operation")
	}
	out, err := f.AcknowledgeCycle(CycleAck{Sequence: s.Sequence, OperationID: s.Pending.ID, Outcome: outcome, Previous: old})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func finish(t *testing.T, f *Framework, s CycleStatus) CycleStatus {
	t.Helper()
	for !s.Done {
		if s.Pending == nil {
			t.Fatal("missing pending operation")
		}
		var previous []ControlValue
		if s.Pending.Kind == "apply" {
			for _, v := range s.Pending.Controls {
				previous = append(previous, ControlValue{Parameter: v.Parameter, Value: 0})
			}
		}
		s = confirm(t, f, s, "applied", previous...)
	}
	return s
}

func TestSealedCycleMatchesChordReferenceScenarios(t *testing.T) {
	// Expected values are the outcomes of the equivalent two-step scenarios
	// in OriginAttributionAgent, with the first application reported explicitly.
	mro := desire("mro", "MRO", "1", "HOMeasurementOffset", 1)
	mlb := desire("mlb", "MLB", "1", "HOMeasurementOffset", 2)
	ttt := desire("mro", "MRO", "1", "HOTimeToTrigger", .1)
	for _, tc := range []struct {
		name                    string
		first, second           CycleProposal
		at                      int64
		kpi                     float64
		arbitrate, firstApplied bool
		reason                  string
		direct, indirect        bool
	}{
		{"direct", mro, mlb, 1000, .95, true, true, "priority", true, false},
		{"identical", mro, desire("mlb", "MLB", "1", "HOMeasurementOffset", 1), 1000, .95, true, true, "", false, false},
		{"different cell", mro, desire("mlb", "MLB", "2", "HOMeasurementOffset", 2), 1000, .95, true, true, "", false, false},
		{"half-open expiry", mro, mlb, 10000, .95, true, true, "", false, false},
		{"indirect healthy", ttt, mlb, 1000, .95, true, true, "", false, true},
		{"indirect uses the first PM violation", ttt, mlb, 1000, .6, true, true, "priority", false, true},
		{"indirect still violating in next cycle", ttt, mlb, 2000, .6, true, true, "priority", false, true},
		{"arbitration disabled", mro, mlb, 1000, .95, false, true, "", true, false},
		{"authorization rejected by RAN", mro, mlb, 1000, .95, true, false, "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := cycleForTest(t, NewMemoryDatabase())
			first := begin(t, f, CycleRequest{Sequence: 1, AllowArbitration: true, Proposals: []CycleProposal{tc.first},
				KPIs: []CycleKPI{{Cell: "1", Satisfaction: number(.95)}}})
			if tc.firstApplied {
				finish(t, f, first)
			} else {
				confirm(t, f, first, "rejected")
			}
			second := begin(t, f, CycleRequest{Sequence: 2, TimeMS: tc.at, AllowArbitration: tc.arbitrate,
				Proposals: []CycleProposal{tc.second}, KPIs: []CycleKPI{{Cell: "1", Satisfaction: number(tc.kpi)}}})
			d := second.Decisions[0]
			if d.Reason != tc.reason || d.Direct != tc.direct || d.Indirect != tc.indirect || d.Allowed != (tc.reason == "") {
				t.Fatalf("got %+v", d)
			}
			finish(t, f, second)
		})
	}
}

func TestCycleOrdersProposalsAndAdmitsUnknownAsEvidence(t *testing.T) {
	f := cycleForTest(t, NewMemoryDatabase())
	first := desire("arrival-first", "MLB", "1", "HOMeasurementOffset", 2)
	second := desire("higher", "MRO", "1", "HOMeasurementOffset", 1)
	out := begin(t, f, CycleRequest{Sequence: 1, AllowArbitration: true, Proposals: []CycleProposal{first, second}})
	if out.Pending == nil || out.Pending.Actor != "MRO" || !out.Decisions[0].Direct || len(out.Decisions) != 1 {
		t.Fatal(out)
	}
	out = finish(t, f, out)
	if !out.Done || out.Decisions[1].Reason != "priority" || out.Decisions[1].Winner != "MRO" {
		t.Fatal(out)
	}
	out = begin(t, f, CycleRequest{Sequence: 2, TimeMS: 1000, AllowArbitration: true,
		Proposals: []CycleProposal{desire("new", "other", "2", "HOMeasurementOffset", 1)}})
	if out.Pending == nil || !out.Decisions[0].Allowed {
		t.Fatal(out)
	}
}

func TestCycleA1ThenRevisionComparison(t *testing.T) {
	f := cycleForTest(t, NewMemoryDatabase(), A1Envelope{Actor: "MLB", Parameter: "HOMeasurementOffset", Min: -3, Max: 3})
	out := begin(t, f, CycleRequest{Sequence: 1, AllowArbitration: true, Proposals: []CycleProposal{
		desire("high", "MRO", "1", "HOMeasurementOffset", 3),
		desire("low", "MLB", "1", "HOMeasurementOffset", 7),
	}})
	out = confirm(t, f, out, "applied", ControlValue{Parameter: "HOMeasurementOffset", Value: 0})
	if out.Pending == nil || out.Pending.Controls[0].Value != 3 || out.Decisions[1].Direct || len(out.Decisions[1].Adjustments) != 1 || out.Decisions[1].Adjustments[0].Proposed != 7 {
		t.Fatal(out)
	}
}

func TestCycleQuarantineLeaseAndConditionalRollback(t *testing.T) {
	for _, replace := range []bool{false, true} {
		name := "conditional rollback"
		if replace {
			name = "newer confirmed revision"
		}
		t.Run(name, func(t *testing.T) {
			f := cycleForTest(t, NewMemoryDatabase())
			first := begin(t, f, CycleRequest{Sequence: 1, AllowArbitration: true, Proposals: []CycleProposal{
				desire("initial", "MLB", "1", "HOMeasurementOffset", 4),
			}})
			installed := first.Pending.ID
			finish(t, f, first)
			if replace {
				finish(t, f, begin(t, f, CycleRequest{Sequence: 2, TimeMS: 1000, AllowArbitration: true,
					Proposals: []CycleProposal{desire("newer", "MRO", "1", "HOMeasurementOffset", 2)}}))
			}
			seq := uint64(2)
			if replace {
				seq++
			}
			out := begin(t, f, CycleRequest{Sequence: seq, TimeMS: int64(seq-1) * 1000, AllowArbitration: true,
				Proposals: []CycleProposal{desire("reader", "MRO", "1", "HOMeasurementOffset", 2), desire("writer", "MLB", "1", "HOMeasurementOffset", 5)},
				KPIs:      []CycleKPI{{Cell: "1", Satisfaction: number(.95), Load: number(.3)}},
				Evidence: []IntentObservation{
					{Kind: "sdl_write", Actor: "MLB", Namespace: "KPIMON", Cell: "1", Value: number(.9)},
					{Kind: "sdl_read", Actor: "MRO", Namespace: "KPIMON", Cell: "1"},
				},
			})
			if out.Pending == nil || out.Pending.Kind != "sdl_restrict" || out.Pending.ThroughCycle != seq+5 {
				t.Fatal(out)
			}
			if _, err := f.AcknowledgeCycle(CycleAck{Sequence: seq, OperationID: out.Pending.ID, Outcome: "rejected"}); !errors.Is(err, ErrCycleConflict) {
				t.Fatal(err)
			}
			out = confirm(t, f, out, "applied")
			if out.Decisions[0].Reason != "quarantined" || out.Decisions[1].Reason != "restricted" {
				t.Fatal(out)
			}
			if replace {
				if !out.Done || out.Pending != nil {
					t.Fatalf("must preserve newer confirmed revision: %+v", out)
				}
			} else {
				if out.Pending == nil || out.Pending.Kind != "rollback" || out.Pending.ExpectedRevision != installed ||
					*out.Pending.ExpectedValue != 4 || out.Pending.Controls[0].Value != 0 {
					t.Fatal(out)
				}
				out = confirm(t, f, out, "stale")
				if !out.Done {
					t.Fatal(out)
				}
			}
			another := begin(t, f, CycleRequest{Sequence: seq + 1, TimeMS: int64(seq) * 1000, AllowArbitration: true,
				Proposals: []CycleProposal{desire("reader-next", "MRO", "1", "HOMeasurementOffset", 3)}})
			another = confirm(t, f, another, "applied")
			if !another.Decisions[0].Allowed {
				t.Fatalf("quarantine must clear at cycle boundary: %+v", another)
			}
		})
	}
}

func TestCycleJournalResumesAndAuthenticatesStoredEffects(t *testing.T) {
	database := NewMemoryDatabase()
	f := cycleForTest(t, database)
	req := CycleRequest{Sequence: 1, AllowArbitration: true, Proposals: []CycleProposal{desire("first", "MRO", "1", "HOMeasurementOffset", 2)}}
	first := begin(t, f, req)
	f = cycleForTest(t, database)
	resumed := begin(t, f, req)
	if !reflect.DeepEqual(first, resumed) {
		t.Fatalf("resume differs: %+v %+v", first, resumed)
	}
	ack := CycleAck{Sequence: 1, OperationID: resumed.Pending.ID, Outcome: "applied", Previous: []ControlValue{{Parameter: "HOMeasurementOffset", Value: 0}}}
	complete, err := f.AcknowledgeCycle(ack)
	if err != nil || !complete.Done {
		t.Fatal(complete, err)
	}
	f = cycleForTest(t, database)
	retry, err := f.AcknowledgeCycle(ack)
	if err != nil || !reflect.DeepEqual(complete, retry) {
		t.Fatal(retry, err)
	}
	ack.Outcome = "rejected"
	if _, err := f.AcknowledgeCycle(ack); !errors.Is(err, ErrCycleConflict) {
		t.Fatal(err)
	}
	records, err := database.FetchAll(tableCycleOperations)
	if err != nil || len(records) != 2 {
		t.Fatal(records, err)
	}
	r := records[1]
	altered := bytes.Replace(r.Content, []byte("applied"), []byte("rejected"), 1)
	if bytes.Equal(altered, r.Content) {
		t.Fatal("test failed to alter payload")
	}
	if err := database.Store(tableCycleOperations, r.RecordID, altered); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Intent = IntentConfig{CycleOnly: true, Scopes: map[string][]string{"MRO": {"HOMeasurementOffset", "HOTimeToTrigger"}, "MLB": {"HOMeasurementOffset"}}}
	_, err = New(database, cfg, WithCycleJournalKey(bytes.Repeat([]byte{7}, 32)))
	if err == nil || !strings.Contains(err.Error(), "integrity check failed") {
		t.Fatal(err)
	}
}

func TestCycleAttributionKeepsConformanceAcrossCycles(t *testing.T) {
	f := cycleForTest(t, NewMemoryDatabase())
	for i := uint64(1); i <= 6; i++ {
		value := .95
		if i >= 5 {
			value = .6
		}
		out := begin(t, f, CycleRequest{Sequence: i, TimeMS: int64(i-1) * 1000, AllowArbitration: true,
			Proposals: []CycleProposal{desire("same-run", "MLB", "1", "HOMeasurementOffset", float64(i))},
			KPIs:      []CycleKPI{{Cell: "1", Satisfaction: number(value)}},
		})
		if i == 6 {
			found := false
			for _, signal := range out.Signals {
				if signal.ConflictType == "a1_adjustment_recommended" && signal.Origin == "CA_I" {
					found = true
				}
			}
			if !found {
				t.Fatalf("expected conforming interaction, got %+v", out.Signals)
			}
		}
		finish(t, f, out)
	}
}
