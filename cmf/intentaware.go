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
	// ExtraParameters são aceitos nos escopos além dos três de handover;
	// preenchido por New com os parâmetros de célula dos ParameterGroups
	// quando a detecção guiada por grupos está ligada.
	ExtraParameters map[string]bool `json:"-"`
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
		if !intentID.MatchString(actor) || len(params) > 3+len(cfg.ExtraParameters) {
			return nil, errors.New("invalid Intent-Aware actor scope")
		}
		scope := make(map[string]bool)
		for _, p := range params {
			if !(handoverParam(p) || cfg.ExtraParameters[p]) || scope[p] {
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
//
// A avaliação tem três etapas: assessIntentControl decide sem alterar estado,
// observeIntentProposal registra a proposta e as evidências (também quando a
// decisão é negativa) e commitIntentControl grava a decisão admitida.
func (f *Framework) evaluateIntentControl(msg ControlMessage) (Verdict, error) {
	a, now := f.intent, f.now()
	value, err := f.validateIntentControl(msg)
	if err != nil {
		return Verdict{}, err
	}
	a.prune(now)
	if len(a.db.proposals) >= intentCapacity || len(a.db.evidence) > intentCapacity-2 {
		return Verdict{}, errors.New("Intent-Aware observation window at capacity")
	}
	as := f.assessIntentControl(msg, value, now, intentSim{})
	f.observeIntentProposal(as, now)
	id := f.newID()
	signals := as.signals(id, now)
	v := Verdict{Reason: as.reason, Winner: as.winner, RecordID: id, Conflicts: signals}
	if as.reason == "" {
		if err := f.commitIntentControl(as, id, now); err != nil {
			return Verdict{}, err
		}
		v.Allowed = true
	}
	f.record(signals)
	return v, nil
}

// validateIntentControl confere a forma da proposta e devolve o valor numérico.
func (f *Framework) validateIntentControl(msg ControlMessage) (float64, error) {
	value, valid := parseFinite(msg.TargetValue)
	if !intentID.MatchString(msg.Source) || !intentID.MatchString(msg.TargetCell) || msg.Command != CommandModify ||
		!f.supportedParam(msg.TargetParameter) || !valid || (nonNegativeParam(msg.TargetParameter) && value < 0) {
		if f.cd.groups == nil {
			return 0, fmt.Errorf("%w: Intent-Aware requires one finite, supported handover parameter for a cell", ErrInvalidMessage)
		}
		return 0, fmt.Errorf("%w: Intent-Aware requires one finite parameter of a cell Parameter Group", ErrInvalidMessage)
	}
	span, err := msg.Timespan()
	if err != nil || span <= 0 {
		return 0, fmt.Errorf("%w: positive controlTimespan required", ErrInvalidMessage)
	}
	return value, nil
}

// supportedParam aceita os três parâmetros de handover e, com a detecção
// guiada por grupos ligada, qualquer parâmetro de célula dos ParameterGroups.
func (f *Framework) supportedParam(p string) bool {
	return handoverParam(p) || (f.cd.groups != nil && f.cd.groups.has(TargetCell, p))
}

// nonNegativeParam lista os parâmetros que não aceitam valor negativo.
func nonNegativeParam(p string) bool { return p == "HOHysteresis" || p == "HOTimeToTrigger" }

// intentSim acumula o efeito das propostas anteriores de um mesmo pedido
// atômico, ainda não gravadas, sobre a avaliação das seguintes.
type intentSim struct {
	deviated bool
	accepted int
}

// intentAssessment é o resultado de assessIntentControl.
type intentAssessment struct {
	msg                   ControlMessage
	value                 float64
	registered, deviation bool
	overlap               controlOverlap
	reason, winner        string
}

// assessIntentControl decide sobre uma proposta sem alterar o estado do CM.
func (f *Framework) assessIntentControl(msg ControlMessage, value float64, now time.Time, sim intentSim) intentAssessment {
	a := f.intent
	msg.Timestamp = FormatTimestamp(now)
	as := intentAssessment{msg: msg, value: value}
	scope, registered := a.scopes[msg.Source]
	as.registered = registered
	as.deviation = registered && !scope[msg.TargetParameter]
	for i := len(a.db.proposals) - 1; i >= 0 && !as.deviation; i-- {
		p := a.db.proposals[i]
		if p.at.Before(a.db.bucket) {
			break
		}
		if p.actor == msg.Source && p.cell == msg.TargetCell && p.param == msg.TargetParameter {
			as.deviation = true
		}
	}
	as.overlap = f.cd.detect(msg, value)
	st := f.cr.standing(msg.Source, msg.TargetCell)
	st.deviated = st.deviated || as.deviation || sim.deviated
	st.accepted += sim.accepted
	as.reason, as.winner = f.cr.decide(msg, as.overlap, registered, f.pmon.violating(msg.TargetCell, now, a.window), st, now)
	return as
}

// observeIntentProposal registra a proposta e as evidências que ela gera.
func (f *Framework) observeIntentProposal(as intentAssessment, now time.Time) {
	a, msg := f.intent, as.msg
	if !as.registered {
		a.add(msg.Source, msg.TargetCell, "unregistered_actor", now)
	}
	a.db.proposals = append(a.db.proposals, intentProposal{msg.Source, msg.TargetCell, msg.TargetParameter, now})
	if as.deviation {
		a.add(msg.Source, msg.TargetCell, "conformance_deviation", now)
	}
}

// signals devolve os sinais pré-ação (DCD ou ICD) da proposta.
func (as intentAssessment) signals(id string, now time.Time) []ConflictSignal {
	if len(as.overlap.direct) > 0 {
		return []ConflictSignal{preActionSignal("DCD", "direct", "", as.overlap.direct, id, as.msg, now)}
	}
	if len(as.overlap.indirect) > 0 {
		group := as.overlap.group
		if group == "" {
			group = handoverGroup
		}
		return []ConflictSignal{preActionSignal("ICD", "indirect", group, as.overlap.indirect, id, as.msg, now)}
	}
	return nil
}

// commitIntentControl grava uma decisão admitida no banco e no estado.
func (f *Framework) commitIntentControl(as intentAssessment, id string, now time.Time) error {
	a, msg := f.intent, as.msg
	if len(a.db.recent) >= intentCapacity {
		return errors.New("Intent-Aware decision window at capacity")
	}
	if err := f.pruneStoredControls(now); err != nil {
		return err
	}
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if err := f.db.Store(TableRecentlyChangedParameters, id, raw); err != nil {
		return err
	}
	decision := storedDecision{recordID: id, msg: msg, at: now}
	a.db.recent = append(a.db.recent, decision)
	a.db.active[intentControlKey{msg.TargetParameter, msg.TargetCell}] = decision
	a.db.accepted[intentActorCell{msg.Source, msg.TargetCell}]++
	f.notifyGuidanceChange(msg.TargetCell)
	return nil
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
