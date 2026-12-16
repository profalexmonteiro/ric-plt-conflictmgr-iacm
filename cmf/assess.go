// Avaliação somente leitura (E2 Guidance, WP2) e avaliação atômica de pedidos
// com vários parâmetros (E2 Control API com imposição do veredito, WP7).

package cmf

import (
	"errors"
	"fmt"
	"strconv"
	"time"
)

// ErrControlSet indica um pedido atômico malformado (HTTP 400 na API).
var ErrControlSet = fmt.Errorf("%w: invalid control set", ErrInvalidMessage)

// Guidance é a orientação do CM para uma ação proposta (RICARCH §9.3.3.1): se
// ela conflita e, se sim, como alterá-la. Produzi-la não altera nenhuma tabela
// nem o estado de decisão do CM.
type Guidance struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason,omitempty"`
	Winner  string `json:"winner,omitempty"`
	// Recommendation, quando presente, é um valor com o qual a proposta seria
	// admitida no estado atual (o valor em vigor do parâmetro). Ausente quando
	// nenhum valor resolve: ator contido, ou conflito indireto com KPI violado.
	Recommendation *Recommendation  `json:"recommendation,omitempty"`
	Conflicts      []ConflictSignal `json:"conflicts,omitempty"`
}

// Recommendation é a alteração sugerida para uma proposta conflitante.
type Recommendation struct {
	TargetParameter string `json:"targetParameter"`
	TargetValue     string `json:"targetValue"`
	Rationale       string `json:"rationale"`
}

// PreviewControl avalia msg como EvaluateControl, sem registrar proposta,
// evidência, decisão nem sinal.
func (f *Framework) PreviewControl(msg ControlMessage) (Guidance, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.CycleOnly() {
		return Guidance{}, fmt.Errorf("%w: submit a sealed control cycle", ErrCycleConflict)
	}
	msg, err := f.normalize(msg)
	if err != nil {
		return Guidance{}, err
	}
	value, err := f.validateIntentControl(msg)
	if err != nil {
		return Guidance{}, err
	}
	now := f.now()
	f.intent.prune(now)
	as := f.assessIntentControl(msg, value, now, intentSim{})
	g := Guidance{Allowed: as.reason == "", Reason: as.reason, Winner: as.winner, Conflicts: as.signals("", now)}
	if !g.Allowed {
		g.Recommendation = f.recommend(as, now)
	}
	return g, nil
}

// recommend procura um valor admitido: no conflito direto, adotar o valor em
// vigor do vencedor elimina a divergência. Só devolve a recomendação depois de
// confirmar, também sem efeito colateral, que ela seria admitida.
func (f *Framework) recommend(as intentAssessment, now time.Time) *Recommendation {
	if as.reason != "priority" || len(as.overlap.direct) == 0 {
		return nil
	}
	current := as.overlap.direct[0].msg.TargetValue
	value, ok := parseFinite(current)
	if !ok {
		return nil
	}
	msg := as.msg
	msg.TargetValue = current
	if again := f.assessIntentControl(msg, value, now, intentSim{}); again.reason != "" {
		return nil
	}
	return &Recommendation{TargetParameter: msg.TargetParameter, TargetValue: current,
		Rationale: "align with the value in force set by " + as.winner}
}

// ControlSetVerdict é o veredito de um pedido atômico: ou todos os parâmetros
// são admitidos, ou nenhum.
type ControlSetVerdict struct {
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason,omitempty"`
	Winner  string `json:"winner,omitempty"`
	// Failed é o índice do primeiro parâmetro recusado (-1 se admitido).
	Failed    int              `json:"failed"`
	Verdicts  []Verdict        `json:"verdicts"`
	Conflicts []ConflictSignal `json:"conflicts,omitempty"`
}

// EvaluateControlSet avalia, de forma atômica, os parâmetros de um mesmo RIC
// Control (WP7): mesmo xApp, mesma célula, parâmetros distintos. Se algum for
// recusado, nenhum é gravado; a proposta recusada deixa as mesmas evidências
// que deixaria se enviada sozinha. Se todos forem admitidos, são gravados na
// ordem do pedido.
func (f *Framework) EvaluateControlSet(msgs []ControlMessage) (ControlSetVerdict, error) {
	if len(msgs) == 0 || len(msgs) > maxControlSet {
		return ControlSetVerdict{}, fmt.Errorf("%w: 1 to %d parameters required", ErrControlSet, maxControlSet)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.CycleOnly() {
		return ControlSetVerdict{}, fmt.Errorf("%w: submit a sealed control cycle", ErrCycleConflict)
	}
	msgs = append([]ControlMessage(nil), msgs...)
	values := make([]float64, len(msgs))
	seen := make(map[string]bool)
	for i := range msgs {
		m, err := f.normalize(msgs[i])
		if err != nil {
			return ControlSetVerdict{}, err
		}
		if values[i], err = f.validateIntentControl(m); err != nil {
			return ControlSetVerdict{}, err
		}
		if i > 0 && (m.Source != msgs[0].Source || m.TargetCell != msgs[0].TargetCell) {
			return ControlSetVerdict{}, fmt.Errorf("%w: one source and one cell per request", ErrControlSet)
		}
		if seen[m.TargetParameter] {
			return ControlSetVerdict{}, fmt.Errorf("%w: repeated parameter %s", ErrControlSet, m.TargetParameter)
		}
		seen[m.TargetParameter] = true
		msgs[i] = m
	}
	a, now := f.intent, f.now()
	a.prune(now)
	if len(a.db.proposals)+len(msgs) > intentCapacity || len(a.db.evidence)+2*len(msgs) > intentCapacity {
		return ControlSetVerdict{}, errors.New("Intent-Aware observation window at capacity")
	}
	if len(a.db.recent)+len(msgs) > intentCapacity {
		return ControlSetVerdict{}, errors.New("Intent-Aware decision window at capacity")
	}
	assessments := make([]intentAssessment, len(msgs))
	var sim intentSim
	for i, m := range msgs {
		as := f.assessIntentControl(m, values[i], now, sim)
		assessments[i] = as
		if as.reason != "" {
			return f.rejectControlSet(as, i, len(msgs), now), nil
		}
		sim.deviated = sim.deviated || as.deviation
		sim.accepted++
	}
	out := ControlSetVerdict{Allowed: true, Failed: -1}
	for _, as := range assessments {
		f.observeIntentProposal(as, now)
		id := f.newID()
		signals := as.signals(id, now)
		if err := f.commitIntentControl(as, id, now); err != nil {
			return ControlSetVerdict{}, err
		}
		f.record(signals)
		out.Conflicts = append(out.Conflicts, signals...)
		out.Verdicts = append(out.Verdicts, Verdict{Allowed: true, RecordID: id, Conflicts: signals})
	}
	f.emit("ControlSetVerdict", out)
	return out, nil
}

// rejectControlSet registra a proposta recusada (como uma avaliação isolada) e
// monta o veredito do pedido inteiro.
func (f *Framework) rejectControlSet(as intentAssessment, failed, n int, now time.Time) ControlSetVerdict {
	f.observeIntentProposal(as, now)
	id := f.newID()
	signals := as.signals(id, now)
	f.record(signals)
	out := ControlSetVerdict{Reason: as.reason, Winner: as.winner, Failed: failed, Conflicts: signals,
		Verdicts: make([]Verdict, n)}
	for i := range out.Verdicts {
		out.Verdicts[i] = Verdict{Reason: "not_evaluated"}
	}
	out.Verdicts[failed] = Verdict{Reason: as.reason, Winner: as.winner, RecordID: id, Conflicts: signals}
	for i := 0; i < failed; i++ {
		out.Verdicts[i].Reason = "rolled_back:" + strconv.Itoa(failed)
	}
	f.emit("ControlSetVerdict", out)
	return out
}

// maxControlSet limita os parâmetros de um RIC Control.
const maxControlSet = 16

// RevokeControls desfaz decisões admitidas que não chegaram à RAN (E2
// CONTROL Failure, WP7): remove os registros do banco e do estado em vigor.
// Os sinais e evidências já registrados permanecem.
func (f *Framework) RevokeControls(recordIDs []string) error {
	if len(recordIDs) == 0 {
		return nil
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	drop := make(map[string]bool, len(recordIDs))
	for _, id := range recordIDs {
		drop[id] = true
	}
	a := f.intent
	n := 0
	for _, d := range a.db.recent {
		if !drop[d.recordID] {
			a.db.recent[n] = d
			n++
		}
	}
	a.db.recent = a.db.recent[:n]
	for key, d := range a.db.active {
		if drop[d.recordID] {
			delete(a.db.active, key)
			if c := (intentActorCell{d.msg.Source, d.msg.TargetCell}); a.db.accepted[c] > 0 {
				a.db.accepted[c]--
			}
		}
	}
	return f.db.Remove(TableRecentlyChangedParameters, recordIDs...)
}
