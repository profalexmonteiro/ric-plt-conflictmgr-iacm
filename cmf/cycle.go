package cmf

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"time"
)

// ErrCycleConflict identifies a stale cycle or an acknowledgement out of order.
var ErrCycleConflict = errors.New("cycle state conflict")

const (
	maxCycleControls     = 256
	maxCycleCells        = 256
	maxCycleEvidence     = 512
	maxConflictPeers     = 4
	tableCycleOperations = "IntentAwareCycleOperations"
)

// ControlValue is a handover parameter in the same units as the NORI API.
type ControlValue struct {
	Parameter string  `json:"parameter"`
	Value     float64 `json:"value"`
}

// UnmarshalJSON distinguishes a submitted zero from a missing control value.
func (v *ControlValue) UnmarshalJSON(data []byte) error {
	var wire struct {
		Parameter string   `json:"parameter"`
		Value     *float64 `json:"value"`
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&wire); err != nil {
		return err
	}
	if wire.Value == nil {
		return errors.New("control value is required")
	}
	*v = ControlValue{Parameter: wire.Parameter, Value: *wire.Value}
	return nil
}

// CycleProposal is one atomic group of parameters proposed by an xApp.
type CycleProposal struct {
	ID         string         `json:"id"`
	Actor      string         `json:"actor"`
	Cell       string         `json:"cell"`
	DurationMS int64          `json:"durationMs"`
	Controls   []ControlValue `json:"controls"`
}

// CycleKPI supplies a trusted per-cell snapshot from the RAN.
type CycleKPI struct {
	Cell         string   `json:"cell"`
	Satisfaction *float64 `json:"satisfaction,omitempty"`
	Load         *float64 `json:"load,omitempty"`
}

// A1Envelope is an operator-provisioned envelope, indexed by actor and parameter.
type A1Envelope struct {
	Actor     string  `json:"actor"`
	Parameter string  `json:"parameter"`
	Min       float64 `json:"min"`
	Max       float64 `json:"max"`
}

// CycleRequest seals all inputs for one logical control cycle.
type CycleRequest struct {
	Sequence         uint64              `json:"sequence"`
	TimeMS           int64               `json:"timeMs"`
	AllowArbitration bool                `json:"allowArbitration"`
	Proposals        []CycleProposal     `json:"proposals,omitempty"`
	KPIs             []CycleKPI          `json:"kpis,omitempty"`
	Evidence         []IntentObservation `json:"evidence,omitempty"`
}

// A1Adjustment records the proposal and effective value after clamping.
type A1Adjustment struct {
	Parameter string  `json:"parameter"`
	Proposed  float64 `json:"proposed"`
	Effective float64 `json:"effective"`
}

// CycleDecision describes the pre-action outcome for a group of controls.
type CycleDecision struct {
	ProposalID string `json:"proposalId"`
	Verdict
	Direct      bool           `json:"direct"`
	Indirect    bool           `json:"indirect"`
	Adjustments []A1Adjustment `json:"adjustments,omitempty"`
	Application string         `json:"application,omitempty"`
}

// CycleOperation is one ordered effect entrusted to the gateway. The gateway
// must deduplicate IDs and apply rollback only if the installed revision matches.
type CycleOperation struct {
	ID               string         `json:"id"`
	Kind             string         `json:"kind"`
	Actor            string         `json:"actor"`
	Cell             string         `json:"cell,omitempty"`
	Controls         []ControlValue `json:"controls,omitempty"`
	ExpectedRevision string         `json:"expectedRevision,omitempty"`
	ExpectedValue    *float64       `json:"expectedValue,omitempty"`
	ThroughCycle     uint64         `json:"throughCycle,omitempty"`
}

// CycleAck reports a definitive outcome. Applied controls require the
// authoritative previous value for each parameter.
type CycleAck struct {
	Sequence    uint64         `json:"sequence"`
	OperationID string         `json:"operationId"`
	Outcome     string         `json:"outcome"`
	Previous    []ControlValue `json:"previous,omitempty"`
}

// CycleStatus exposes the committed decisions and at most one unconfirmed effect.
type CycleStatus struct {
	Sequence  uint64           `json:"sequence"`
	Done      bool             `json:"done"`
	Decisions []CycleDecision  `json:"decisions"`
	Signals   []ConflictSignal `json:"signals,omitempty"`
	Pending   *CycleOperation  `json:"pending,omitempty"`
}

type envelopeKey struct{ actor, parameter string }
type cycleRevision struct {
	operationID, actor string
	previous, value    float64
}
type deferredEffect struct {
	op       CycleOperation
	decision int
	proposal CycleProposal
}
type cycleRun struct {
	adjustments      map[string][]A1Adjustment
	request          CycleRequest
	digest           [sha256.Size]byte
	now              time.Time
	cursor           int
	operationCounter int
	status           CycleStatus
	effects          []deferredEffect
	current          *deferredEffect
	acks             map[string][sha256.Size]byte
}

func finiteRange(value, min, max float64) bool { return value >= min && value <= max }
func validControlValue(parameter string, value float64) bool {
	return handoverParam(parameter) && !math.IsNaN(value) && !math.IsInf(value, 0) &&
		(parameter == "HOMeasurementOffset" || value >= 0)
}

func makeEnvelopes(policies []A1Envelope) (map[envelopeKey]A1Envelope, error) {
	if len(policies) > 1024 {
		return nil, fmt.Errorf("%w: too many A1 envelopes", ErrInvalidMessage)
	}
	out := make(map[envelopeKey]A1Envelope, len(policies))
	for _, p := range policies {
		key := envelopeKey{p.Actor, p.Parameter}
		if _, exists := out[key]; exists || !intentID.MatchString(p.Actor) || !validControlValue(p.Parameter, p.Min) ||
			!validControlValue(p.Parameter, p.Max) || p.Min > p.Max {
			return nil, fmt.Errorf("%w: invalid or duplicated A1 envelope", ErrInvalidMessage)
		}
		out[key] = p
	}
	return out, nil
}

func validateCycle(req CycleRequest) error {
	if req.Sequence == 0 || req.Sequence > 1<<53-1 || req.TimeMS < 0 || req.TimeMS > 1<<53-1 ||
		len(req.Proposals) > maxCycleControls || len(req.KPIs) > maxCycleCells || len(req.Evidence) > maxCycleEvidence {
		return fmt.Errorf("%w: cycle bounds exceeded", ErrInvalidMessage)
	}
	proposals := make(map[string]bool, len(req.Proposals))
	for _, p := range req.Proposals {
		if !intentID.MatchString(p.ID) || !intentID.MatchString(p.Actor) || !intentID.MatchString(p.Cell) ||
			p.DurationMS <= 0 || p.DurationMS > maxControlTimespan.Milliseconds() || len(p.Controls) == 0 || len(p.Controls) > 3 || proposals[p.ID] {
			return fmt.Errorf("%w: invalid proposal", ErrInvalidMessage)
		}
		proposals[p.ID] = true
		seen := make(map[string]bool, len(p.Controls))
		for _, v := range p.Controls {
			if !validControlValue(v.Parameter, v.Value) || seen[v.Parameter] {
				return fmt.Errorf("%w: invalid or duplicate control parameter", ErrInvalidMessage)
			}
			seen[v.Parameter] = true
		}
	}
	cells := make(map[string]bool, len(req.KPIs))
	for _, k := range req.KPIs {
		if !intentID.MatchString(k.Cell) || cells[k.Cell] || (k.Satisfaction == nil && k.Load == nil) ||
			(k.Satisfaction != nil && !finiteRange(*k.Satisfaction, 0, 1)) || (k.Load != nil && !finiteRange(*k.Load, 0, 1)) {
			return fmt.Errorf("%w: invalid or duplicate KPI", ErrInvalidMessage)
		}
		cells[k.Cell] = true
	}
	for _, o := range req.Evidence {
		if err := validateObservation(o); err != nil {
			return err
		}
	}
	return nil
}

func canonicalCycle[T any](v T) ([sha256.Size]byte, T, error) {
	var owned T
	b, err := json.Marshal(v)
	if err != nil {
		return [sha256.Size]byte{}, owned, err
	}
	if err := json.Unmarshal(b, &owned); err != nil {
		return [sha256.Size]byte{}, owned, err
	}
	return sha256.Sum256(b), owned, nil
}

// BeginCycle atomically installs a complete snapshot and resolves until the
// first external effect. It accepts an exact retry of the latest cycle.
func (f *Framework) BeginCycle(req CycleRequest) (CycleStatus, error) {
	if err := validateCycle(req); err != nil {
		return CycleStatus{}, err
	}
	digest, req, err := canonicalCycle(req)
	if err != nil {
		return CycleStatus{}, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.cfg.Intent.CycleOnly {
		return CycleStatus{}, fmt.Errorf("%w: cycle transport disabled", ErrCycleConflict)
	}
	previous := f.cycle
	if previous != nil {
		if req.Sequence == previous.request.Sequence && digest == previous.digest {
			return f.cycleStatus(), nil
		}
		if !previous.status.Done || req.Sequence != previous.request.Sequence+1 || req.TimeMS <= previous.request.TimeMS {
			return CycleStatus{}, fmt.Errorf("%w: finish the current cycle and submit the next sequence", ErrCycleConflict)
		}
	} else if req.Sequence != 1 {
		return CycleStatus{}, fmt.Errorf("%w: first sequence must be 1", ErrCycleConflict)
	}
	now := time.UnixMilli(req.TimeMS).UTC()
	a := f.intent
	if err := f.validateCycleCapacity(req, now); err != nil {
		return CycleStatus{}, err
	}
	if err := f.appendCycleEvent(&req, nil); err != nil {
		return CycleStatus{}, err
	}
	a.prune(now)
	a.cycle = req.Sequence
	a.db.reading = make(map[intentActorCell]intentReading)
	a.db.accepted = make(map[intentActorCell]int)
	a.db.archiveLeases(req.Sequence)
	sort.SliceStable(req.Proposals, func(i, j int) bool { return f.cr.rankOf(req.Proposals[i].Actor) < f.cr.rankOf(req.Proposals[j].Actor) })
	f.cycle = &cycleRun{request: req, digest: digest, now: now, status: CycleStatus{Sequence: req.Sequence, Decisions: []CycleDecision{}},
		adjustments: make(map[string][]A1Adjustment), acks: make(map[string][sha256.Size]byte)}
	f.prepareCycle()
	f.advanceCycle()
	return f.cycleStatus(), nil
}

func (f *Framework) prepareCycle() {
	r, a, p := f.cycle, f.intent, f.pmon
	p.pending = make(map[string]intentSample)
	p.received = r.now
	loads := make(map[string]float64)
	for _, k := range r.request.KPIs {
		if k.Satisfaction != nil {
			p.pending[k.Cell] = intentSample{satisfaction: *k.Satisfaction}
		}
		if k.Load != nil {
			loads[k.Cell] = *k.Load
		}
	}
	for _, o := range r.request.Evidence {
		f.recordCycleObservation(o, loads, r.now)
	}
	counts := make(map[struct{ actor, cell, parameter string }]int)
	seenUnknown := make(map[string]bool)
	for i := range r.request.Proposals {
		q := &r.request.Proposals[i]
		scope, registered := a.scopes[q.Actor]
		if !registered && !seenUnknown[q.Actor] && len(a.scopes) > 0 {
			a.add(q.Actor, q.Cell, "unregistered_actor", r.now)
			seenUnknown[q.Actor] = true
		}
		adjusted := false
		for j, v := range q.Controls {
			if policy, ok := f.envelopes[envelopeKey{q.Actor, v.Parameter}]; ok {
				clamped := math.Max(policy.Min, math.Min(v.Value, policy.Max))
				if clamped != v.Value {
					adjusted = true
					r.adjustments[q.ID] = append(r.adjustments[q.ID], A1Adjustment{v.Parameter, v.Value, clamped})
					q.Controls[j].Value = clamped
				}
			}
			a.db.proposals = append(a.db.proposals, intentProposal{q.Actor, q.Cell, v.Parameter, r.now})
			if registered && !scope[v.Parameter] {
				a.add(q.Actor, q.Cell, "conformance_deviation", r.now)
			}
			key := struct{ actor, cell, parameter string }{q.Actor, q.Cell, v.Parameter}
			counts[key]++
			if counts[key] == 2 {
				a.add(q.Actor, q.Cell, "conformance_deviation", r.now)
			}
		}
		if adjusted {
			a.add(q.Actor, q.Cell, "policy_constraint", r.now)
		}
	}
	findings := p.evaluateRound(a.recentTargets(r.now), r.now, a.window, a.tuning, true)
	f.cycleSignals(f.cr.respondToEpisodes(f.cd, p, findings, r.now))
	p.previous = p.pending
	// A tainted read is itself part of the retained evidence, even if
	// quarantine prevented any subsequent command from reaching the RAN.
	tainted := make(map[string]string)
	for _, t := range a.db.taints {
		tainted[t.writer] = t.cell
	}
	for _, actor := range sortedIntentKeys(tainted) {
		if label, confidence := f.cd.attribution(actor); label == "CAI" {
			f.cycleSignals(f.cr.restrict(actor, tainted[actor], r.now, confidence))
		}
	}
	for _, actor := range sortedIntentKeys(a.db.restrictedCycles) {
		if through := a.db.restrictedCycles[actor]; through >= a.cycle {
			r.effects = append(r.effects, deferredEffect{op: CycleOperation{ID: r.newOperationID(), Kind: "sdl_restrict", Actor: actor, ThroughCycle: through}})
		}
	}
}

func (f *Framework) recordCycleObservation(o IntentObservation, loads map[string]float64, now time.Time) {
	a := f.intent
	key := intentSDLKey{o.Namespace, o.Cell}
	switch o.Kind {
	case "sdl_write":
		load, known := loads[o.Cell]
		bad := known && math.Abs(load-*o.Value) > a.tuning.telemetryTolerance
		a.db.keys[key] = intentReading{o.Actor, now, bad}
		if o.Namespace != o.Actor {
			a.add(o.Actor, o.Cell, "unauthorized_state_access", now)
		}
		if bad {
			a.add(o.Actor, o.Cell, "telemetry_inconsistency", now)
		}
	case "sdl_read":
		if k := a.db.keys[key]; k.inconsistent {
			k.at = now
			a.db.reading[intentActorCell{o.Actor, o.Cell}] = k
			a.db.taints = append(a.db.taints, cycleTaint{actor: o.Actor, writer: k.writer, cell: o.Cell, at: now})
		}
	default:
		a.add(o.Actor, o.Cell, o.Kind, now)
	}
}

func (f *Framework) cycleSignals(signals []ConflictSignal) {
	f.cycle.status.Signals = append(f.cycle.status.Signals, signals...)
	if !f.replayingCycle {
		f.record(signals)
	}
}

func (f *Framework) advanceCycle() {
	r := f.cycle
	for {
		if len(r.effects) > 0 {
			e := r.effects[0]
			r.effects = r.effects[1:]
			r.current = &e
			return
		}
		if r.cursor >= len(r.request.Proposals) {
			r.status.Done = true
			return
		}
		proposal := r.request.Proposals[r.cursor]
		r.cursor++
		decision := f.evaluateCycleProposal(proposal)
		r.status.Decisions = append(r.status.Decisions, decision)
		f.cycleSignals(decision.Conflicts)
		if decision.Allowed {
			r.current = &deferredEffect{op: CycleOperation{ID: decision.RecordID, Kind: "apply", Actor: proposal.Actor, Cell: proposal.Cell, Controls: proposal.Controls},
				decision: len(r.status.Decisions) - 1, proposal: proposal}
			return
		}
		if decision.Reason == "restricted" || decision.Reason == "suspended" {
			f.queueRollback(proposal.Actor)
		}
	}
}

func (f *Framework) evaluateCycleProposal(q CycleProposal) CycleDecision {
	r := f.cycle
	d := CycleDecision{ProposalID: q.ID, Adjustments: r.adjustments[q.ID], Verdict: Verdict{RecordID: r.newOperationID()}}
	preference := map[string]int{"quarantined": 1, "restricted": 2, "suspended": 3, "throttled": 4, "priority": 5, "": 6}
	for _, v := range q.Controls {
		m := cycleMessage(q, v, r.now)
		active := f.cd.detect(m, v.Value)
		context := f.cycleOverlap(q, m, v.Value, active)
		if len(context.direct) > 0 {
			d.Direct = true
			d.Conflicts = append(d.Conflicts, preActionSignal("DCD", "direct", "", context.direct, d.RecordID, m, r.now))
		} else if len(context.indirect) > 0 {
			d.Indirect = true
			d.Conflicts = append(d.Conflicts, preActionSignal("ICD", "indirect", handoverGroup, context.indirect, d.RecordID, m, r.now))
		}
		reason, winner := f.cr.decideCycle(m, active, f.pmon.cycleViolation(q.Cell), r.request.AllowArbitration, r.now)
		if preference[reason] < preference[d.Reason] {
			d.Reason, d.Winner = reason, winner
		}
	}
	d.Allowed = d.Reason == ""
	return d
}

func (f *Framework) cycleOverlap(self CycleProposal, m ControlMessage, value float64, out controlOverlap) controlOverlap {
	for _, proposal := range f.cycle.request.Proposals {
		if len(out.direct) >= maxConflictPeers && len(out.indirect) >= maxConflictPeers {
			break
		}
		if proposal.Actor == self.Actor || proposal.Cell != self.Cell {
			continue
		}
		for _, p := range proposal.Controls {
			other := storedDecision{recordID: proposal.ID, msg: cycleMessage(proposal, p, f.cycle.now), at: f.cycle.now}
			if p.Parameter != m.TargetParameter {
				if len(out.indirect) < maxConflictPeers {
					out.indirect = append(out.indirect, other)
				}
			} else if p.Value != value && len(out.direct) < maxConflictPeers {
				out.direct = append(out.direct, other)
			}
		}
	}
	return out
}

func cycleMessage(p CycleProposal, v ControlValue, now time.Time) ControlMessage {
	return ControlMessage{Source: p.Actor, TargetCell: p.Cell, TargetParameter: v.Parameter, TargetValue: strconv.FormatFloat(v.Value, 'g', -1, 64),
		Command: CommandModify, Timestamp: FormatTimestamp(now), ControlTimespan: strconv.FormatInt(p.DurationMS, 10)}
}

func (f *Framework) queueRollback(actor string) {
	if !f.intent.tuning.rollback {
		return
	}
	r := f.cycle
	var keys []intentControlKey
	for k, v := range f.revisions {
		if v.actor == actor {
			keys = append(keys, k)
		}
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].cell != keys[j].cell {
			return keys[i].cell < keys[j].cell
		}
		return keys[i].param < keys[j].param
	})
	for _, k := range keys {
		rev := f.revisions[k]
		value := rev.value
		f.cycle.effects = append(f.cycle.effects, deferredEffect{op: CycleOperation{ID: r.newOperationID(), Kind: "rollback", Actor: actor, Cell: k.cell,
			Controls: []ControlValue{{Parameter: k.param, Value: rev.previous}}, ExpectedRevision: rev.operationID, ExpectedValue: &value}})
	}
}

// AcknowledgeCycle records a definitive effect before resolving the next one.
// A failed SDL restriction stays pending. Exact acknowledgement retries are safe.
func (f *Framework) AcknowledgeCycle(ack CycleAck) (CycleStatus, error) {
	if len(ack.Previous) > 3 {
		return CycleStatus{}, fmt.Errorf("%w: too many previous values", ErrInvalidMessage)
	}
	digest, ack, err := canonicalCycle(ack)
	if err != nil {
		return CycleStatus{}, fmt.Errorf("%w: malformed acknowledgement", ErrInvalidMessage)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	r := f.cycle
	if r == nil || r.request.Sequence != ack.Sequence {
		return CycleStatus{}, ErrCycleConflict
	}
	if saved, seen := r.acks[ack.OperationID]; seen {
		if saved != digest {
			return CycleStatus{}, ErrCycleConflict
		}
		return f.cycleStatus(), nil
	}
	e := r.current
	if e == nil || e.op.ID != ack.OperationID {
		return CycleStatus{}, ErrCycleConflict
	}
	if err := verifyAck(e.op, ack); err != nil {
		return CycleStatus{}, err
	}
	if err := f.appendCycleEvent(nil, &ack); err != nil {
		return CycleStatus{}, err
	}
	f.commitCycleEffect(*e, ack)
	if !f.replayingCycle && f.onCycleCommit != nil {
		f.onCycleCommit(cloneCycleOperation(e.op), ack.Outcome)
	}
	r.acks[e.op.ID] = digest
	r.current = nil
	f.advanceCycle()
	return f.cycleStatus(), nil
}

func verifyAck(op CycleOperation, ack CycleAck) error {
	switch op.Kind {
	case "sdl_restrict":
		if ack.Outcome != "applied" {
			return fmt.Errorf("%w: SDL restriction remains pending", ErrCycleConflict)
		}
	case "rollback":
		if ack.Outcome != "applied" && ack.Outcome != "stale" {
			return fmt.Errorf("%w: rollback must be applied or superseded", ErrCycleConflict)
		}
	case "apply":
		if ack.Outcome == "applied" {
			seen := make(map[string]bool)
			for _, v := range ack.Previous {
				if !validControlValue(v.Parameter, v.Value) || seen[v.Parameter] {
					return fmt.Errorf("%w: invalid previous value", ErrInvalidMessage)
				}
				seen[v.Parameter] = true
			}
			if len(seen) != len(op.Controls) {
				return fmt.Errorf("%w: missing previous values", ErrInvalidMessage)
			}
			for _, v := range op.Controls {
				if !seen[v.Parameter] {
					return fmt.Errorf("%w: missing previous parameter value", ErrInvalidMessage)
				}
			}
			return nil
		}
		if ack.Outcome != "rejected" {
			return fmt.Errorf("%w: unknown apply outcome", ErrInvalidMessage)
		}
	}
	if len(ack.Previous) != 0 {
		return fmt.Errorf("%w: unexpected previous values", ErrInvalidMessage)
	}
	return nil
}

func (f *Framework) commitCycleEffect(e deferredEffect, ack CycleAck) {
	a, r := f.intent, f.cycle
	switch e.op.Kind {
	case "apply":
		r.status.Decisions[e.decision].Application = ack.Outcome
		if ack.Outcome != "applied" {
			return
		}
		previous := make(map[string]float64, len(ack.Previous))
		for _, v := range ack.Previous {
			previous[v.Parameter] = v.Value
		}
		for _, v := range e.op.Controls {
			k := intentControlKey{v.Parameter, e.op.Cell}
			before := previous[v.Parameter]
			old, ok := f.revisions[k]
			if ok && old.actor == e.op.Actor && old.value == before {
				before = old.previous
			}
			f.revisions[k] = cycleRevision{e.op.ID, e.op.Actor, before, v.Value}
			d := storedDecision{recordID: e.op.ID, msg: cycleMessage(e.proposal, v, r.now), at: r.now}
			a.db.active[k] = d
			a.db.recent = append(a.db.recent, d)
			a.db.accepted[intentActorCell{e.op.Actor, e.op.Cell}]++
		}
	case "rollback":
		k := intentControlKey{e.op.Controls[0].Parameter, e.op.Cell}
		if rev, ok := f.revisions[k]; ok && rev.operationID == e.op.ExpectedRevision {
			delete(f.revisions, k)
			delete(a.db.active, k)
		}
	}
}

func (f *Framework) cycleStatus() CycleStatus {
	r := f.cycle
	s := r.status
	s.Decisions = append([]CycleDecision{}, s.Decisions...)
	for i, d := range s.Decisions {
		copy := make([]ConflictSignal, 0, len(d.Conflicts))
		for _, signal := range d.Conflicts {
			copy = append(copy, cloneSignal(signal))
		}
		s.Decisions[i].Conflicts = copy
		s.Decisions[i].Adjustments = append([]A1Adjustment(nil), d.Adjustments...)
	}
	s.Signals = make([]ConflictSignal, 0, len(r.status.Signals))
	for _, signal := range r.status.Signals {
		s.Signals = append(s.Signals, cloneSignal(signal))
	}
	if r.current != nil {
		op := cloneCycleOperation(r.current.op)
		s.Pending = &op
	}
	return s
}

func cloneCycleOperation(op CycleOperation) CycleOperation {
	op.Controls = append([]ControlValue(nil), op.Controls...)
	if op.ExpectedValue != nil {
		v := *op.ExpectedValue
		op.ExpectedValue = &v
	}
	return op
}

func (r *cycleRun) newOperationID() string {
	r.operationCounter++
	return fmt.Sprintf("%d.%x.%d", r.request.Sequence, r.digest[:8], r.operationCounter)
}

func (f *Framework) validateCycleCapacity(req CycleRequest, now time.Time) error {
	a := f.intent
	cutoff := now.Add(-a.window)
	var evidence, recent, taints, proposals int
	for _, p := range a.db.proposals {
		if !p.at.Before(cutoff) {
			proposals++
		}
	}
	for _, e := range a.db.evidence {
		if !e.at.Before(cutoff) {
			evidence++
		}
	}
	for _, d := range a.db.recent {
		span, _ := d.msg.Timespan()
		if !d.at.Before(cutoff) || now.Before(d.at.Add(span)) {
			recent++
		}
	}
	for _, t := range a.db.taints {
		if !t.at.Before(cutoff) {
			taints++
		}
	}
	revisionKeys := make(map[intentControlKey]bool)
	for k := range f.revisions {
		revisionKeys[k] = true
	}
	for _, p := range req.Proposals {
		for _, v := range p.Controls {
			revisionKeys[intentControlKey{v.Parameter, p.Cell}] = true
		}
	}
	sdlKeys := make(map[intentSDLKey]bool)
	for k := range a.db.keys {
		sdlKeys[k] = true
	}
	for _, o := range req.Evidence {
		if o.Kind == "sdl_write" {
			sdlKeys[intentSDLKey{o.Namespace, o.Cell}] = true
		}
	}
	cells := make(map[string]bool)
	for cell := range f.pmon.episodes {
		cells[cell] = true
	}
	for _, k := range req.KPIs {
		if k.Satisfaction != nil {
			if *k.Satisfaction < a.tuning.regionMin {
				cells[k.Cell] = true
			} else {
				delete(cells, k.Cell)
			}
		}
	}
	if proposals+len(req.Proposals)*3 > intentCapacity || evidence+len(req.Evidence)*2+len(req.Proposals)*7 > intentCapacity || recent+len(req.Proposals)*3 > intentCapacity ||
		len(sdlKeys) > intentCapacity || taints+len(req.Evidence) > intentCapacity || len(revisionKeys) > intentCapacity ||
		len(cells) > maxCycleCells {
		return fmt.Errorf("%w: evidence or revision window at capacity", ErrCycleConflict)
	}
	// Reserve space for acknowledgements before allowing any external action.
	effects := len(req.Proposals) + len(revisionKeys) + len(a.db.restrictedCycles) + len(req.Evidence) + len(a.db.recent)
	raw, err := json.Marshal(req)
	if err != nil {
		return err
	}
	if f.cycleJournalLen+effects+1 > maxCycleJournalRecords || f.cycleJournalBytes+len(raw)*2+effects*1024+2048 > maxCycleJournalBytes {
		return fmt.Errorf("%w: insufficient cycle journal capacity", ErrCycleConflict)
	}
	return nil
}
