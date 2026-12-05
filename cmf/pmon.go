package cmf

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

type intentSample struct {
	satisfaction, load float64
	hasLoad            bool
}
type intentEpisode struct {
	reference map[string]intentSample
	last      time.Time
	rounds    int
	reported  string
}

// PMon agrega os relatórios de cada rodada NORI pelo timestamp do PM.
type PMon struct {
	round, received   time.Time
	pending, previous map[string]intentSample
	episodes          map[string]intentEpisode
	lastAnalysis      time.Time
}

func (f *Framework) HandlePMData(pm PMData) ([]ConflictSignal, error) {
	if f.CycleOnly() {
		return nil, fmt.Errorf("%w: include KPIs in the sealed cycle", ErrCycleConflict)
	}
	if len(pm.Event.Data.Attributes) > maxPMAttributes || !intentID.MatchString(pm.Source.ID) {
		return nil, fmt.Errorf("%w: invalid PM source or report size", ErrInvalidMessage)
	}
	sample, ok := parseIntentPM(pm)
	if !ok {
		return nil, nil
	}
	stamp, err := ParseTimestamp(pm.Event.Timestamp)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid PM timestamp", ErrInvalidMessage)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	now := f.now()
	if skew := now.Sub(stamp); skew > f.cfg.MaxClockSkew || -skew > f.cfg.MaxClockSkew {
		return nil, fmt.Errorf("%w: PM timestamp outside clock tolerance", ErrInvalidMessage)
	}
	a := f.intent
	a.prune(now)
	p := f.pmon
	if stamp.Before(p.round) {
		return nil, nil
	}
	var signals []ConflictSignal
	if stamp.After(p.round) {
		if len(p.pending) > 0 && !p.received.Before(now.Add(-a.window)) {
			findings := p.evaluateRound(a.recentTargets(now), now, a.window, a.tuning, false)
			signals = f.cr.respondToEpisodes(f.cd, p, findings, now)
			p.previous = p.pending
		} else {
			p.previous = nil
		}
		p.pending = make(map[string]intentSample)
		p.round = stamp
	}
	if _, exists := p.pending[pm.Source.ID]; !exists && len(p.pending) >= 256 {
		return nil, fmt.Errorf("%w: too many PM cells", ErrInvalidMessage)
	}
	p.received = now
	p.pending[pm.Source.ID] = sample
	f.record(signals)
	return signals, nil
}

func parseIntentPM(pm PMData) (intentSample, bool) {
	var sample intentSample
	var have bool
	for _, attr := range pm.Event.Data.Attributes {
		v, ok := parseFinite(attr.Value)
		if !ok {
			continue
		}
		switch attr.Name {
		case satisfactionAttribute:
			if v >= 0 && v <= 1000 {
				sample.satisfaction = v / 1000
				have = true
			}
		case "RRU.PrbUsedDl":
			// The NORI experiment provisions 100 downlink PRBs per cell.
			if v >= 0 && v <= 100 {
				sample.load = v / 100
				sample.hasLoad = true
			}
		}
	}
	return sample, have
}

func parseFinite(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

// evaluateRound encerra episódios recuperados e devolve células cuja
// degradação excede a variação de fundo.
func (p *PMon) evaluateRound(touched map[string]bool, now time.Time, window time.Duration, tuning cycleTuning, keepMissing bool) []string {
	for cell, ep := range p.episodes {
		if !keepMissing && ep.last.Before(now.Add(-window)) {
			delete(p.episodes, cell)
		}
	}
	var findings []string
	for _, cell := range sortedIntentKeys(p.pending) {
		value := p.pending[cell].satisfaction
		if value >= tuning.regionMin {
			delete(p.episodes, cell)
			continue
		}
		ep, open := p.episodes[cell]
		if !open {
			ep.reference = p.previous
			if keepMissing && len(ep.reference) == 0 {
				ep.reference = p.pending
			}
		}
		ep.last = now
		ep.rounds++
		p.episodes[cell] = ep
		ref, measured := ep.reference[cell]
		if measured && value-ref.satisfaction-intentBackground(cell, p.pending, ep.reference, touched) <= -tuning.exogenousMargin {
			findings = append(findings, cell)
		}
	}
	return findings
}

func (p *PMon) violating(cell string, now time.Time, window time.Duration) bool {
	ep, ok := p.episodes[cell]
	return ok && !ep.last.Before(now.Add(-window))
}

// intentBackground measures the median change outside cells with recent
// control actions, using the same reference round as the affected cell.
func intentBackground(affected string, samples, reference map[string]intentSample, touched map[string]bool) float64 {
	var delta []float64
	for cell, sample := range samples {
		if before, ok := reference[cell]; ok && cell != affected && !touched[cell] {
			delta = append(delta, sample.satisfaction-before.satisfaction)
		}
	}
	if len(delta) == 0 {
		return 0
	}
	sort.Float64s(delta)
	n := len(delta)
	return (delta[(n-1)/2] + delta[n/2]) / 2
}

func (p *PMon) cycleViolation(cell string) bool {
	_, ok := p.episodes[cell]
	return ok
}
