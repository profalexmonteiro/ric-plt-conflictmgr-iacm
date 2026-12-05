// Ciclo de vida do gravador: criação dos arquivos de uma execução, escrita das
// linhas, amostragem por timer, reinício e fechamento.

package csvresults

import (
	"bufio"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// RunInfo descreve o conjunto de arquivos da execução corrente.
type RunInfo struct {
	Directory string    `json:"directory"`
	Scenario  string    `json:"scenario"`
	Started   time.Time `json:"started"`
	Sampling  string    `json:"sampling"`
	Files     []string  `json:"files"`
	Rows      int64     `json:"rows"`
}

// csvFile é um arquivo de resultados aberto, com escrita bufferizada.
type csvFile struct {
	path string
	f    *os.File
	w    *bufio.Writer
}

// Cabeçalhos dos arquivos, idênticos aos do repositório de referência.
var headers = map[string]string{
	"avail": "time,availability",
	"cb":    "time,user,x pos,y pos",
	"ho":    "time,previous bs,current bs,user,conn_sinr,x pos,y pos",
	"lb":    "time,lb ratio",
	"pp":    "time,current bs,user,conn_sinr,x pos,y pos,ho pp time",
	"rlf":   "time,current bs,user,conn_sinr,x pos,y pos",
	"satis": "time,satisfaction",
}

// networkKinds são os arquivos de rede, na ordem de criação da referência.
var networkKinds = []string{"avail", "ho", "pp", "rlf", "cb", "lb", "satis"}

// bsHeader é o cabeçalho dos arquivos bs-<id>.
const bsHeader = "time,current bs,availability,cio,hyst,ttt"

// Recorder grava os arquivos de resultados de uma execução. É seguro para uso
// concorrente: todo o estado mutável é protegido por mu.
type Recorder struct {
	cfg Config
	now func() time.Time

	mu      sync.Mutex
	start   time.Time               // início da execução (tempo 0 das linhas)
	dir     string                  // <Directory>/<Scenario>
	files   map[string]*csvFile     // tipo -> arquivo
	order   []string                // tipos, na ordem de criação
	cells   []string                // ids das BSs, na ordem dos KPIs
	avail   map[string]float64      // última disponibilidade de cada BS
	satis   float64                 // última satisfação média
	params  map[string]*params      // cio/hyst/ttt em vigor (sobrevivem ao Restart)
	lastHO  map[string]lastHandover // último handover de cada usuário
	tick    int64                   // leituras do timer na execução
	rows    int64                   // linhas gravadas na execução
	sim     simClock                // último tempo de simulação informado (auditoria)
	closed  bool
	stop    chan struct{} // fechado para parar o timer
	stopped chan struct{} // fechado quando a goroutine do timer termina
}

// Option configura um [Recorder].
type Option func(*Recorder)

// WithClock substitui time.Now (usado nos testes).
func WithClock(now func() time.Time) Option { return func(r *Recorder) { r.now = now } }

// New cria o diretório do cenário e os arquivos da primeira execução. Chame
// [Recorder.Start] para iniciar a amostragem por timer e [Recorder.Close] no fim.
func New(cfg Config, opts ...Option) (*Recorder, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}
	r := &Recorder{cfg: cfg, now: time.Now, params: map[string]*params{}}
	for _, o := range opts {
		o(r)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := r.openRun(); err != nil {
		return nil, err
	}
	return r, nil
}

// ctimeStamp é o carimbo de tempo da referência: "_".join(time.ctime().split())
// com ':' trocado por '-', por exemplo Wed_Aug_3_16-34-11_2022.
func ctimeStamp(t time.Time) string {
	return fmt.Sprintf("%s_%s_%d_%02d-%02d-%02d_%d", t.Weekday().String()[:3], t.Month().String()[:3],
		t.Day(), t.Hour(), t.Minute(), t.Second(), t.Year())
}

// openRun zera o estado da execução e abre um novo conjunto de arquivos;
// r.mu deve estar travado. Em caso de erro, fecha o que já tinha aberto.
func (r *Recorder) openRun() error {
	r.dir = filepath.Join(r.cfg.Directory, r.cfg.Scenario)
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		return fmt.Errorf("results: %w", err)
	}
	r.resetRunState()
	for _, k := range networkKinds {
		if err := r.open(k, headers[k]); err != nil {
			r.closeFiles()
			return err
		}
	}
	for _, id := range r.cfg.Cells {
		if err := r.addCell(id); err != nil {
			r.closeFiles()
			return err
		}
	}
	if r.cfg.Audit {
		for _, k := range []struct{ kind, header string }{{kindVerdict, verdictHeader}, {kindSignal, signalHeader}} {
			if err := r.open(k.kind, k.header); err != nil {
				r.closeFiles()
				return err
			}
		}
	}
	return nil
}

// resetRunState zera o que pertence a uma execução. Os parâmetros em vigor
// (r.params) não são zerados: são configuração da RAN, não dados da execução.
func (r *Recorder) resetRunState() {
	r.start = r.now()
	r.files = map[string]*csvFile{}
	r.order = nil
	r.cells = nil
	r.avail = map[string]float64{}
	r.satis = math.NaN()
	r.lastHO = map[string]lastHandover{}
	r.tick = 0
	r.rows = 0
	r.sim = simClock{}
}

// open cria o arquivo de um tipo e grava o cabeçalho.
func (r *Recorder) open(kind, header string) error {
	name := fmt.Sprintf("%s_%s_%d_%s.csv", kind, ctimeStamp(r.now()), r.cfg.UsersPerBS, r.cfg.Tag)
	p := filepath.Join(r.dir, name)
	// O_EXCL: nunca sobrescreve os resultados de outra execução.
	f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("results: %w", err)
	}
	cf := &csvFile{path: p, f: f, w: bufio.NewWriter(f)}
	r.files[kind] = cf
	r.order = append(r.order, kind)
	return r.write(cf, header)
}

// addCell passa a acompanhar uma BS e cria o seu arquivo bs-<id>.
func (r *Recorder) addCell(id string) error {
	if len(r.cells) >= maxCells {
		return fmt.Errorf("%w: more than %d cells", ErrInvalid, maxCells)
	}
	if err := r.open("bs-"+id, bsHeader); err != nil {
		return err
	}
	r.cells = append(r.cells, id)
	r.avail[id] = math.NaN()
	return nil
}

// write grava uma linha no formato do csv.writer do Python: campos separados
// por "," e terminados em "\r\n". Os campos nunca precisam de aspas (ids
// validados e números).
func (r *Recorder) write(cf *csvFile, fields ...string) error {
	if _, err := cf.w.WriteString(strings.Join(fields, ",") + "\r\n"); err != nil {
		return fmt.Errorf("results: %s: %w", cf.path, err)
	}
	return nil
}

// row grava uma linha de dados no arquivo do tipo kind e a conta em RunInfo.Rows.
func (r *Recorder) row(kind string, fields ...string) error {
	r.rows++
	return r.write(r.files[kind], fields...)
}

// flush descarrega os buffers de todos os arquivos; devolve o primeiro erro.
func (r *Recorder) flush() error {
	var first error
	for _, k := range r.order {
		if err := r.files[k].w.Flush(); err != nil && first == nil {
			first = fmt.Errorf("results: %s: %w", r.files[k].path, err)
		}
	}
	return first
}

// closeFiles descarrega e fecha todos os arquivos; devolve o primeiro erro.
func (r *Recorder) closeFiles() error {
	first := r.flush()
	for _, k := range r.order {
		if err := r.files[k].f.Close(); err != nil && first == nil {
			first = fmt.Errorf("results: %w", err)
		}
	}
	r.files = map[string]*csvFile{}
	r.order = nil
	return first
}

// elapsed devolve os segundos desde o início da execução no relógio do CM.
func (r *Recorder) elapsed() float64 { return r.now().Sub(r.start).Seconds() }

// Start inicia a amostragem por timer (nada faz no modo report ou se já
// estiver rodando). onError recebe os erros de escrita das leituras em segundo
// plano. A goroutine termina em [Recorder.Close] ou [Recorder.Restart].
func (r *Recorder) Start(onError func(error)) {
	if r.cfg.Sampling != SamplingTimer {
		return
	}
	r.mu.Lock()
	if r.stop != nil || r.closed {
		r.mu.Unlock()
		return
	}
	r.stop, r.stopped = make(chan struct{}), make(chan struct{})
	stop, stopped := r.stop, r.stopped
	r.mu.Unlock()
	go r.pollLoop(stop, stopped, onError)
}

// pollLoop lê imediatamente (tempo 0) e depois a cada SampleInterval, até stop
// ser fechado; fecha stopped ao sair.
func (r *Recorder) pollLoop(stop <-chan struct{}, stopped chan<- struct{}, onError func(error)) {
	defer close(stopped)
	tk := time.NewTicker(r.cfg.SampleInterval)
	defer tk.Stop()
	for {
		if err := r.Poll(); err != nil && onError != nil {
			onError(err)
		}
		select {
		case <-stop:
			return
		case <-tk.C:
		}
	}
}

// stopTimer para a goroutine do timer, se houver, e espera ela terminar.
func (r *Recorder) stopTimer() {
	r.mu.Lock()
	stop, stopped := r.stop, r.stopped
	r.stop, r.stopped = nil, nil
	r.mu.Unlock()
	if stop != nil {
		close(stop)
		<-stopped
	}
}

// stopTimerIfRunning para o timer e informa se ele estava rodando.
func (r *Recorder) stopTimerIfRunning() bool {
	r.mu.Lock()
	running := r.stop != nil
	r.mu.Unlock()
	if running {
		r.stopTimer()
	}
	return running
}

// Restart fecha os arquivos atuais e abre uma nova execução (novos nomes de
// arquivo, tempo de volta a 0). Os cio / hyst / ttt em vigor são mantidos:
// são configuração da RAN, não dados da execução. Como os nomes têm resolução
// de segundos, um reinício no mesmo segundo da execução atual é recusado
// (ErrInvalid) em vez de colidir com os arquivos existentes.
func (r *Recorder) Restart(onError func(error)) (RunInfo, error) {
	timer := r.stopTimerIfRunning()
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return RunInfo{}, errClosed
	}
	if ctimeStamp(r.now()) == ctimeStamp(r.start) {
		r.mu.Unlock()
		if timer {
			r.Start(onError)
		}
		return RunInfo{}, fmt.Errorf("%w: a run was started in this second, retry in 1 s", ErrInvalid)
	}
	err := r.closeFiles()
	if err == nil {
		err = r.openRun()
	}
	if err != nil {
		r.closed = true // não há mais um conjunto de arquivos utilizável
	}
	r.mu.Unlock()
	if err != nil {
		return RunInfo{}, err
	}
	if timer {
		r.Start(onError)
	}
	return r.Info(), nil
}

// Info descreve a execução corrente.
func (r *Recorder) Info() RunInfo {
	r.mu.Lock()
	defer r.mu.Unlock()
	info := RunInfo{Directory: r.dir, Scenario: r.cfg.Scenario, Started: r.start, Sampling: r.cfg.Sampling,
		Rows: r.rows, Files: []string{}}
	for _, k := range r.order {
		info.Files = append(info.Files, filepath.Base(r.files[k].path))
	}
	return info
}

// Close para a amostragem e fecha os arquivos. Chamadas repetidas não fazem nada.
func (r *Recorder) Close() error {
	r.stopTimer()
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.closed = true
	return r.closeFiles()
}
