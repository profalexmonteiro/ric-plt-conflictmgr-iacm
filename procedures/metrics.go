// Métricas do pipeline de detecção, monitoramento e resolução (WP4; RICARCH
// §6.2.6.2), no formato de texto do Prometheus. Todos os métodos aceitam
// receptor nil, que não registra nada.

package procedures

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"conflict-manager/security"
)

// latencyBuckets são os limites, em segundos, do histograma de latência.
var latencyBuckets = []float64{.0005, .001, .0025, .005, .01, .025, .05, .1, .25}

// Metrics acumula contadores e histogramas em memória.
type Metrics struct {
	Audit *security.Audit
	mu    sync.Mutex
	count map[string]uint64 // "nome{rótulos}" -> valor
	hist  map[string]*histogram
}

type histogram struct {
	buckets []uint64
	sum     float64
	n       uint64
}

// NewMetrics cria o coletor; audit, se não for nil, fornece os contadores de
// eventos de segurança.
func NewMetrics(audit *security.Audit) *Metrics {
	return &Metrics{Audit: audit, count: map[string]uint64{}, hist: map[string]*histogram{}}
}

func (m *Metrics) inc(name string, labels ...string) {
	if m == nil {
		return
	}
	key := name + labelSet(labels...)
	m.mu.Lock()
	m.count[key]++
	m.mu.Unlock()
}

func labelSet(kv ...string) string {
	if len(kv) == 0 {
		return ""
	}
	parts := make([]string, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		parts = append(parts, kv[i]+"="+strconv.Quote(kv[i+1]))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// observeVerdict conta um veredito (api: evaluate, e2control, guidance).
func (m *Metrics) observeVerdict(api string, allowed bool, reason string, err error) {
	switch {
	case err != nil:
		m.inc("iacm_verdicts_total", "api", api, "outcome", "error", "reason", "")
	case allowed:
		m.inc("iacm_verdicts_total", "api", api, "outcome", "allowed", "reason", "")
	default:
		m.inc("iacm_verdicts_total", "api", api, "outcome", "blocked", "reason", reason)
	}
}

func (m *Metrics) observeDenial(status int) {
	m.inc("iacm_security_denials_total", "status", strconv.Itoa(status))
}

// ObserveSignal conta um sinal de conflito por tipo e origem.
func (m *Metrics) ObserveSignal(kind, origin string) {
	m.inc("iacm_conflict_signals_total", "type", kind, "origin", origin)
}

// ObserveE2Control conta o resultado de um E2 CONTROL.
func (m *Metrics) ObserveE2Control(outcome string, elapsed time.Duration) {
	if m == nil {
		return
	}
	m.inc("iacm_e2_control_total", "outcome", outcome)
	m.ObserveLatency("e2control", elapsed)
}

// ObserveLatency registra a latência de uma operação.
func (m *Metrics) ObserveLatency(op string, d time.Duration) {
	if m == nil {
		return
	}
	key := "iacm_request_duration_seconds" + labelSet("op", op)
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.hist[key]
	if h == nil {
		h = &histogram{buckets: make([]uint64, len(latencyBuckets))}
		m.hist[key] = h
	}
	s := d.Seconds()
	for i, b := range latencyBuckets {
		if s <= b {
			h.buckets[i]++
		}
	}
	h.sum += s
	h.n++
}

// Write produz o texto de exposição do Prometheus.
func (m *Metrics) Write(w *strings.Builder) {
	m.mu.Lock()
	keys := make([]string, 0, len(m.count))
	for k := range m.count {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(w, "%s %d\n", k, m.count[k])
	}
	hkeys := make([]string, 0, len(m.hist))
	for k := range m.hist {
		hkeys = append(hkeys, k)
	}
	sort.Strings(hkeys)
	for _, k := range hkeys {
		h := m.hist[k]
		name, labels := k, ""
		if i := strings.IndexByte(k, '{'); i >= 0 {
			name, labels = k[:i], k[i+1:len(k)-1]+","
		}
		base := strings.TrimSuffix(name, "_seconds")
		for i, b := range latencyBuckets {
			fmt.Fprintf(w, "%s_seconds_bucket{%sle=\"%g\"} %d\n", base, labels, b, h.buckets[i])
		}
		fmt.Fprintf(w, "%s_seconds_bucket{%sle=\"+Inf\"} %d\n", base, labels, h.n)
		fmt.Fprintf(w, "%s_seconds_sum{%s} %g\n", base, strings.TrimSuffix(labels, ","), h.sum)
		fmt.Fprintf(w, "%s_seconds_count{%s} %d\n", base, strings.TrimSuffix(labels, ","), h.n)
	}
	m.mu.Unlock()
	counts := m.Audit.Counts()
	kinds := make([]string, 0, len(counts))
	for k := range counts {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		fmt.Fprintf(w, "iacm_security_events_total%s %d\n", labelSet("kind", k), counts[k])
	}
}

func (a *API) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	var b strings.Builder
	a.Metrics.Write(&b)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = w.Write([]byte(b.String()))
}

// parseValue lê um valor numérico finito de targetValue.
func parseValue(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || v != v || v > 1e300 || v < -1e300 {
		return 0, false
	}
	return v, true
}
