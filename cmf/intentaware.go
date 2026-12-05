package cmf

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"regexp"
	"sort"
	"time"
)

const (
	intentWindow          = 3 * time.Second
	intentCycle           = time.Second
	intentCapacity        = 4096
	handoverGroup         = "CellAffectHandoverBoundary"
	satisfactionAttribute = "QoS.MeanUeSatisfactionPermille"
)

// IntentConfig defines the operator-controlled registry and security window.
type IntentConfig struct {
	Tuning    CycleTuning
	CycleOnly bool
	Policies  []A1Envelope
	Scopes    map[string][]string
	Window    time.Duration
}

func defaultIntentScopes() map[string][]string {
	return map[string][]string{
		"MRO":     {"HOHysteresis", "HOTimeToTrigger"},
		"MLB":     {"HOMeasurementOffset"},
		"ML":      {"HOMeasurementOffset"},
		"Focused": {"HOMeasurementOffset", "HOHysteresis", "HOTimeToTrigger"},
	}
}

// intentDatabase contains runtime observations. Approved control requests are
// recorded separately through the configured CMF Database.
type intentDatabase struct {
	taints           []cycleTaint
	restrictedCycles map[string]uint64
	suspendedCycles  map[string]uint64
	active           map[intentControlKey]storedDecision
	recent           []storedDecision
	proposals        []intentProposal
	evidence         []intentEvidence
	accepted         map[intentActorCell]int
	reading          map[intentActorCell]intentReading
	keys             map[intentSDLKey]intentReading
	restricted       map[string]time.Time
	suspended        map[string]time.Time
	harm             map[string]int
	deviatedAt       map[string]time.Time
	bucket           time.Time
}

type cycleTaint struct {
	actor, writer, cell string
	at                  time.Time
}

func (d *intentDatabase) archiveLeases(cycle uint64) {
	for actor, until := range d.restrictedCycles {
		if until < cycle {
			delete(d.restrictedCycles, actor)
		}
	}
	for actor, until := range d.suspendedCycles {
		if until < cycle {
			delete(d.suspendedCycles, actor)
		}
	}
}

type intentProposal struct {
	actor, cell, param string
	at                 time.Time
}

type intentActorCell struct{ actor, cell string }
type intentControlKey struct{ param, cell string }
type intentSDLKey struct{ namespace, cell string }
type intentReading struct {
	writer       string
	at           time.Time
	inconsistent bool
}
type intentEvidence struct {
	kind, actor, cell string
	at                time.Time
}

type intentState struct {
	tuning cycleTuning
	cycle  uint64
	sealed bool
	db     intentDatabase
	scopes map[string]map[string]bool
	window time.Duration
}

func newIntentState(cfg IntentConfig) (*intentState, error) {
	tuning, err := resolveCycleTuning(cfg.Tuning)
	if err != nil {
		return nil, err
	}
	if cfg.Window == 0 {
		cfg.Window = intentWindow
	}
	if cfg.Window < intentCycle || cfg.Window > time.Hour {
		return nil, errors.New("intent-aware window must be between 1s and 1h")
	}
	if cfg.Scopes == nil {
		cfg.Scopes = defaultIntentScopes()
	}
	if len(cfg.Scopes) > intentCapacity {
		return nil, errors.New("too many Intent-Aware actors")
	}
	a := &intentState{
		tuning: tuning,
		db: intentDatabase{
			restrictedCycles: make(map[string]uint64), suspendedCycles: make(map[string]uint64),
			active:   make(map[intentControlKey]storedDecision),
			accepted: make(map[intentActorCell]int), reading: make(map[intentActorCell]intentReading),
			keys: make(map[intentSDLKey]intentReading), restricted: make(map[string]time.Time),
			suspended: make(map[string]time.Time), harm: make(map[string]int), deviatedAt: make(map[string]time.Time),
		},
		scopes: make(map[string]map[string]bool), window: cfg.Window, sealed: cfg.CycleOnly,
	}
	for actor, params := range cfg.Scopes {
		if !intentID.MatchString(actor) || len(params) > 3 {
			return nil, errors.New("invalid Intent-Aware actor scope")
		}
		scope := make(map[string]bool)
		for _, p := range params {
			if !handoverParam(p) || scope[p] {
				return nil, errors.New("invalid or repeated Intent-Aware parameter")
			}
			scope[p] = true
		}
		a.scopes[actor] = scope
	}
	return a, nil
}

var intentID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$")

func handoverParam(p string) bool {
	switch p {
	case "HOMeasurementOffset", "HOHysteresis", "HOTimeToTrigger":
		return true
	default:
		return false
	}
}

func (a *intentState) prune(now time.Time) {
	cutoff := now.Add(-a.window)
	for len(a.db.taints) > 0 && a.db.taints[0].at.Before(cutoff) {
		a.db.taints = a.db.taints[1:]
	}
	for len(a.db.evidence) > 0 && a.db.evidence[0].at.Before(cutoff) {
		a.db.evidence = a.db.evidence[1:]
	}
	for len(a.db.proposals) > 0 && a.db.proposals[0].at.Before(cutoff) {
		a.db.proposals = a.db.proposals[1:]
	}
	n := 0
	for _, d := range a.db.recent {
		span, _ := d.msg.Timespan()
		if !d.at.Before(cutoff) || now.Before(d.at.Add(span)) {
			a.db.recent[n] = d
			n++
		}
	}
	for i := n; i < len(a.db.recent); i++ {
		a.db.recent[i] = storedDecision{}
	}
	a.db.recent = a.db.recent[:n]
	for key, d := range a.db.active {
		span, _ := d.msg.Timespan()
		if !now.Before(d.at.Add(span)) {
			delete(a.db.active, key)
		}
	}
	bucket := now.Truncate(intentCycle)
	if !bucket.Equal(a.db.bucket) {
		a.db.bucket = bucket
		a.db.accepted = make(map[intentActorCell]int)
	}
	for k, r := range a.db.reading {
		if r.at.Before(cutoff) {
			delete(a.db.reading, k)
		}
	}
	for k, r := range a.db.keys {
		if !a.sealed && r.at.Before(cutoff) {
			delete(a.db.keys, k)
		}
	}
	for actor, until := range a.db.restricted {
		if !now.Before(until) {
			delete(a.db.restricted, actor)
		}
	}
	for actor, until := range a.db.suspended {
		if !now.Before(until) {
			delete(a.db.suspended, actor)
		}
	}
	for actor, at := range a.db.deviatedAt {
		if at.Before(cutoff) {
			delete(a.db.deviatedAt, actor)
			delete(a.db.harm, actor)
		}
	}
}

func (a *intentState) add(actor, cell, kind string, now time.Time) {
	a.db.evidence = append(a.db.evidence, intentEvidence{kind: kind, actor: actor, cell: cell, at: now})
	if kind == "conformance_deviation" {
		a.db.deviatedAt[actor] = now
	}
}

// evaluateIntentControl runs under Framework.mu. NORI sends one parameter per
// request. Receipt time is authoritative for decisions and throttling.
func (f *Framework) evaluateIntentControl(msg ControlMessage) (Verdict, error) {
	a, now := f.intent, f.now()
	value, valid := parseFinite(msg.TargetValue)
	if !intentID.MatchString(msg.Source) || !intentID.MatchString(msg.TargetCell) || msg.Command != CommandModify || !handoverParam(msg.TargetParameter) ||
		!valid || (msg.TargetParameter != "HOMeasurementOffset" && value < 0) {
		return Verdict{}, fmt.Errorf("%w: Intent-Aware requires one finite, supported handover parameter for a cell", ErrInvalidMessage)
	}
	span, err := msg.Timespan()
	if err != nil || span <= 0 {
		return Verdict{}, fmt.Errorf("%w: positive controlTimespan required", ErrInvalidMessage)
	}
	a.prune(now)
	if len(a.db.proposals) >= intentCapacity || len(a.db.evidence) > intentCapacity-2 {
		return Verdict{}, errors.New("Intent-Aware observation window at capacity")
	}
	key := intentActorCell{msg.Source, msg.TargetCell}
	scope, registered := a.scopes[msg.Source]
	if !registered {
		a.add(msg.Source, msg.TargetCell, "unregistered_actor", now)
	}
	deviation := registered && !scope[msg.TargetParameter]
	for i := len(a.db.proposals) - 1; i >= 0; i-- {
		p := a.db.proposals[i]
		if p.at.Before(a.db.bucket) {
			break
		}
		if p.actor == msg.Source && p.cell == msg.TargetCell && p.param == msg.TargetParameter {
			deviation = true
			break
		}
	}
	a.db.proposals = append(a.db.proposals, intentProposal{msg.Source, msg.TargetCell, msg.TargetParameter, now})
	if deviation {
		a.add(msg.Source, msg.TargetCell, "conformance_deviation", now)
	}

	msg.Timestamp = FormatTimestamp(now)
	id := f.newID()
	overlap := f.cd.detect(msg, value)
	var signals []ConflictSignal
	if len(overlap.direct) > 0 {
		signals = append(signals, preActionSignal("DCD", "direct", "", overlap.direct, id, msg, now))
	}
	if len(overlap.indirect) > 0 && len(overlap.direct) == 0 {
		signals = append(signals, preActionSignal("ICD", "indirect", handoverGroup, overlap.indirect, id, msg, now))
	}
	reason, winner := f.cr.decide(msg, overlap, registered, f.pmon.violating(msg.TargetCell, now, a.window), now)
	v := Verdict{Reason: reason, Winner: winner, RecordID: id, Conflicts: signals}
	if reason == "" {
		if len(a.db.recent) >= intentCapacity {
			return Verdict{}, errors.New("Intent-Aware decision window at capacity")
		}
		if err := f.pruneStoredControls(now); err != nil {
			return Verdict{}, err
		}
		raw, err := json.Marshal(msg)
		if err != nil {
			return Verdict{}, err
		}
		if err := f.db.Store(TableRecentlyChangedParameters, id, raw); err != nil {
			return Verdict{}, err
		}
		decision := storedDecision{recordID: id, msg: msg, at: now}
		a.db.recent = append(a.db.recent, decision)
		a.db.active[intentControlKey{msg.TargetParameter, msg.TargetCell}] = decision
		a.db.accepted[key]++
		v.Allowed = true
	}
	f.record(signals)
	return v, nil
}

func intentSignal(kind, cell, origin string, now time.Time, actors []string) ConflictSignal {
	return ConflictSignal{Source: "IntentAware", Command: CommandNotify, ConflictType: kind, Timestamp: FormatTimestamp(now),
		DegradKPI: "MeanUeSatisfaction", TargetCell: cell, Origin: origin, Actors: actors}
}

func sortedIntentKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (a *intentState) activeSources(cell string, now time.Time) map[string]bool {
	actors := make(map[string]bool)
	for _, d := range a.db.recent {
		if d.msg.TargetCell == cell && !d.at.Before(now.Add(-a.window)) {
			actors[d.msg.Source] = true
		}
	}
	return actors
}

// IntentObservation is an attested event from the SDL observer or operator.
type IntentObservation struct {
	Kind      string   `json:"kind"`
	Actor     string   `json:"actor"`
	Cell      string   `json:"cell"`
	Namespace string   `json:"namespace,omitempty"`
	Value     *float64 `json:"value,omitempty"`
}

// RecordIntentObservation accepts events from an authenticated operator or
// SDL observer. Adapters must authenticate and authorize that producer first.
func (f *Framework) RecordIntentObservation(o IntentObservation) ([]ConflictSignal, error) {
	if f.CycleOnly() {
		return nil, fmt.Errorf("%w: include observations in the sealed cycle", ErrCycleConflict)
	}
	if err := validateObservation(o); err != nil {
		return nil, err
	}
	if !intentID.MatchString(o.Actor) || !intentID.MatchString(o.Cell) || (o.Namespace != "" && !intentID.MatchString(o.Namespace)) {
		return nil, fmt.Errorf("%w: invalid observation identity", ErrInvalidMessage)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	a, now := f.intent, f.now()
	a.prune(now)
	if len(a.db.evidence) > intentCapacity-2 {
		return nil, errors.New("Intent-Aware evidence window at capacity")
	}
	var signals []ConflictSignal
	key := intentSDLKey{o.Namespace, o.Cell}
	switch o.Kind {
	case "fault_reproduced", "artifact_mismatch", "coordination_reproduced", "policy_constraint":
		if o.Namespace != "" || o.Value != nil {
			return nil, fmt.Errorf("%w: unexpected observation fields", ErrInvalidMessage)
		}
		a.add(o.Actor, o.Cell, o.Kind, now)
	case "sdl_write":
		if o.Namespace == "" || o.Value == nil {
			return nil, fmt.Errorf("%w: SDL write requires namespace and value", ErrInvalidMessage)
		}
		if math.IsNaN(*o.Value) || math.IsInf(*o.Value, 0) {
			return nil, fmt.Errorf("%w: invalid load", ErrInvalidMessage)
		}
		if _, exists := a.db.keys[key]; !exists && len(a.db.keys) >= intentCapacity {
			return nil, errors.New("Intent-Aware SDL key window at capacity")
		}
		sample, found := f.pmon.pending[o.Cell]
		delta := sample.load - *o.Value
		inconsistent := found && sample.hasLoad && !f.pmon.received.Before(now.Add(-a.window)) && (delta > .15 || delta < -.15)
		a.db.keys[key] = intentReading{o.Actor, now, inconsistent}
		if o.Namespace != o.Actor {
			a.add(o.Actor, o.Cell, "unauthorized_state_access", now)
		}
		if inconsistent {
			a.add(o.Actor, o.Cell, "telemetry_inconsistency", now)
		}
	case "sdl_read":
		if o.Namespace == "" || o.Value != nil {
			return nil, fmt.Errorf("%w: invalid SDL read", ErrInvalidMessage)
		}
		if read := a.db.keys[key]; read.inconsistent {
			reader := intentActorCell{o.Actor, o.Cell}
			if _, exists := a.db.reading[reader]; !exists && len(a.db.reading) >= intentCapacity {
				return nil, errors.New("Intent-Aware SDL read window at capacity")
			}
			read.at = now
			a.db.reading[reader] = read
			if label, confidence := f.cd.attribution(read.writer); label == "CAI" {
				signals = f.cr.restrict(read.writer, o.Cell, now, confidence)
			}
		}
	default:
		return nil, fmt.Errorf("%w: unknown evidence kind", ErrInvalidMessage)
	}
	f.record(signals)
	return signals, nil
}

func (a *intentState) recentTargets(now time.Time) map[string]bool {
	targets := make(map[string]bool)
	cutoff := now.Add(-a.window)
	for _, d := range a.db.recent {
		if !d.at.Before(cutoff) {
			targets[d.msg.TargetCell] = true
		}
	}
	return targets
}

func validateObservation(o IntentObservation) error {
	if !intentID.MatchString(o.Actor) || !intentID.MatchString(o.Cell) || (o.Namespace != "" && !intentID.MatchString(o.Namespace)) {
		return fmt.Errorf("%w: invalid observation identity", ErrInvalidMessage)
	}
	switch o.Kind {
	case "fault_reproduced", "artifact_mismatch", "coordination_reproduced", "policy_constraint":
		if o.Namespace == "" && o.Value == nil {
			return nil
		}
	case "sdl_write":
		if o.Namespace != "" && o.Value != nil && !math.IsInf(*o.Value, 0) && !math.IsNaN(*o.Value) {
			return nil
		}
	case "sdl_read":
		if o.Namespace != "" && o.Value == nil {
			return nil
		}
	}
	return fmt.Errorf("%w: invalid observation fields", ErrInvalidMessage)
}
