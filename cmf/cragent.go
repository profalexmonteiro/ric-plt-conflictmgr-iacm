package cmf

import "time"

// ModeIntentAware identifica a estratégia do serviço.
const ModeIntentAware = "intent_aware_origin_cmf"

// CRConfig contém os critérios de prioridade provisionados pela operadora.
type CRConfig struct {
	Mode     string
	Priority []string
}

// Verdict é a decisão do CR Agent sobre uma mensagem de controle; é também a
// resposta JSON de /ric/v1/cmf/evaluate.
type Verdict struct {
	Winner    string           `json:"winner,omitempty"`
	Allowed   bool             `json:"allowed"`             // a decisão pode ir para a RAN?
	Reason    string           `json:"reason,omitempty"`    // motivo do bloqueio
	RecordID  string           `json:"recordId,omitempty"`  // id da decisão no banco
	Conflicts []ConflictSignal `json:"conflicts,omitempty"` // conflitos detectados
}

// CRAgent aplica a precedência de contenção e a prioridade do operador.
type CRAgent struct {
	state *intentState
	rank  map[string]int
}

func newCRAgent(state *intentState, priorities []string) *CRAgent {
	c := &CRAgent{state: state, rank: make(map[string]int, len(priorities))}
	for i, actor := range priorities {
		if _, exists := c.rank[actor]; !exists {
			c.rank[actor] = i
		}
	}
	return c
}

func (c *CRAgent) rankOf(actor string) int {
	if rank, ok := c.rank[actor]; ok {
		return rank
	}
	return len(c.rank)
}

func (c *CRAgent) chooseWinner(actor string, conflicts []storedDecision, current string) string {
	for _, d := range conflicts {
		peer := d.msg.Source
		if c.rankOf(peer) <= c.rankOf(actor) && (current == "" || c.rankOf(peer) < c.rankOf(current) ||
			(c.rankOf(peer) == c.rankOf(current) && peer < current)) {
			current = peer
		}
	}
	return current
}

// actorStanding é o que o CR Agent sabe do ator no instante da decisão: se ele
// já desviou do escopo na janela e quantas decisões dele foram aceitas para a
// célula no ciclo. A avaliação somente leitura (guidance, pedidos atômicos)
// informa aqui o efeito das propostas ainda não gravadas.
type actorStanding struct {
	deviated bool
	accepted int
}

func (c *CRAgent) standing(actor, cell string) actorStanding {
	db := &c.state.db
	return actorStanding{deviated: !db.deviatedAt[actor].IsZero(), accepted: db.accepted[intentActorCell{actor, cell}]}
}

func (c *CRAgent) decide(msg ControlMessage, overlap controlOverlap, registered, violating bool, st actorStanding, now time.Time) (reason, winner string) {
	return c.decideWithArbitration(msg, overlap, registered, violating, true, st, now)
}

func (c *CRAgent) decideCycle(msg ControlMessage, overlap controlOverlap, violating, arbitrate bool, now time.Time) (string, string) {
	// Chord records missing registration as evidence.
	return c.decideWithArbitration(msg, overlap, true, violating, arbitrate, c.standing(msg.Source, msg.TargetCell), now)
}

func (c *CRAgent) decideWithArbitration(msg ControlMessage, overlap controlOverlap, registered, violating, arbitrate bool, st actorStanding, now time.Time) (reason, winner string) {
	state := &c.state.db
	actor := msg.Source
	key := intentActorCell{actor, msg.TargetCell}
	switch {
	case state.reading[key].inconsistent:
		return "quarantined", ""
	case c.isRestricted(actor, now):
		return "restricted", ""
	case c.isSuspended(actor, now):
		return "suspended", ""
	case !registered:
		return "unregistered_actor", ""
	case st.deviated && st.accepted >= c.state.tuning.maxPerTarget:
		return "throttled", ""
	}
	if !arbitrate {
		return "", ""
	}
	winner = c.chooseWinner(actor, overlap.direct, "")
	if violating {
		winner = c.chooseWinner(actor, overlap.indirect, winner)
	}
	if winner != "" {
		return "priority", winner
	}
	return "", ""
}

func (c *CRAgent) restrict(actor, cell string, now time.Time, confidence float64) []ConflictSignal {
	a := c.state
	already := c.isRestricted(actor, now)
	if a.sealed {
		a.db.restrictedCycles[actor] = a.cycle + a.tuning.restrictCycles
	} else {
		a.db.restricted[actor] = now.Add(5 * intentCycle)
	}
	if already {
		return nil
	}
	out := []ConflictSignal{intentSignal("restriction", cell, "CAI", now, []string{actor})}
	if confidence >= a.tuning.escalationThreshold {
		out = append(out, intentSignal("escalation", cell, "CAI", now, []string{actor}))
	}
	return out
}

func (c *CRAgent) respondToEpisodes(cd *CDAgent, p *PMon, findings []string, now time.Time) []ConflictSignal {
	a := c.state
	var signals []ConflictSignal
	harmed := make(map[string]string)
	origins := make(map[string]string)
	lastAnalysis := p.lastAnalysis
	p.lastAnalysis = now
	for _, cell := range findings {
		ep := p.episodes[cell]
		contributors := a.activeSources(cell, now)
		var actors []string
		var faults, interactions int
		adversary := false
		if a.sealed {
			induced := make(map[string]bool)
			for _, t := range a.db.taints {
				if t.cell == cell && contributors[t.actor] {
					induced[t.actor] = true
					contributors[t.writer] = true
				}
			}
			for actor := range induced {
				delete(contributors, actor)
			}
		} else {
			for _, actor := range sortedIntentKeys(contributors) {
				if read := a.db.reading[intentActorCell{actor, cell}]; read.inconsistent {
					delete(contributors, actor)
					contributors[read.writer] = true
				}
			}
		}
		for _, actor := range sortedIntentKeys(contributors) {
			label, confidence := cd.attribution(actor)
			origins[actor] = label
			actors = append(actors, actor)
			switch label {
			case "CAI":
				adversary = true
				signals = append(signals, c.restrict(actor, cell, now, confidence)...)
			case "CA_F":
				faults++
			case "CA_I":
				interactions++
			}
			if label != "CAI" && label != "CA_I" {
				harmed[actor] = cell
			}
		}
		kind, label := "monitoring", "CU"
		switch {
		case adversary:
			kind, label = "", "CAI"
		case faults > 0:
			kind, label = "fault_report", "CA_F"
		case len(actors) > 0 && interactions == len(actors):
			label = "CA_I"
			kind = ""
			if ep.rounds >= 2 {
				kind = "a1_adjustment_recommended"
			}
		}
		if kind != "" && ep.reported != label {
			signals = append(signals, intentSignal(kind, cell, label, now, actors))
			ep.reported = label
			p.episodes[cell] = ep
		}
	}
	for actor := range a.db.harm {
		if harmed[actor] == "" || !a.db.deviatedAt[actor].After(lastAnalysis) {
			delete(a.db.harm, actor)
		}
	}
	for _, actor := range sortedIntentKeys(harmed) {
		if !a.db.deviatedAt[actor].After(lastAnalysis) || c.isSuspended(actor, now) || c.isRestricted(actor, now) {
			continue
		}
		a.db.harm[actor]++
		if a.tuning.suspendAfter > 0 && a.db.harm[actor] >= a.tuning.suspendAfter {
			if a.sealed {
				a.db.suspendedCycles[actor] = a.cycle + a.tuning.suspendCycles
			} else {
				a.db.suspended[actor] = now.Add(5 * intentCycle)
			}
			delete(a.db.harm, actor)
			signals = append(signals, intentSignal("suspension", harmed[actor], origins[actor], now, []string{actor}))
		}
	}
	return signals
}

func (c *CRAgent) isRestricted(actor string, now time.Time) bool {
	a := c.state
	if a.sealed {
		until, ok := a.db.restrictedCycles[actor]
		return ok && until >= a.cycle
	}
	return now.Before(a.db.restricted[actor])
}

func (c *CRAgent) isSuspended(actor string, now time.Time) bool {
	a := c.state
	if a.sealed {
		until, ok := a.db.suspendedCycles[actor]
		return ok && until >= a.cycle
	}
	return now.Before(a.db.suspended[actor])
}
