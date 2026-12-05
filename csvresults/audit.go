// Trilha de auditoria do Intent-Aware: um registro por veredito do CR Agent
// (verdict_*.csv) e um por sinal do CMF (signal_*.csv), na mesma base de tempo
// dos demais arquivos da execução. Não faz parte do formato de referência de
// Adamczyk & Kliks: só é gravada com Config.Audit.
//
// É a fonte das métricas de segurança do experimento (sucesso do ataque,
// bloqueio indevido de xApps legítimos, tempo até a contenção e origem
// atribuída). O log do pod não serve para isso: o kubelet o rotaciona e só
// os vereditos com conflito são registrados nele.

package csvresults

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Tipos e cabeçalhos dos arquivos de auditoria.
const (
	kindVerdict   = "verdict"
	kindSignal    = "signal"
	verdictHeader = "time,source,cell,parameter,value,allowed,reason,winner,conflicts"
	signalHeader  = "time,type,origin,cell,actors,source"
	maxAuditField = 128
)

// Verdict é um veredito do CR Agent sobre uma mensagem de controle.
type Verdict struct {
	Source, Cell, Parameter, Value string
	Allowed                        bool
	Reason, Winner                 string
	Conflicts                      int
}

// Signal é um sinal do CMF (DCD/ICD, restrição, suspensão, escalonamento,
// relato de falha, monitoramento...).
type Signal struct {
	Type, Origin, Cell, Source string
	Actors                     []string
}

// simClock acompanha o tempo de simulação informado pela RAN: no modo report,
// as linhas de rede usam o tempo de simulação, e não o relógio do CM. Como o
// ns-3 roda em tempo real, o instante de um veredito é estimado pelo último
// tempo informado mais o tempo de parede decorrido desde então.
type simClock struct {
	t  float64
	at time.Time
	ok bool
}

// observeSimTime registra um tempo de simulação informado; r.mu deve estar
// travado. O relógio só avança: eventos atrasados não o fazem recuar.
func (r *Recorder) observeSimTime(t float64) {
	if r.sim.ok && t < r.sim.t+r.now().Sub(r.sim.at).Seconds() {
		return
	}
	r.sim = simClock{t: t, at: r.now(), ok: true}
}

// auditTime devolve o instante de um registro de auditoria; r.mu deve estar
// travado. No modo report, antes da primeira amostra da RAN, é nan: o
// registro existe, mas fica fora de qualquer janela pós-aquecimento.
func (r *Recorder) auditTime() float64 {
	if r.cfg.Sampling != SamplingReport {
		return r.elapsed()
	}
	if !r.sim.ok {
		return math.NaN()
	}
	return r.sim.t + r.now().Sub(r.sim.at).Seconds()
}

// auditField torna um valor vindo de um xApp seguro para uma célula CSV sem
// aspas: só [A-Za-z0-9_.:+#-] e no máximo maxAuditField bytes. Impede
// quebra de colunas/linhas e injeção de fórmulas em planilhas.
func auditField(s string) string {
	if len(s) > maxAuditField {
		s = s[:maxAuditField]
	}
	return strings.Map(func(c rune) rune {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '_', c == '.', c == ':', c == '+', c == '#', c == '-':
			return c
		}
		return '_'
	}, s)
}

// auditRow grava e descarrega uma linha de auditoria; r.mu deve estar
// travado. Cada linha é descarregada na hora para que uma cópia dos arquivos
// durante a execução nunca pegue uma linha pela metade.
func (r *Recorder) auditRow(kind string, fields ...string) error {
	if r.closed {
		return errClosed
	}
	cf, ok := r.files[kind]
	if !ok {
		return nil // auditoria desabilitada
	}
	r.rows++
	if err := r.write(cf, fields...); err != nil {
		return err
	}
	if err := cf.w.Flush(); err != nil {
		return fmt.Errorf("results: %s: %w", cf.path, err)
	}
	return nil
}

// ObserveVerdict registra um veredito do CR Agent (permitido ou bloqueado).
func (r *Recorder) ObserveVerdict(v Verdict) error {
	allowed := "0"
	if v.Allowed {
		allowed = "1"
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.auditRow(kindVerdict, PyFloat(r.auditTime()), auditField(v.Source), auditField(v.Cell),
		auditField(v.Parameter), auditField(v.Value), allowed, auditField(v.Reason), auditField(v.Winner),
		strconv.Itoa(v.Conflicts))
}

// ObserveSignal registra um sinal do CMF; os atores vão separados por ";".
func (r *Recorder) ObserveSignal(s Signal) error {
	actors := make([]string, 0, len(s.Actors))
	for _, a := range s.Actors {
		if a = auditField(a); a != "" {
			actors = append(actors, a)
		}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.auditRow(kindSignal, PyFloat(r.auditTime()), auditField(s.Type), auditField(s.Origin),
		auditField(s.Cell), strings.Join(actors, ";"), auditField(s.Source))
}
