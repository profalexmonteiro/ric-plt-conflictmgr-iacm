// Amostras periódicas (disponibilidade por BS e satisfação dos usuários), os
// KPIs da rede derivados delas e os parâmetros em vigor de cada BS.

package csvresults

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// CellSample é a disponibilidade (PRBs livres / todos os PRBs) de uma BS.
type CellSample struct {
	ID           ID       `json:"id"`
	Availability *float64 `json:"availability"`
}

// Sample é um relatório periódico de KPIs.
type Sample struct {
	// Time em segundos desde o início da execução; se omitido, o tempo
	// decorrido no relógio do CM.
	Time  *float64     `json:"time,omitempty"`
	Cells []CellSample `json:"cells,omitempty"`
	// Satisfaction é a satisfação média dos usuários; como alternativa,
	// UserSatisfaction lista a satisfação de cada usuário conectado. Nenhum
	// dos dois, ou lista vazia: nenhum usuário conectado (nan).
	Satisfaction     *float64  `json:"satisfaction,omitempty"`
	UserSatisfaction []float64 `json:"userSatisfaction,omitempty"`
}

// params são os parâmetros de handover em vigor numa BS.
type params struct{ cio, hyst, ttt float64 }

// parsedSample é uma amostra validada.
type parsedSample struct {
	avail map[string]float64 // id da BS -> disponibilidade
	satis float64            // satisfação média (nan sem usuários)
}

// errClosed é devolvido depois de Close ou de uma falha irrecuperável.
var errClosed = errors.New("results: recorder closed")

// isNaNOrInf informa se v não é um número finito.
func isNaNOrInf(v float64) bool { return math.IsNaN(v) || math.IsInf(v, 0) }

// paramsOf devolve (criando com os valores iniciais) os parâmetros em vigor
// de uma BS; r.mu deve estar travado.
func (r *Recorder) paramsOf(cell string) *params {
	p := r.params[cell]
	if p == nil {
		p = &params{cio: r.cfg.InitialCIO, hyst: r.cfg.InitialHyst, ttt: r.cfg.InitialTTT}
		r.params[cell] = p
	}
	return p
}

// ObserveDecision registra uma decisão que entrou em vigor: uma decisão sobre
// uma célula em HOMeasurementOffset (cio), HOHysteresis (hyst) ou
// HOTimeToTrigger (ttt). Outros parâmetros e valores não numéricos são
// ignorados. O valor vale, como uma configuração da RAN, até a próxima decisão.
func (r *Recorder) ObserveDecision(cell, parameter, value string) {
	cell = strings.TrimSpace(cell)
	v, err := strconv.ParseFloat(strings.TrimSpace(value), 64)
	if err != nil || isNaNOrInf(v) || !validName(cell) {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, known := r.params[cell]; !known && len(r.params) >= maxCells {
		return
	}
	p := r.paramsOf(cell)
	switch parameter {
	case ParamCIO:
		p.cio = v
	case ParamHyst:
		p.hyst = v
	case ParamTTT:
		p.ttt = v
	}
}

// RecordSample guarda a disponibilidade por BS e a satisfação informadas. No
// modo report também grava as linhas avail, lb, satis e bs-<id> daquele
// instante; no modo timer a próxima leitura as grava.
func (r *Recorder) RecordSample(s Sample) error {
	parsed, err := parseSample(s)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errClosed
	}
	if err := r.applySample(s, parsed); err != nil {
		return err
	}
	if r.cfg.Sampling != SamplingReport {
		return nil
	}
	t := r.elapsed()
	if s.Time != nil {
		t = *s.Time
		r.observeSimTime(t)
	}
	if err := r.writeSample(t); err != nil {
		return err
	}
	return r.flush()
}

// parseSample valida a amostra sem tocar no estado do gravador:
// disponibilidade finita em [0, 1] e satisfação finita.
func parseSample(s Sample) (parsedSample, error) {
	if s.Time != nil {
		if _, err := finite("time", s.Time); err != nil {
			return parsedSample{}, err
		}
	}
	avail := make(map[string]float64, len(s.Cells))
	for _, c := range s.Cells {
		if err := checkID("cell id", c.ID); err != nil {
			return parsedSample{}, err
		}
		a, err := finite("availability of cell "+string(c.ID), c.Availability)
		if err != nil {
			return parsedSample{}, err
		}
		if a < 0 || a > 1 {
			return parsedSample{}, fmt.Errorf("%w: availability of cell %s outside [0, 1]", ErrInvalid, c.ID)
		}
		avail[string(c.ID)] = a
	}
	satis, err := sampleSatisfaction(s)
	if err != nil {
		return parsedSample{}, err
	}
	return parsedSample{avail: avail, satis: satis}, nil
}

// sampleSatisfaction devolve a satisfação média da amostra: o valor informado
// ou a média dos valores por usuário; nan quando não há usuários.
func sampleSatisfaction(s Sample) (float64, error) {
	switch {
	case s.Satisfaction != nil:
		return finite("satisfaction", s.Satisfaction)
	case len(s.UserSatisfaction) > 0:
		for _, v := range s.UserSatisfaction {
			if isNaNOrInf(v) {
				return 0, fmt.Errorf("%w: userSatisfaction is not finite", ErrInvalid)
			}
		}
		return meanOf(s.UserSatisfaction), nil
	}
	return math.NaN(), nil
}

// applySample incorpora a amostra ao estado; r.mu deve estar travado. Com
// células configuradas, uma célula desconhecida é erro; sem elas, as células
// são aprendidas na ordem em que aparecem nas amostras.
func (r *Recorder) applySample(s Sample, parsed parsedSample) error {
	if len(r.cfg.Cells) > 0 {
		for id := range parsed.avail {
			if _, ok := r.avail[id]; !ok {
				return fmt.Errorf("%w: unknown cell %s (configured cells: %v)", ErrInvalid, id, r.cfg.Cells)
			}
		}
	}
	for _, c := range s.Cells {
		id := string(c.ID)
		if _, ok := r.avail[id]; !ok {
			if err := r.addCell(id); err != nil {
				return err
			}
		}
	}
	for id, a := range parsed.avail {
		r.avail[id] = a
	}
	r.satis = parsed.satis
	return nil
}

// writeSample grava as linhas avail, lb, satis e bs-<id> do instante t;
// r.mu deve estar travado.
func (r *Recorder) writeSample(t float64) error {
	ts := PyFloat(t)
	avail := make([]float64, len(r.cells))
	loads := make([]float64, len(r.cells))
	for i, id := range r.cells {
		avail[i] = r.avail[id]
		loads[i] = 1 - avail[i]
	}
	if err := r.row("avail", ts, PyFloat(numpyMean(avail))); err != nil {
		return err
	}
	if err := r.row("lb", ts, PyFloat(jainIndex(loads))); err != nil {
		return err
	}
	if err := r.row("satis", ts, PyFloat(r.satis)); err != nil {
		return err
	}
	for i, id := range r.cells {
		p := r.paramsOf(id)
		if err := r.row("bs-"+id, ts, id, PyFloat(avail[i]), PyFloat(p.cio), PyFloat(p.hyst), PyFloat(p.ttt)); err != nil {
			return err
		}
	}
	return nil
}

// Poll grava uma amostra do timer (tempo = leituras * SampleInterval). Start a
// chama em 0 s e depois a cada SampleInterval; é exportada para os testes.
func (r *Recorder) Poll() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return errClosed
	}
	t := float64(r.tick) * r.cfg.SampleInterval.Seconds()
	r.tick++
	if err := r.writeSample(t); err != nil {
		return err
	}
	return r.flush()
}
