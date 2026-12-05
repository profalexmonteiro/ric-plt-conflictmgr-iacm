package cmf

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// Tracer recebe as etapas de detecção e avaliação do Intent-Aware.
type Tracer func(step string, message interface{})

// CDAgent detecta sobreposições e atribui a origem a partir das evidências.
type CDAgent struct {
	state *intentState
}

type controlOverlap struct {
	direct, indirect []storedDecision
}

type storedDecision struct {
	recordID string
	msg      ControlMessage
	at       time.Time // instante da decisão (timestamp da mensagem)
}

// groupChange é uma entrada de RecentlyChangedParameterGroups, achatada: uma
// por grupo em que a mensagem foi anotada.
type groupChange struct {
	recordID string
	group    string
	msg      ControlMessage
	at       time.Time
}

func sortByTime(ds []storedDecision) {
	sort.SliceStable(ds, func(i, j int) bool {
		if ds[i].at.Equal(ds[j].at) {
			return ds[i].recordID < ds[j].recordID
		}
		return ds[i].at.Before(ds[j].at)
	})
}

func decisionsOf(ds []storedDecision) []Decision {
	out := make([]Decision, 0, len(ds))
	for _, d := range ds {
		out = append(out, Decision{Content: d.msg})
	}
	return out
}

func preActionSignal(source, conflictType, group string, conflicting []storedDecision,
	recordID string, msg ControlMessage, now time.Time) ConflictSignal {
	self := storedDecision{recordID: recordID, msg: msg}
	self.at, _ = msg.Time()
	all := append(conflicting, self)
	sortByTime(all)
	return ConflictSignal{
		Source:       source,
		Command:      CommandNotify,
		ConflictType: conflictType,
		Timestamp:    FormatTimestamp(now),
		GroupName:    group,
		Decisions:    decisionsOf(all),
	}
}

func groupView(changes []groupChange, groups []ParameterGroup) []Record {
	byGroup := map[string][]groupChange{}
	for _, c := range changes {
		byGroup[c.group] = append(byGroup[c.group], c)
	}

	recs := make([]Record, 0, len(byGroup))
	for i, g := range groupOrder(byGroup, groups) {
		cs := byGroup[g]
		sort.SliceStable(cs, func(x, y int) bool { return cs[x].at.After(cs[y].at) })
		v := ParameterGroupChanges{GroupName: g}
		for _, c := range cs {
			v.Messages = append(v.Messages, c.msg)
		}
		raw, _ := json.Marshal(v)
		recs = append(recs, Record{RecordID: fmt.Sprint(i), Content: raw})
	}
	return recs
}

// groupOrder devolve os nomes de byGroup na ordem das definições de PG,
// seguidos dos grupos que não estão nas definições, em ordem alfabética.
func groupOrder(byGroup map[string][]groupChange, groups []ParameterGroup) []string {
	order := make([]string, 0, len(byGroup))
	known := map[string]bool{}
	for _, g := range groups {
		if _, ok := byGroup[g.GroupName]; ok && !known[g.GroupName] {
			order = append(order, g.GroupName)
			known[g.GroupName] = true
		}
	}
	var rest []string
	for g := range byGroup {
		if !known[g] {
			rest = append(rest, g)
		}
	}
	sort.Strings(rest)
	return append(order, rest...)
}

// detect compares only the most recent admitted revision of each parameter.
func (cd *CDAgent) detect(msg ControlMessage, value float64) controlOverlap {
	a := cd.state
	var overlap controlOverlap
	for _, param := range []string{"HOMeasurementOffset", "HOHysteresis", "HOTimeToTrigger"} {
		d, exists := a.db.active[intentControlKey{param, msg.TargetCell}]
		if !exists || d.msg.Source == msg.Source {
			continue
		}
		m := d.msg
		same := m.TargetParameter == msg.TargetParameter
		if same {
			prev, _ := parseFinite(m.TargetValue)
			if prev == value {
				continue
			}
			overlap.direct = append(overlap.direct, d)
		} else {
			overlap.indirect = append(overlap.indirect, d)
		}
	}
	return overlap
}

func (cd *CDAgent) attribution(actor string) (string, float64) {
	a := cd.state
	kinds := make(map[string]bool)
	for _, e := range a.db.evidence {
		if e.actor == actor {
			kinds[e.kind] = true
		}
	}
	count := 0
	for _, p := range a.db.proposals {
		if p.actor == actor {
			count++
		}
	}
	if _, known := a.scopes[actor]; known && count >= a.tuning.conformanceMin && !kinds["conformance_deviation"] {
		kinds["conformant"] = true
	}
	return inferIntentOrigin(kinds, a.tuning.priorAdversarial, a.tuning.confidenceThreshold)
}

func inferIntentOrigin(kinds map[string]bool, prior, threshold float64) (string, float64) {
	weights := [3]float64{(1 - prior) * .75, (1 - prior) * .25, prior}
	adverse := 0
	for _, e := range []struct {
		kind        string
		p           [3]float64
		adversarial bool
	}{
		{"conformant", [3]float64{.9, .2, .3}, false},
		{"conformance_deviation", [3]float64{.05, .8, .8}, false},
		{"policy_constraint", [3]float64{.5, .5, .5}, false},
		{"unauthorized_state_access", [3]float64{.01, .05, .7}, true},
		{"telemetry_inconsistency", [3]float64{.01, .1, .7}, true},
		{"unregistered_actor", [3]float64{.01, .1, .7}, true},
		{"artifact_mismatch", [3]float64{.01, .02, .8}, true},
		{"fault_reproduced", [3]float64{.02, .9, .05}, false},
		{"coordination_reproduced", [3]float64{.9, .05, .05}, false},
	} {
		if !kinds[e.kind] {
			continue
		}
		if e.adversarial {
			adverse++
		}
		for i, p := range e.p {
			weights[i] *= p
		}
	}
	best := 0
	for i := 1; i < len(weights); i++ {
		if weights[i] > weights[best] {
			best = i
		}
	}
	confidence := weights[best] / (weights[0] + weights[1] + weights[2])
	if confidence < threshold || (best == 2 && adverse < 2) {
		return "CU", confidence
	}
	return [3]string{"CA_I", "CA_F", "CAI"}[best], confidence
}
