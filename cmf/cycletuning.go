package cmf

import (
	"fmt"
)

// CycleTuning overrides the Chord defaults for the sealed-cycle transport.
// Nil values use the corresponding defaults of the reference agent.
type CycleTuning struct {
	RegionMin             *float64 `json:"regionMin,omitempty"`
	ExogenousMargin       *float64 `json:"exogenousMargin,omitempty"`
	ConfidenceThreshold   *float64 `json:"confidenceThreshold,omitempty"`
	EscalationThreshold   *float64 `json:"escalationThreshold,omitempty"`
	PriorAdversarial      *float64 `json:"priorAdversarial,omitempty"`
	TelemetryTolerance    *float64 `json:"telemetryTolerance,omitempty"`
	MaxPerTargetPerCycle  *int     `json:"maxPerTargetPerCycle,omitempty"`
	ConformanceMinActions *int     `json:"conformanceMinActions,omitempty"`
	RestrictCycles        *uint64  `json:"restrictCycles,omitempty"`
	SuspendAfterCycles    *int     `json:"suspendAfterCycles,omitempty"`
	SuspendCycles         *uint64  `json:"suspendCycles,omitempty"`
	Rollback              *bool    `json:"rollback,omitempty"`
}

type cycleTuning struct {
	regionMin, exogenousMargin, confidenceThreshold, escalationThreshold, priorAdversarial, telemetryTolerance float64
	maxPerTarget, conformanceMin, suspendAfter                                                                 int
	restrictCycles, suspendCycles                                                                              uint64
	rollback                                                                                                   bool
}

func resolveCycleTuning(t CycleTuning) (cycleTuning, error) {
	o := cycleTuning{
		regionMin: .8, exogenousMargin: .05, confidenceThreshold: .8, escalationThreshold: .95, priorAdversarial: .1, telemetryTolerance: .15,
		maxPerTarget: 1, conformanceMin: 4, suspendAfter: 3, restrictCycles: 5, suspendCycles: 5, rollback: true,
	}
	overrideTuning(&o.regionMin, t.RegionMin)
	overrideTuning(&o.exogenousMargin, t.ExogenousMargin)
	overrideTuning(&o.confidenceThreshold, t.ConfidenceThreshold)
	overrideTuning(&o.escalationThreshold, t.EscalationThreshold)
	overrideTuning(&o.priorAdversarial, t.PriorAdversarial)
	overrideTuning(&o.telemetryTolerance, t.TelemetryTolerance)
	overrideTuning(&o.maxPerTarget, t.MaxPerTargetPerCycle)
	overrideTuning(&o.conformanceMin, t.ConformanceMinActions)
	overrideTuning(&o.restrictCycles, t.RestrictCycles)
	overrideTuning(&o.suspendAfter, t.SuspendAfterCycles)
	overrideTuning(&o.suspendCycles, t.SuspendCycles)
	overrideTuning(&o.rollback, t.Rollback)
	if !finiteRange(o.regionMin, 0, 1) || !finiteRange(o.exogenousMargin, 0, 1) ||
		!finiteRange(o.confidenceThreshold, 0, 1) || !finiteRange(o.escalationThreshold, o.confidenceThreshold, 1) ||
		!(o.priorAdversarial > 0 && o.priorAdversarial < 1) || !finiteRange(o.telemetryTolerance, 0, 1) ||
		o.maxPerTarget < 1 || o.maxPerTarget > intentCapacity || o.conformanceMin < 1 || o.conformanceMin > intentCapacity ||
		o.suspendAfter < 0 || o.suspendAfter > intentCapacity || o.restrictCycles < 1 || o.restrictCycles > intentCapacity ||
		o.suspendCycles < 1 || o.suspendCycles > intentCapacity {
		return cycleTuning{}, fmt.Errorf("%w: invalid Intent-Aware tuning", ErrInvalidMessage)
	}
	return o, nil
}

func overrideTuning[T any](dst *T, value *T) {
	if value != nil {
		*dst = *value
	}
}
