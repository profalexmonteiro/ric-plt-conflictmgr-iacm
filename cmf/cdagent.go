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
	// groups, quando não é nil, liga a detecção indireta guiada pelas
	// definições de ParameterGroups (WP6; ConMit §5.2.5). Com nil, vale a lista
	// fixa dos três parâmetros de handover, como antes.
	groups *groupIndex
}

type controlOverlap struct {
	direct, indirect []storedDecision
	// group é o Parameter Group que liga a decisão aos conflitos indiretos.
	group string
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
	if cd.groups != nil {
		return cd.detectByGroups(msg, value)
	}
	a := cd.state
	overlap := controlOverlap{group: handoverGroup}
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

// detectByGroups deriva os conflitos indiretos das definições de
// ParameterGroups: duas decisões sobre a mesma célula conflitam indiretamente
// quando os parâmetros, diferentes, pertencem a um mesmo grupo (ConMit §5.2.5).
// O conflito direto continua sendo o mesmo parâmetro com outro valor.
func (cd *CDAgent) detectByGroups(msg ControlMessage, value float64) controlOverlap {
	a := cd.state
	var overlap controlOverlap
	params := make([]string, 0, len(a.db.active))
	for key := range a.db.active {
		if key.cell == msg.TargetCell {
			params = append(params, key.param)
		}
	}
	sort.Strings(params)
	for _, param := range params {
		d := a.db.active[intentControlKey{param, msg.TargetCell}]
		if d.msg.Source == msg.Source {
			continue
		}
		if param == msg.TargetParameter {
			prev, _ := parseFinite(d.msg.TargetValue)
			if prev != value {
				overlap.direct = append(overlap.direct, d)
			}
			continue
		}
		if g := cd.groups.shared(TargetCell, msg.TargetParameter, param); g != "" {
			overlap.indirect = append(overlap.indirect, d)
			if overlap.group == "" {
				overlap.group = g
			}
		}
	}
	return overlap
}

// groupIndex responde, em O(1), a quais Parameter Groups cada parâmetro
// pertence, por tipo de alvo e na ordem das definições.
type groupIndex struct {
	byParam map[string][]string // "<changeTarget>/<parâmetro>" -> grupos
}

func newGroupIndex(groups []ParameterGroup) *groupIndex {
	idx := &groupIndex{byParam: make(map[string][]string)}
	for _, g := range groups {
		for _, p := range g.Parameters {
			k := p.ChangeTarget + "/" + p.ParameterName
			if n := len(idx.byParam[k]); n == 0 || idx.byParam[k][n-1] != g.GroupName {
				idx.byParam[k] = append(idx.byParam[k], g.GroupName)
			}
		}
	}
	return idx
}

// has informa se o parâmetro aparece em algum grupo do tipo de alvo.
func (g *groupIndex) has(target, param string) bool {
	return g != nil && len(g.byParam[target+"/"+param]) > 0
}

// shared devolve o primeiro grupo, na ordem das definições, que contém os dois
// parâmetros; "" se não houver.
func (g *groupIndex) shared(target, a, b string) string {
	if g == nil {
		return ""
	}
	other := make(map[string]bool)
	for _, name := range g.byParam[target+"/"+b] {
		other[name] = true
	}
	for _, name := range g.byParam[target+"/"+a] {
		if other[name] {
			return name
		}
	}
	return ""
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
