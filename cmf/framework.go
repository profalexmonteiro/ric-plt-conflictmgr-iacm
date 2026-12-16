// Framework coordena o CD Agent, o CR Agent, o PMon e o banco do Intent-Aware.
package cmf

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Limites dos campos das mensagens de controle: validação defensiva da entrada
// vinda dos xApps.
const (
	maxFieldLen        = 256       // tamanho máximo, em bytes, de cada campo de texto
	maxControlTimespan = time.Hour // maior controlTimespan aceito
	maxPMAttributes    = 4096      // máximo de atributos num relatório de PM
	defaultHistorySize = 256       // sinais de conflito guardados em memória
)

// Config configura o [Framework].
type Config struct {
	// DefaultControlTimespan vale para mensagens sem controlTimespan.
	DefaultControlTimespan time.Duration
	// MaxClockSkew: um timestamp de mensagem mais distante que isso do relógio
	// do CM é trocado pelo horário de recepção (protege contra relógios de xApp
	// desajustados).
	MaxClockSkew time.Duration
	CR           CRConfig
	Intent       IntentConfig
	// ParameterGroups inicializa a tabela ParameterGroups quando ela está vazia.
	ParameterGroups []ParameterGroup
	// HistorySize limita a lista em memória dos sinais de conflito recentes.
	HistorySize int
	// GroupDetection liga a detecção indireta guiada pelas definições de
	// ParameterGroups (WP6) e aceita os parâmetros de célula desses grupos.
	// Desligada (padrão), a detecção usa a lista fixa dos três parâmetros de
	// handover e reproduz os vereditos das campanhas anteriores.
	GroupDetection bool
}

// DefaultParameterGroups são os Parameter Groups do template de referência
// (ICD3), com o grupo da fronteira de handover estendido com os parâmetros do
// MRO usados na avaliação do artigo (histerese e time-to-trigger do handover,
// que junto com o CIO escrito pelo MLB definem a fronteira de handover).
func DefaultParameterGroups() []ParameterGroup {
	return []ParameterGroup{
		{GroupName: "CellAffectQoS", Parameters: []GroupParameter{
			{ChangeTarget: TargetCell, ParameterName: "TxPower"},
			{ChangeTarget: TargetCell, ParameterName: "ElectricalTilt"},
		}},
		{GroupName: "CellAffectHandoverBoundary", Parameters: []GroupParameter{
			{ChangeTarget: TargetCell, ParameterName: "ElectricalTilt"},
			{ChangeTarget: TargetCell, ParameterName: "HOMeasurementOffset"},
			{ChangeTarget: TargetCell, ParameterName: "TxPower"},
			{ChangeTarget: TargetCell, ParameterName: "HOHysteresis"},
			{ChangeTarget: TargetCell, ParameterName: "HOTimeToTrigger"},
		}},
	}
}

// DefaultConfig devolve a configuração Intent-Aware usada pelo NORI.
func DefaultConfig() Config {
	return Config{
		DefaultControlTimespan: 500 * time.Millisecond,
		MaxClockSkew:           time.Minute,
		CR:                     CRConfig{Mode: ModeIntentAware, Priority: []string{"MRO", "MLB"}},
		ParameterGroups:        DefaultParameterGroups(),
		HistorySize:            defaultHistorySize,
	}
}

// Option personaliza um [Framework] (padrão "functional options").
type Option func(*Framework)

// WithClock troca o relógio do sistema (usado nos testes).
func WithClock(now func() time.Time) Option { return func(f *Framework) { f.now = now } }

// WithTracer registra uma função que recebe cada passo do fluxo de mensagens.
func WithTracer(t Tracer) Option { return func(f *Framework) { f.trace = t } }

// WithIDGenerator troca o gerador de identificadores de registro (testes).
func WithIDGenerator(g func() string) Option { return func(f *Framework) { f.newID = g } }

// WithSignalHandler registra uma função chamada a cada sinal de conflito
// (DCD5, ICD7, ImCD9), por exemplo para registrar em log.
func WithSignalHandler(h func(ConflictSignal)) Option { return func(f *Framework) { f.onSignal = h } }

// WithGuidanceChangeHandler registra uma função chamada quando uma decisão
// admitida muda a orientação que o CM daria para a célula (E2 Guidance
// Modification, RICARCH §9.3.3.5). Roda sob o mutex do framework: não pode
// chamar o Framework nem bloquear.
func WithGuidanceChangeHandler(h func(cell string)) Option {
	return func(f *Framework) { f.onGuidanceChange = h }
}

// WithCycleCommitHandler observes newly committed acknowledgements.
// The handler runs under the framework lock and must not reenter it.
func WithCycleCommitHandler(h func(CycleOperation, string)) Option {
	return func(f *Framework) { f.onCycleCommit = h }
}

// Framework é o componente CM da Near-RT RIC. É seguro para uso concorrente:
// a detecção é serializada por um mutex, porque ler o banco, comparar e gravar
// precisa ser uma operação atômica.
type Framework struct {
	cfg              Config
	db               Database
	now              func() time.Time
	trace            Tracer
	newID            func() string
	onSignal         func(ConflictSignal)
	onCycleCommit    func(CycleOperation, string)
	onGuidanceChange func(cell string)

	cd                 *CDAgent
	cr                 *CRAgent
	pmon               *PMon
	intent             *intentState
	lastControlPrune   time.Time
	cycleKey           []byte
	cycleConfiguration [sha256.Size]byte
	cycleTail          [sha256.Size]byte
	cycleJournalLen    int
	cycleJournalBytes  int
	replayingCycle     bool
	cycle              *cycleRun
	envelopes          map[envelopeKey]A1Envelope
	revisions          map[intentControlKey]cycleRevision

	mu      sync.Mutex // serializa a detecção (ler, comparar e gravar)
	histMu  sync.Mutex // protege history
	history []ConflictSignal
}

// ErrInvalidMessage indica entrada inválida vinda de um xApp; a API REST a
// traduz em HTTP 400.
var ErrInvalidMessage = errors.New("invalid message")

// New cria um Framework sobre o banco db e, se a tabela ParameterGroups estiver
// vazia, grava nela cfg.ParameterGroups. Devolve erro se a configuração for
// inválida (ver validateConfig) ou se o banco falhar.
func New(db Database, cfg Config, opts ...Option) (*Framework, error) {
	if db == nil {
		return nil, errors.New("nil database")
	}
	if err := validateConfig(&cfg); err != nil {
		return nil, err
	}
	f := &Framework{cfg: cfg, db: db, now: time.Now, newID: sequentialIDs()}
	for _, o := range opts {
		o(f)
	}
	if cfg.GroupDetection {
		cfg.Intent.ExtraParameters = make(map[string]bool)
		for _, g := range cfg.ParameterGroups {
			for _, p := range g.Parameters {
				if p.ChangeTarget == TargetCell {
					cfg.Intent.ExtraParameters[p.ParameterName] = true
				}
			}
		}
	}
	agent, err := newIntentState(cfg.Intent)
	if err != nil {
		return nil, err
	}
	envelopes, err := makeEnvelopes(cfg.Intent.Policies)
	if err != nil {
		return nil, err
	}
	f.envelopes = envelopes
	f.revisions = make(map[intentControlKey]cycleRevision)
	f.intent = agent
	f.cd = &CDAgent{state: agent}
	f.cr = newCRAgent(agent, cfg.CR.Priority)
	f.pmon = &PMon{pending: make(map[string]intentSample), episodes: make(map[string]intentEpisode)}

	if err := f.seedParameterGroups(); err != nil {
		return nil, err
	}
	if cfg.GroupDetection {
		groups, err := f.parameterGroupsLocked()
		if err != nil {
			return nil, err
		}
		f.cd.groups = newGroupIndex(groups)
	}
	if cfg.Intent.CycleOnly {
		if err := f.configureJournal(cfg); err != nil {
			return nil, err
		}
	}
	return f, nil
}

// sequentialIDs devolve um gerador de recordIds numéricos crescentes. O valor
// inicial é o horário em microssegundos, para que os ids continuem crescendo
// depois de um reinício do CM (o banco SDL sobrevive ao pod).
func sequentialIDs() func() string {
	seq := uint64(time.Now().UnixMicro())
	return func() string { return strconv.FormatUint(atomic.AddUint64(&seq, 1), 10) }
}

// seedParameterGroups grava os PGs da configuração se a tabela estiver vazia;
// PGs já configurados pela operadora são preservados.
func (f *Framework) seedParameterGroups() error {
	recs, err := f.db.FetchAll(TableParameterGroups)
	if err != nil {
		return fmt.Errorf("reading ParameterGroups: %w", err)
	}
	if len(recs) == 0 && len(f.cfg.ParameterGroups) > 0 {
		return f.SetParameterGroups(f.cfg.ParameterGroups)
	}
	return nil
}

// validateConfig aceita somente a estratégia Intent-Aware.
func validateConfig(c *Config) error {
	if c.CR.Mode != "" && c.CR.Mode != ModeIntentAware {
		return fmt.Errorf("unknown CR mode %q (want %s)", c.CR.Mode, ModeIntentAware)
	}
	if c.DefaultControlTimespan < 0 || c.DefaultControlTimespan > maxControlTimespan {
		return fmt.Errorf("defaultControlTimespan out of range: %v", c.DefaultControlTimespan)
	}
	if c.MaxClockSkew < 0 {
		return errors.New("maxClockSkew must be nonnegative")
	}
	if c.HistorySize <= 0 {
		c.HistorySize = defaultHistorySize
	}
	return nil
}

// Mode devolve o identificador da estratégia executada.
func (f *Framework) Mode() string { return ModeIntentAware }

// CycleOnly reports whether control inputs must use the sealed cycle transport.
func (f *Framework) CycleOnly() bool { return f.cfg.Intent.CycleOnly }

// emit envia um passo do fluxo ao Tracer, se houver.
func (f *Framework) emit(step string, msg interface{}) {
	if f.trace != nil {
		f.trace(step, msg)
	}
}

// record guarda os sinais no histórico (descartando os mais antigos acima de
// HistorySize) e os repassa ao signal handler.
func (f *Framework) record(sigs []ConflictSignal) {
	if len(sigs) == 0 {
		return
	}
	f.histMu.Lock()
	for _, signal := range sigs {
		f.history = append(f.history, cloneSignal(signal))
	}
	if over := len(f.history) - f.cfg.HistorySize; over > 0 {
		f.history = append([]ConflictSignal(nil), f.history[over:]...)
	}
	f.histMu.Unlock()
	if f.onSignal != nil {
		for _, s := range sigs {
			f.onSignal(cloneSignal(s))
		}
	}
}

// RecentSignals devolve uma cópia dos sinais de conflito recentes, do mais
// antigo para o mais novo.
func (f *Framework) RecentSignals() []ConflictSignal {
	f.histMu.Lock()
	defer f.histMu.Unlock()
	var signals []ConflictSignal
	for _, signal := range f.history {
		signals = append(signals, cloneSignal(signal))
	}
	return signals
}

func cloneSignal(s ConflictSignal) ConflictSignal {
	s.Actors = append([]string(nil), s.Actors...)
	s.Decisions = append([]Decision(nil), s.Decisions...)
	s.DegradOccurrences = append([]DegradationOccurrence(nil), s.DegradOccurrences...)
	for i := range s.DegradOccurrences {
		s.DegradOccurrences[i].Decisions = append([]ControlMessage(nil), s.DegradOccurrences[i].Decisions...)
	}
	return s
}

// normalize valida msg e preenche os valores padrão: comando Modify, timestamp
// de recepção (ou corrigido, se o relógio do xApp estiver desajustado) e
// controlTimespan padrão.
func (f *Framework) normalize(msg ControlMessage) (ControlMessage, error) {
	if err := trimAndBoundFields(&msg); err != nil {
		return msg, err
	}
	if err := validateRequiredFields(msg); err != nil {
		return msg, err
	}
	if msg.Command == "" {
		msg.Command = CommandModify
	}
	if err := f.normalizeTimestamp(&msg); err != nil {
		return msg, err
	}
	return msg, f.normalizeTimespan(&msg)
}

// trimAndBoundFields remove espaços das pontas de cada campo de texto e
// rejeita campos maiores que maxFieldLen.
func trimAndBoundFields(msg *ControlMessage) error {
	for _, p := range []*string{&msg.Source, &msg.Command, &msg.TargetParameter, &msg.TargetValue,
		&msg.TargetCell, &msg.TargetUE, &msg.TargetBearer, &msg.Timestamp, &msg.ControlTimespan} {
		*p = strings.TrimSpace(*p)
		if len(*p) > maxFieldLen {
			return fmt.Errorf("%w: field longer than %d bytes", ErrInvalidMessage, maxFieldLen)
		}
	}
	return nil
}

// validateRequiredFields exige source, targetParameter e exatamente um alvo.
func validateRequiredFields(msg ControlMessage) error {
	if msg.Source == "" {
		return fmt.Errorf("%w: missing source", ErrInvalidMessage)
	}
	if msg.TargetParameter == "" {
		return fmt.Errorf("%w: missing targetParameter", ErrInvalidMessage)
	}
	targets := 0
	for _, t := range []string{msg.TargetCell, msg.TargetUE, msg.TargetBearer} {
		if t != "" {
			targets++
		}
	}
	if targets != 1 {
		return fmt.Errorf("%w: exactly one of targetCell, targetUE, targetBearer is required", ErrInvalidMessage)
	}
	return nil
}

// normalizeTimestamp usa o horário de recepção quando o timestamp falta ou se
// afasta mais que MaxClockSkew do relógio do CM, e reescreve o timestamp no
// formato dos templates.
func (f *Framework) normalizeTimestamp(msg *ControlMessage) error {
	now := f.now()
	if msg.Timestamp == "" {
		msg.Timestamp = FormatTimestamp(now)
		return nil
	}
	t, err := ParseTimestamp(msg.Timestamp)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMessage, err)
	}
	if skew := now.Sub(t); skew > f.cfg.MaxClockSkew || -skew > f.cfg.MaxClockSkew {
		t = now
	}
	msg.Timestamp = FormatTimestamp(t)
	return nil
}

// normalizeTimespan aplica o controlTimespan padrão e rejeita valores
// inválidos ou acima de maxControlTimespan.
func (f *Framework) normalizeTimespan(msg *ControlMessage) error {
	if msg.ControlTimespan == "" {
		msg.ControlTimespan = strconv.FormatInt(f.cfg.DefaultControlTimespan.Milliseconds(), 10)
	}
	d, err := msg.Timespan()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidMessage, err)
	}
	if d > maxControlTimespan {
		return fmt.Errorf("%w: controlTimespan above %v", ErrInvalidMessage, maxControlTimespan)
	}
	return nil
}

// EvaluateControl avalia uma proposta E2 sob o mutex do framework.
func (f *Framework) EvaluateControl(msg ControlMessage) (Verdict, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.CycleOnly() {
		return Verdict{}, fmt.Errorf("%w: submit a sealed control cycle", ErrCycleConflict)
	}
	msg, err := f.normalize(msg)
	if err != nil {
		return Verdict{}, err
	}
	f.emit("ControlProposal", msg)
	verdict, err := f.evaluateIntentControl(msg)
	if err == nil {
		f.emit("ControlVerdict", verdict)
	}
	return verdict, err
}

// pruneStoredControls limita a limpeza SDL a uma vez por ciclo. O estado
// usado na arbitragem é atualizado separadamente em toda avaliação.
func (f *Framework) pruneStoredControls(now time.Time) error {
	if !f.lastControlPrune.IsZero() && now.Sub(f.lastControlPrune) < intentCycle {
		return nil
	}
	records, err := f.db.FetchAll(TableRecentlyChangedParameters)
	if err != nil {
		return err
	}
	var expired []string
	for _, r := range records {
		var msg ControlMessage
		if json.Unmarshal(r.Content, &msg) != nil {
			continue
		}
		at, clockErr := msg.Time()
		span, spanErr := msg.Timespan()
		if clockErr == nil && spanErr == nil && now.After(at.Add(span+10*time.Second)) {
			expired = append(expired, r.RecordID)
		}
	}
	if len(expired) > 0 {
		if err := f.db.Remove(TableRecentlyChangedParameters, expired...); err != nil {
			return err
		}
	}
	f.lastControlPrune = now
	return nil
}

// ParameterGroups devolve as definições de PG gravadas no banco.
func (f *Framework) ParameterGroups() ([]ParameterGroup, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.parameterGroupsLocked()
}

// parameterGroupsLocked é ParameterGroups para quem já tem f.mu.
func (f *Framework) parameterGroupsLocked() ([]ParameterGroup, error) {
	recs, err := f.db.FetchAll(TableParameterGroups)
	if err != nil {
		return nil, err
	}
	out := make([]ParameterGroup, 0, len(recs))
	for _, r := range recs {
		var g ParameterGroup
		if err := json.Unmarshal(r.Content, &g); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, nil
}

// SetParameterGroups substitui as definições de PG ("configuradas manualmente
// pela operadora", segundo o artigo). Os grupos são validados antes de
// qualquer escrita: nomes não vazios e únicos, parâmetros com nome e tipo de alvo.
func (f *Framework) SetParameterGroups(groups []ParameterGroup) error {
	if err := validateParameterGroups(groups); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.clearTable(TableParameterGroups); err != nil {
		return err
	}
	for i, g := range groups {
		raw, err := json.Marshal(g)
		if err != nil {
			return err
		}
		if err := f.db.Store(TableParameterGroups, strconv.Itoa(i), raw); err != nil {
			return err
		}
	}
	if f.cfg.GroupDetection && f.cd != nil {
		f.cd.groups = newGroupIndex(groups)
	}
	return nil
}

// GroupDetection informa se a detecção guiada por ParameterGroups está ligada.
func (f *Framework) GroupDetection() bool { return f.cfg.GroupDetection }

// notifyGuidanceChange avisa o handler de E2 Guidance Modification.
func (f *Framework) notifyGuidanceChange(cell string) {
	if f.onGuidanceChange != nil {
		f.onGuidanceChange(cell)
	}
}

// validateParameterGroups confere nomes, duplicidades e tamanhos dos PGs.
func validateParameterGroups(groups []ParameterGroup) error {
	seen := map[string]struct{}{}
	for _, g := range groups {
		if g.GroupName == "" || len(g.GroupName) > maxFieldLen {
			return fmt.Errorf("%w: invalid groupName", ErrInvalidMessage)
		}
		if _, dup := seen[g.GroupName]; dup {
			return fmt.Errorf("%w: duplicate group %q", ErrInvalidMessage, g.GroupName)
		}
		seen[g.GroupName] = struct{}{}
		for _, p := range g.Parameters {
			if p.ParameterName == "" || p.ChangeTarget == "" || len(p.ParameterName) > maxFieldLen || len(p.ChangeTarget) > maxFieldLen {
				return fmt.Errorf("%w: invalid parameter in group %q", ErrInvalidMessage, g.GroupName)
			}
		}
	}
	return nil
}

// clearTable apaga todos os registros de uma tabela; f.mu deve estar travado.
func (f *Framework) clearTable(table string) error {
	old, err := f.db.FetchAll(table)
	if err != nil {
		return err
	}
	ids := make([]string, 0, len(old))
	for _, r := range old {
		ids = append(ids, r.RecordID)
	}
	return f.db.Remove(table, ids...)
}

// Table devolve o conteúdo atual de uma tabela do CMF, no formato das
// respostas FetchAll do artigo (DCD4, ICD3, ICD6, ImCD8). Nome de tabela
// desconhecido é [ErrInvalidMessage].
func (f *Framework) Table(name string) (TableData, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch name {
	case TableRecentlyChangedParameters, TableParameterGroups:
		return f.rawTable(name)
	case TableRecentlyChangedParameterGroups:
		return f.groupChangesTable()
	case TableRANKPIDegradationOccurences:
		return f.occurrencesTable()
	}
	return TableData{}, fmt.Errorf("%w: unknown table %q", ErrInvalidMessage, name)
}

// rawTable devolve os registros da tabela como estão gravados.
func (f *Framework) rawTable(name string) (TableData, error) {
	recs, err := f.db.FetchAll(name)
	if err != nil {
		return TableData{}, err
	}
	return f.tableData(name, recs), nil
}

// groupChangesTable devolve RecentlyChangedParameterGroups na visão por grupo
// de ICD6. Registros que não decodificam são omitidos.
func (f *Framework) groupChangesTable() (TableData, error) {
	recs, err := f.db.FetchAll(TableRecentlyChangedParameterGroups)
	if err != nil {
		return TableData{}, err
	}
	groups, err := f.parameterGroupsLocked()
	if err != nil {
		return TableData{}, err
	}
	var changes []groupChange
	for _, r := range recs {
		var c ChangedParameterGroups
		if json.Unmarshal(r.Content, &c) != nil {
			continue
		}
		for _, g := range c.ChangedParameterGroups {
			at, _ := g.Message.Time()
			changes = append(changes, groupChange{recordID: r.RecordID, group: g.GroupName, msg: g.Message, at: at})
		}
	}
	return f.tableData(TableRecentlyChangedParameterGroups, groupView(changes, groups)), nil
}

// occurrencesTable devolve RANKPIDegradationOccurences na visão de ImCD8.
// Registros que não decodificam são omitidos.
func (f *Framework) occurrencesTable() (TableData, error) {
	recs, err := f.db.FetchAll(TableRANKPIDegradationOccurences)
	if err != nil {
		return TableData{}, err
	}
	view := make([]Record, 0, len(recs))
	for _, r := range recs {
		var s KPIDegradationStored
		if json.Unmarshal(r.Content, &s) != nil {
			continue
		}
		raw, _ := json.Marshal(s.record())
		view = append(view, Record{RecordID: r.RecordID, Content: raw})
	}
	return f.tableData(TableRANKPIDegradationOccurences, view), nil
}

func (f *Framework) tableData(name string, records []Record) TableData {
	if records == nil {
		records = []Record{}
	}
	return TableData{Table: name, Timestamp: FormatTimestamp(f.now()), Records: records}
}
