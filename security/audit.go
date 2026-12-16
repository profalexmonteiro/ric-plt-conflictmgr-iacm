package security

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"
)

// Event é um evento de segurança (SEC-CTL-NEAR-RT-18; REQ-SEC-SLM-*).
type Event struct {
	Time      string `json:"time"`
	Seq       uint64 `json:"seq"`
	Kind      string `json:"kind"`
	Mode      string `json:"mode"`
	XAppID    string `json:"xappId,omitempty"`
	Actor     string `json:"actor,omitempty"`
	Remote    string `json:"remote,omitempty"`
	Operation string `json:"operation,omitempty"`
	Detail    string `json:"detail,omitempty"`
	Outcome   string `json:"outcome"`
}

// Logger é o subconjunto do logger do xapp-frame usado aqui.
type Logger interface {
	Warn(pattern string, args ...interface{})
}

// AuditRotation configura a rotação do arquivo de eventos (REQ-SEC-SLM-TESS-10,
// -11): por tamanho e em intervalos regulares.
type AuditRotation struct {
	// MaxBytes: tamanho que dispara a rotação (0 = sem limite).
	MaxBytes int64 `json:"maxBytes"`
	// Every: rotação em intervalos regulares contados desde 00:00 UTC (86400 s
	// = toda meia-noite UTC); 0 desliga. Um arquivo vazio não é rodado.
	Every time.Duration `json:"every"`
	// Keep: arquivos anteriores mantidos (<arquivo>.1 é o mais recente); 0 = 1.
	Keep int `json:"keep"`
}

func (r AuditRotation) String() string {
	return fmt.Sprintf("maxBytes=%d every=%s keep=%d", r.MaxBytes, r.Every, r.Keep)
}

// Audit grava os eventos no log do processo e, se configurado, num arquivo
// JSON Lines só legível pelo dono (0600), com rotação por tamanho e por tempo
// que mantém Keep arquivos anteriores (<arquivo>.1 ... <arquivo>.N).
type Audit struct {
	log    Logger
	path   string
	rot    AuditRotation
	now    func() time.Time
	seq    uint64
	counts sync.Map // kind -> *uint64

	mu     sync.Mutex
	file   *os.File
	size   int64
	period int64 // período (Every) em que o arquivo atual começou
	stop   chan struct{}

	seenMu sync.Mutex
	seen   map[string]time.Time // acessos permitidos sem certificado já registrados
}

// AllowedRepeatWindow: um acesso permitido sem certificado (modo permissive)
// é registrado uma vez por cliente e operação nesta janela; os demais só
// contam nas métricas. Um registro por requisição encheria o log e, com a
// rotação por tamanho, empurraria para fora os eventos de recusa.
const AllowedRepeatWindow = 10 * time.Minute

// NewAudit abre o registro de eventos. path vazio grava só no log.
func NewAudit(log Logger, path string, rot AuditRotation) (*Audit, error) {
	return newAudit(log, path, rot, time.Now)
}

func newAudit(log Logger, path string, rot AuditRotation, now func() time.Time) (*Audit, error) {
	if rot.Keep <= 0 {
		rot.Keep = 1
	}
	a := &Audit{log: log, path: path, rot: rot, now: now, seen: map[string]time.Time{}}
	if path == "" {
		return a, nil
	}
	if err := a.open(); err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.rotateIfDue(0)
	a.mu.Unlock()
	a.recordReconfiguration()
	if rot.Every > 0 {
		a.stop = make(chan struct{})
		go a.timer(a.stop)
	}
	return a, nil
}

func (a *Audit) open() error {
	f, err := os.OpenFile(a.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("security audit file: %w", err)
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	a.file, a.size = f, st.Size()
	// Um arquivo que já tem dados começou no período da última escrita
	// (reinício do CM depois da virada: roda na abertura).
	start := a.now()
	if a.size > 0 {
		start = st.ModTime()
	}
	a.period = a.periodOf(start)
	return nil
}

func (a *Audit) periodOf(t time.Time) int64 {
	if a.rot.Every <= 0 {
		return 0
	}
	return t.UnixNano() / int64(a.rot.Every)
}

// rotateIfDue roda o arquivo se o período acabou ou se next bytes passariam
// do limite. Chamar com a.mu.
func (a *Audit) rotateIfDue(next int64) {
	if a.file == nil {
		return
	}
	byTime := a.rot.Every > 0 && a.periodOf(a.now()) > a.period
	bySize := a.rot.MaxBytes > 0 && next > 0 && a.size+next > a.rot.MaxBytes
	if byTime && a.size == 0 {
		a.period = a.periodOf(a.now()) // nada a fechar: só começa o novo período
		return
	}
	if !byTime && !bySize {
		return
	}
	a.file.Close()
	for i := a.rot.Keep - 1; i >= 1; i-- {
		_ = os.Rename(a.path+"."+strconv.Itoa(i), a.path+"."+strconv.Itoa(i+1))
	}
	_ = os.Rename(a.path, a.path+".1")
	if err := a.open(); err != nil {
		a.file = nil
		if a.log != nil {
			a.log.Warn("security audit file: rotation failed: %v", err)
		}
	}
}

// timer roda o arquivo na virada de cada período, mesmo sem eventos. Confere
// antes de cada espera: uma virada já passada (início tardio, salto do relógio,
// VM suspensa) roda na hora.
func (a *Audit) timer(stop chan struct{}) {
	for {
		a.mu.Lock()
		a.rotateIfDue(0)
		a.mu.Unlock()
		now := a.now()
		next := time.Unix(0, (a.periodOf(now)+1)*int64(a.rot.Every))
		t := time.NewTimer(next.Sub(now) + 10*time.Millisecond)
		select {
		case <-stop:
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// recordReconfiguration registra a configuração da rotação quando ela muda
// entre execuções (REQ-SEC-SLM-TESS-12). A última fica em <arquivo>.rotation.
func (a *Audit) recordReconfiguration() {
	state := a.path + ".rotation"
	cur := a.rot.String()
	prev, err := os.ReadFile(state)
	if err == nil && string(prev) == cur {
		return
	}
	detail := "initial: " + cur
	if err == nil {
		detail = "from " + string(prev) + " to " + cur
	}
	a.Record(Event{Kind: "log_rotation_configured", Detail: detail, Outcome: "applied"})
	if err := os.WriteFile(state, []byte(cur), 0o600); err != nil && a.log != nil {
		a.log.Warn("security audit file: cannot save the rotation settings: %v", err)
	}
}

// Record registra o evento.
func (a *Audit) Record(e Event) {
	if a == nil {
		return
	}
	now := a.now()
	c, _ := a.counts.LoadOrStore(e.Kind, new(uint64))
	atomic.AddUint64(c.(*uint64), 1)
	if e.Kind == "unauthenticated_access" && e.Outcome == "allowed" && a.repeated(e, now) {
		return
	}
	e.Time = now.UTC().Format(time.RFC3339Nano)
	e.Seq = atomic.AddUint64(&a.seq, 1)
	line, _ := json.Marshal(e)
	if a.log != nil {
		a.log.Warn("SECURITY_EVENT %s", line)
	}
	if a.path == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.file == nil {
		return
	}
	a.rotateIfDue(int64(len(line)) + 1)
	if a.file == nil {
		return
	}
	n, _ := a.file.Write(append(line, '\n'))
	a.size += int64(n)
}

// repeated informa se o mesmo cliente (host, sem a porta) já teve um acesso
// permitido sem certificado registrado nesta operação dentro da janela.
func (a *Audit) repeated(e Event, now time.Time) bool {
	host := e.Remote
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	key := host + "|" + e.Operation
	a.seenMu.Lock()
	defer a.seenMu.Unlock()
	if last, ok := a.seen[key]; ok && now.Sub(last) < AllowedRepeatWindow {
		return true
	}
	if len(a.seen) > 4096 { // muitos clientes: esquece as janelas vencidas
		for k, t := range a.seen {
			if now.Sub(t) >= AllowedRepeatWindow {
				delete(a.seen, k)
			}
		}
	}
	a.seen[key] = now
	return false
}

// Counts devolve o número de eventos por tipo (métricas, WP4).
func (a *Audit) Counts() map[string]uint64 {
	out := map[string]uint64{}
	if a == nil {
		return out
	}
	a.counts.Range(func(k, v interface{}) bool {
		out[k.(string)] = atomic.LoadUint64(v.(*uint64))
		return true
	})
	return out
}

// Close fecha o arquivo.
func (a *Audit) Close() error {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.stop != nil {
		close(a.stop)
		a.stop = nil
	}
	if a.file == nil {
		return nil
	}
	err := a.file.Close()
	a.file = nil
	return err
}
