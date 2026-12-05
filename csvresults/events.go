// Eventos da RAN: handover (e o ping-pong deduzido dele), RLF e bloqueio de chamada.

package csvresults

import "fmt"

// Event é um evento da RAN informado ao CM.
type Event struct {
	// Type: "handover", "rlf" ou "callBlockade".
	Type string `json:"type"`
	// Time em segundos desde o início da execução (tempo de simulação); se
	// omitido, vale o tempo decorrido no relógio do CM.
	Time       *float64 `json:"time,omitempty"`
	User       ID       `json:"user"`
	PreviousBS ID       `json:"previousBs,omitempty"` // só handover
	CurrentBS  ID       `json:"currentBs,omitempty"`  // handover e rlf
	ConnSINR   *float64 `json:"connSinr,omitempty"`   // SINR da conexão [dB]; handover e rlf
	X          *float64 `json:"x"`                    // posição do usuário [m]
	Y          *float64 `json:"y"`
}

// preparedEvent é um evento já validado, com os números extraídos.
type preparedEvent struct {
	e             Event
	t, sinr, x, y float64
}

// lastHandover é o último handover de um usuário, para detectar o ping-pong.
type lastHandover struct {
	t        float64
	from, to string
}

// prepare valida um evento conforme o seu tipo: todos precisam de usuário e
// posição; handover precisa das duas BSs e da SINR; RLF, da BS atual e da SINR.
func prepare(e Event) (preparedEvent, error) {
	p := preparedEvent{e: e}
	var err error
	if e.Time != nil {
		if p.t, err = finite("time", e.Time); err != nil {
			return p, err
		}
	}
	if err = checkID("user", e.User); err != nil {
		return p, err
	}
	if p.x, err = finite("x", e.X); err != nil {
		return p, err
	}
	if p.y, err = finite("y", e.Y); err != nil {
		return p, err
	}
	switch e.Type {
	case EventHandover:
		if err = checkID("previousBs", e.PreviousBS); err != nil {
			return p, err
		}
		fallthrough
	case EventRLF:
		if err = checkID("currentBs", e.CurrentBS); err != nil {
			return p, err
		}
		if p.sinr, err = finite("connSinr", e.ConnSINR); err != nil {
			return p, err
		}
	case EventCallBlockade:
	default:
		return p, fmt.Errorf("%w: event type %q (want %s, %s or %s)", ErrInvalid, e.Type,
			EventHandover, EventRLF, EventCallBlockade)
	}
	return p, nil
}

// RecordEvents grava as linhas de handover (e do ping-pong deduzido), RLF e
// bloqueio de chamada. O lote inteiro é validado antes: se um evento for
// inválido, nada é gravado.
func (r *Recorder) RecordEvents(events []Event) error {
	prepared := make([]preparedEvent, 0, len(events))
	for i, e := range events {
		p, err := prepare(e)
		if err != nil {
			return fmt.Errorf("event %d: %w", i, err)
		}
		prepared = append(prepared, p)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errClosed
	}
	for _, p := range prepared {
		if err := r.writeEvent(p); err != nil {
			return err
		}
	}
	return r.flush()
}

// writeEvent grava a linha de um evento; r.mu deve estar travado.
func (r *Recorder) writeEvent(p preparedEvent) error {
	t := p.t
	if p.e.Time == nil {
		t = r.elapsed()
	} else if r.cfg.Sampling == SamplingReport {
		r.observeSimTime(t)
	}
	switch p.e.Type {
	case EventHandover:
		return r.handover(t, p)
	case EventRLF:
		return r.row("rlf", PyFloat(t), string(p.e.CurrentBS), string(p.e.User), PyFloat(p.sinr),
			PyFloat(p.x), PyFloat(p.y))
	case EventCallBlockade:
		return r.row("cb", PyFloat(t), string(p.e.User), PyFloat(p.x), PyFloat(p.y))
	}
	return nil
}

// handover grava a linha ho e, quando o usuário volta à BS de onde saiu dentro
// de PingPongPeriod, a linha pp (atribuída à BS de volta, com o tempo entre os
// dois handovers). A tabela de últimos handovers é limitada a maxUsers.
func (r *Recorder) handover(t float64, p preparedEvent) error {
	user, from, to := string(p.e.User), string(p.e.PreviousBS), string(p.e.CurrentBS)
	if err := r.row("ho", PyFloat(t), from, to, user, PyFloat(p.sinr), PyFloat(p.x), PyFloat(p.y)); err != nil {
		return err
	}
	last, known := r.lastHO[user]
	if known && r.isPingPong(last, from, to, t) {
		if err := r.row("pp", PyFloat(t), to, user, PyFloat(p.sinr), PyFloat(p.x), PyFloat(p.y),
			PyFloat(t-last.t)); err != nil {
			return err
		}
	}
	if !known && len(r.lastHO) >= maxUsers {
		r.pruneHandovers(t)
		if len(r.lastHO) >= maxUsers {
			return nil // tabela cheia: este usuário não é acompanhado
		}
	}
	r.lastHO[user] = lastHandover{t: t, from: from, to: to}
	return nil
}

// isPingPong aplica a regra do artigo: o handover from->to desfaz o anterior
// (to->from) dentro de PingPongPeriod.
func (r *Recorder) isPingPong(last lastHandover, from, to string, t float64) bool {
	return last.from == to && last.to == from && t-last.t <= r.cfg.PingPongPeriod.Seconds()
}

// pruneHandovers esquece os handovers mais antigos que PingPongPeriod: eles
// não podem mais gerar ping-pong.
func (r *Recorder) pruneHandovers(now float64) {
	for u, h := range r.lastHO {
		if now-h.t > r.cfg.PingPongPeriod.Seconds() {
			delete(r.lastHO, u)
		}
	}
}
