# Pacote cmf

`import "conflict-manager/cmf"` — diretório `ric-plt-conflictmgr/cmf`

**Sumário:** [Visão geral](#visao-geral) · [FormatTimestamp](#FormatTimestamp) · [ParseTimestamp](#ParseTimestamp) · [SortRecords](#SortRecords) · [belongsToNode](#belongsToNode) · [distinctSources](#distinctSources) · [groupOrder](#groupOrder) · [parseFinite](#parseFinite) · [penaltyKey](#penaltyKey) · [sequentialIDs](#sequentialIDs) · [signature](#signature) · [sortByTime](#sortByTime) · [sortByTimeDesc](#sortByTimeDesc) · [trimAndBoundFields](#trimAndBoundFields) · [validateConfig](#validateConfig) · [validateParameterGroups](#validateParameterGroups) · [validateRequiredFields](#validateRequiredFields) · [CDAgent](#CDAgent) · [CRAgent](#CRAgent) · [CRConfig](#CRConfig) · [CRMode](#CRMode) · [ChangedParameterGroup](#ChangedParameterGroup) · [ChangedParameterGroups](#ChangedParameterGroups) · [Config](#Config) · [ConflictSignal](#ConflictSignal) · [ControlMessage](#ControlMessage) · [Database](#Database) · [Decision](#Decision) · [Degradation](#Degradation) · [DegradationOccurrence](#DegradationOccurrence) · [FetchAllRequest](#FetchAllRequest) · [Framework](#Framework) · [GroupParameter](#GroupParameter) · [ImCDConfig](#ImCDConfig) · [KPIDefinition](#KPIDefinition) · [KPIDegradationMessage](#KPIDegradationMessage) · [KPIDegradationRecord](#KPIDegradationRecord) · [KPIDegradationStored](#KPIDegradationStored) · [MemoryDatabase](#MemoryDatabase) · [Option](#Option) · [PMAttribute](#PMAttribute) · [PMData](#PMData) · [PMEvent](#PMEvent) · [PMEventData](#PMEventData) · [PMSource](#PMSource) · [PMon](#PMon) · [PMonConfig](#PMonConfig) · [ParameterGroup](#ParameterGroup) · [ParameterGroupChanges](#ParameterGroupChanges) · [Record](#Record) · [StoreRequest](#StoreRequest) · [TableData](#TableData) · [Tracer](#Tracer) · [Verdict](#Verdict) · [baseline](#baseline) · [groupChange](#groupChange) · [occurrence](#occurrence) · [storedDecision](#storedDecision)

## <a id="visao-geral"></a>Visão geral

Package cmf implementa o Conflict Mitigation Framework (CMF), o componente CM (Conflict Management) da Near-RT RIC descrito por C. Adamczyk e A. Kliks, "Conflict Mitigation Framework and Conflict Detection in O-RAN Near-RT RIC", IEEE Communications Magazine, dez. 2023 (DOI 10.1109/MCOM.018.2200752).

#### Por que existe

Numa Near-RT RIC vários xApps controlam a mesma rede de acesso (RAN) ao mesmo tempo. Cada um otimiza o seu próprio objetivo e não conhece os demais: o xApp de MRO (Mobility Robustness Optimization) ajusta histerese e TTT do handover, enquanto o xApp de MLB (Mobility Load Balancing) ajusta o CIO das células. Os três parâmetros movem a mesma fronteira de handover, então as decisões de um podem anular as do outro. O CMF observa todas as decisões antes de elas chegarem à RAN, detecta esses conflitos e decide quais decisões valem.

#### Componentes (Fig. 2 do artigo)

  - CD Agent (Conflict Detection), em [CDAgent](#CDAgent), com três detectores: DCD (direto: dois xApps alteram o mesmo parâmetro do mesmo alvo), ICD (indireto: parâmetros diferentes do mesmo Parameter Group) e ImCD (implícito: degradação de KPI correlacionada com decisões recentes).
  - PMon (Performance Monitoring), em [PMon](#PMon): detecta degradação de KPI nos dados de PM enviados pelos nós da RAN e dispara o ImCD.
  - CR Agent (Conflict Resolution), em [CRAgent](#CRAgent): decide se cada decisão entra em vigor. O artigo avalia a priorização de um xApp ([ModePriority](#ModePriority)).
  - Banco de dados da Near-RT RIC, em [Database](#Database): as tabelas do CMF ficam no SDL (pacote sdlstore) ou em memória ([MemoryDatabase](#MemoryDatabase)) nos testes.

#### Fluxo de uma decisão

[Framework.EvaluateControl](#Framework.EvaluateControl) recebe a mensagem de controle de um xApp (passo DCD1/ICD1), executa DCD e ICD antes da ação e devolve o veredito do CR Agent ([Verdict](#Verdict)). [Framework.HandlePMData](#Framework.HandlePMData) recebe dados de PM (ImCD1) e executa o ImCD depois da ação. Cada mensagem trocada com o banco e com o CR Agent é emitida para um [Tracer](#Tracer) com o rótulo do passo correspondente das Figs. 3 e 4 (DCD1..DCD5, ICD1..ICD7, ImCD1..ImCD9), o que permite comparar a execução, passo a passo, com os templates JSON publicados pelos autores.

O pacote usa apenas a biblioteca padrão: não depende do RMR nem do SDL e pode ser testado isoladamente.


## <a id="valores-1"></a>Constantes

<a id="maxFieldLen"></a><a id="maxControlTimespan"></a><a id="maxPMAttributes"></a><a id="defaultHistorySize"></a>

```go
const (
	maxFieldLen        = 256       // tamanho máximo, em bytes, de cada campo de texto
	maxControlTimespan = time.Hour // maior controlTimespan aceito
	maxPMAttributes    = 4096      // máximo de atributos num relatório de PM
	defaultHistorySize = 256       // sinais de conflito guardados em memória
)
```

Limites dos campos das mensagens de controle: validação defensiva da entrada vinda dos xApps.

<a id="TableRecentlyChangedParameters"></a><a id="TableParameterGroups"></a><a id="TableRecentlyChangedParameterGroups"></a><a id="TableRANKPIDegradationOccurences"></a>

```go
const (
	TableRecentlyChangedParameters      = "RecentlyChangedParameters"      // DCD2..DCD4, ImCD2..ImCD3
	TableParameterGroups                = "ParameterGroups"                // ICD2..ICD3, ImCD4..ImCD5
	TableRecentlyChangedParameterGroups = "RecentlyChangedParameterGroups" // ICD4..ICD6
	TableRANKPIDegradationOccurences    = "RANKPIDegradationOccurences"    // ImCD6..ImCD8
)
```

Tabelas do banco de dados (Fig. 2 do artigo). Os nomes são os literais dos templates de referência, inclusive a grafia original de "RANKPIDegradationOccurences".

<a id="CommandStore"></a><a id="CommandFetchAll"></a><a id="CommandNotify"></a><a id="CommandModify"></a>

```go
const (
	CommandStore    = "Store"
	CommandFetchAll = "FetchAll"
	CommandNotify   = "Notify"
	CommandModify   = "Modify"
)
```

Comandos das mensagens: Store e FetchAll são enviados ao banco da Near-RT RIC (via SDL), Notify ao CR Agent e Modify é o comando das mensagens de controle.

<a id="SourceDCD"></a><a id="SourceICD"></a><a id="SourceImCD"></a><a id="ConflictDirect"></a><a id="ConflictIndirect"></a><a id="ConflictImplicit"></a>

```go
const (
	SourceDCD  = "DCD"
	SourceICD  = "ICD"
	SourceImCD = "ImCD"

	ConflictDirect   = "direct"
	ConflictIndirect = "indirect"
	ConflictImplicit = "implicit"
)
```

Detectores (campo "source" de um sinal de conflito) e tipos de conflito.

<a id="TargetCell"></a><a id="TargetUE"></a><a id="TargetBearer"></a>

```go
const (
	TargetCell   = "Cell"
	TargetUE     = "UE"
	TargetBearer = "Bearer"
)
```

Tipos de alvo de controle. O artigo cita usuários, células e bearers; os templates usam só a célula ("targetCell"). O campo "changeTarget" das definições de Parameter Group usa estes mesmos literais ("Cell" nos templates).

<a id="TimestampLayout"></a>

```go
const TimestampLayout = "Mon Jan 02 15:04:05.000 2006"
```

TimestampLayout é o formato de data e hora dos templates de referência, por exemplo "Wed Jan 01 00:00:00.000 2020" (sempre em UTC).


## <a id="valores-2"></a>Variáveis

<a id="ErrInvalidMessage"></a>

```go
var ErrInvalidMessage = errors.New("invalid message")
```

ErrInvalidMessage indica entrada inválida vinda de um xApp; a API REST a traduz em HTTP 400.


## <a id="funcoes"></a>Funções


### <a id="FormatTimestamp"></a>func FormatTimestamp

```go
func FormatTimestamp(t time.Time) string
```

FormatTimestamp converte t para UTC e o formata com [TimestampLayout](#TimestampLayout).


### <a id="ParseTimestamp"></a>func ParseTimestamp

```go
func ParseTimestamp(s string) (time.Time, error)
```

ParseTimestamp interpreta uma data e hora no formato dos templates e, para interoperar com outros clientes, também em RFC 3339 (com ou sem fração de segundo). O resultado está sempre em UTC.


### <a id="SortRecords"></a>func SortRecords

```go
func SortRecords(records []Record)
```

SortRecords ordena os registros por recordId: numericamente quando os dois identificadores comparados são números, lexicograficamente nos demais casos. Assim "2" vem antes de "10", como nos templates de referência.


### <a id="belongsToNode"></a>func belongsToNode

```go
func belongsToNode(target, node string) bool
```

belongsToNode informa se o alvo de controle target é o próprio nó node ou uma das suas células, isto é, o id do nó seguido de um separador ("000-000-000" é dono de "000-000-000-000001"). Um simples prefixo não basta: o nó "1" não é dono da célula "12" (no cenário NORI cada célula é um nó E2).


### <a id="distinctSources"></a>func distinctSources

```go
func distinctSources(ds []storedDecision) int
```

distinctSources conta os xApps diferentes entre as decisões.


### <a id="groupOrder"></a>func groupOrder

```go
func groupOrder(byGroup map[string][]groupChange, groups []ParameterGroup) []string
```

groupOrder devolve os nomes de byGroup na ordem das definições de PG, seguidos dos grupos que não estão nas definições, em ordem alfabética.


### <a id="parseFinite"></a>func parseFinite

```go
func parseFinite(s string) (float64, bool)
```

parseFinite converte o texto em número, rejeitando NaN e infinito.


### <a id="penaltyKey"></a>func penaltyKey

```go
func penaltyKey(msg ControlMessage) string
```

penaltyKey identifica a penalidade de um xApp num alvo.


### <a id="sequentialIDs"></a>func sequentialIDs

```go
func sequentialIDs() func() string
```

sequentialIDs devolve um gerador de recordIds numéricos crescentes. O valor inicial é o horário em microssegundos, para que os ids continuem crescendo depois de um reinício do CM (o banco SDL sobrevive ao pod).


### <a id="signature"></a>func signature

```go
func signature(msgs []ControlMessage) string
```

signature identifica um conjunto de decisões conflitantes pelos xApps e parâmetros envolvidos ("xApp|tipo|parâmetro" ordenados). Valores e horários mudam de uma ocorrência para outra e não entram na assinatura.


### <a id="sortByTime"></a>func sortByTime

```go
func sortByTime(ds []storedDecision)
```

sortByTime ordena as decisões da mais antiga para a mais nova; empates são desfeitos pelo recordId, para a ordem ser determinística.


### <a id="sortByTimeDesc"></a>func sortByTimeDesc

```go
func sortByTimeDesc(ds []storedDecision)
```

sortByTimeDesc ordena da mais nova para a mais antiga (ordem de ImCD6/8/9).


### <a id="trimAndBoundFields"></a>func trimAndBoundFields

```go
func trimAndBoundFields(msg *ControlMessage) error
```

trimAndBoundFields remove espaços das pontas de cada campo de texto e rejeita campos maiores que maxFieldLen.


### <a id="validateConfig"></a>func validateConfig

```go
func validateConfig(c *Config) error
```

validateConfig rejeita configurações inválidas e completa as omitidas com valores seguros (modo none, limiar e decisões mínimas do ImCD, histórico).


### <a id="validateParameterGroups"></a>func validateParameterGroups

```go
func validateParameterGroups(groups []ParameterGroup) error
```

validateParameterGroups confere nomes, duplicidades e tamanhos dos PGs.


### <a id="validateRequiredFields"></a>func validateRequiredFields

```go
func validateRequiredFields(msg ControlMessage) error
```

validateRequiredFields exige source, targetParameter e exatamente um alvo.


## <a id="tipos"></a>Tipos


### <a id="CDAgent"></a>type CDAgent

```go
type CDAgent struct {
	db        Database
	now       func() time.Time
	trace     Tracer
	newID     func() string
	retention time.Duration // tempo extra, após o controlTimespan, para a correlação do ImCD
	imcd      ImCDConfig
}
```

CDAgent é o Conflict Detection Agent. Não é seguro para uso concorrente: o [Framework](#Framework) serializa as chamadas.


#### <a id="CDAgent.DetectDirect"></a>func CDAgent.DetectDirect

```go
func (a *CDAgent) DetectDirect(recordID string, msg ControlMessage) ([]ConflictSignal, error)
```

DetectDirect executa o DCD para uma nova mensagem de controle (passos DCD2..DCD5; o DCD1 é a própria mensagem, emitida pelo [Framework](#Framework)).

Há conflito direto quando outra decisão em vigor, de outro xApp, tem o mesmo alvo e o mesmo parâmetro.


#### <a id="CDAgent.DetectImplicit"></a>func CDAgent.DetectImplicit

```go
func (a *CDAgent) DetectImplicit(pm PMData, degradations []Degradation) ([]ConflictSignal, error)
```

DetectImplicit executa o ImCD para as degradações de KPI que o PMon achou num relatório de PM (passos ImCD2..ImCD9; o ImCD1 são os dados de PM, emitidos pelo [Framework](#Framework)). Devolve um sinal ImCD9 por limiar ultrapassado.


#### <a id="CDAgent.DetectIndirect"></a>func CDAgent.DetectIndirect

```go
func (a *CDAgent) DetectIndirect(recordID string, msg ControlMessage) ([]ConflictSignal, error)
```

DetectIndirect executa o ICD para uma nova mensagem de controle (passos ICD2..ICD7).

Há conflito indireto quando outra decisão em vigor, de outro xApp e sobre o mesmo alvo, altera um parâmetro diferente que pertence ao mesmo PG. O mesmo parâmetro é conflito direto e fica com o DCD. Um sinal ICD7 é emitido por grupo com conflito.


#### <a id="CDAgent.RemoveDecision"></a>func CDAgent.RemoveDecision

```go
func (a *CDAgent) RemoveDecision(recordID string) error
```

RemoveDecision apaga uma mensagem de controle das tabelas "Recently changed", para que uma decisão bloqueada pelo CR Agent nunca seja considerada em vigor (ela não chegou à RAN).


#### <a id="CDAgent.correlate"></a>func CDAgent.correlate

```go
func (a *CDAgent) correlate(decisions []storedDecision, groups []ParameterGroup) []storedDecision
```

correlate responde à pergunta do ImCD: quais parâmetros e/ou PGs foram alterados recentemente por muitas mensagens de controle? Agrupa as decisões por parâmetro e por PG e seleciona os grupos com pelo menos MinDecisions decisões de pelo menos dois xApps. Devolve as decisões selecionadas da mais nova para a mais antiga, como em ImCD6/ImCD8/ImCD9.


#### <a id="CDAgent.decisionExpired"></a>func CDAgent.decisionExpired

```go
func (a *CDAgent) decisionExpired(msg ControlMessage, now time.Time) (expired bool, at time.Time)
```

decisionExpired informa se a decisão msg já pode sair das tabelas "Recently changed": venceu o controlTimespan e o período de retenção do ImCD. Mensagens com timestamp ou timespan inválido também contam como vencidas. Devolve ainda o instante da decisão.


#### <a id="CDAgent.decisionsInEffect"></a>func CDAgent.decisionsInEffect

```go
func (a *CDAgent) decisionsInEffect(all []storedDecision, pm PMData, deg Degradation) []storedDecision
```

decisionsInEffect filtra as decisões que estavam em vigor no instante da degradação e, com NodeScoped, que têm como alvo o nó que enviou os dados de PM.


#### <a id="CDAgent.detectImplicitOne"></a>func CDAgent.detectImplicitOne

```go
func (a *CDAgent) detectImplicitOne(pm PMData, deg Degradation) (*ConflictSignal, error)
```

detectImplicitOne trata uma degradação: correlaciona com as decisões em vigor, registra a ocorrência e, se o contador de ocorrências iguais chegou ao limiar, devolve o sinal ImCD9.


#### <a id="CDAgent.emit"></a>func CDAgent.emit

```go
func (a *CDAgent) emit(step string, msg interface{})
```

emit envia um passo do fluxo ao Tracer, se houver.


#### <a id="CDAgent.fetchAll"></a>func CDAgent.fetchAll

```go
func (a *CDAgent) fetchAll(step, table string) ([]Record, error)
```

fetchAll lê uma tabela inteira, emitindo o pedido FetchAll com o rótulo step.


#### <a id="CDAgent.groupChanges"></a>func CDAgent.groupChanges

```go
func (a *CDAgent) groupChanges(fetchStep, dataStep string, groups []ParameterGroup) ([]groupChange, error)
```

groupChanges lê RecentlyChangedParameterGroups, apaga os registros vencidos e emite a visão por grupo de ICD6. Um registro é vencido quando qualquer uma das suas mensagens está vencida.


#### <a id="CDAgent.liveGroupChanges"></a>func CDAgent.liveGroupChanges

```go
func (a *CDAgent) liveGroupChanges(r Record, now time.Time) (changes []groupChange, ok bool)
```

liveGroupChanges decodifica um registro de RecentlyChangedParameterGroups. ok é false quando o registro é inválido ou está vencido.


#### <a id="CDAgent.occurrences"></a>func CDAgent.occurrences

```go
func (a *CDAgent) occurrences() ([]occurrence, error)
```

occurrences lê RANKPIDegradationOccurences (ImCD7), apaga os registros inválidos ou mais antigos que OccurrenceWindow e emite a visão de ImCD8, da ocorrência mais nova para a mais antiga.


#### <a id="CDAgent.parameterGroups"></a>func CDAgent.parameterGroups

```go
func (a *CDAgent) parameterGroups(fetchStep, dataStep string) ([]ParameterGroup, error)
```

parameterGroups lê as definições de Parameter Group (ICD2/ICD3, ImCD4/ImCD5).


#### <a id="CDAgent.recentDecisions"></a>func CDAgent.recentDecisions

```go
func (a *CDAgent) recentDecisions(fetchStep, dataStep string) ([]storedDecision, error)
```

recentDecisions lê RecentlyChangedParameters, apaga os registros vencidos (também de RecentlyChangedParameterGroups) e devolve os demais. fetchStep e dataStep são os rótulos do pedido e da resposta (DCD3/DCD4 ou ImCD2/ImCD3).


#### <a id="CDAgent.removeDecisions"></a>func CDAgent.removeDecisions

```go
func (a *CDAgent) removeDecisions(recordIDs ...string) error
```

removeDecisions apaga decisões das duas tabelas "Recently changed"; o registro de um grupo usa o mesmo recordId da mensagem.


#### <a id="CDAgent.reportImplicit"></a>func CDAgent.reportImplicit

```go
func (a *CDAgent) reportImplicit(kpi string, matching []occurrence) (*ConflictSignal, error)
```

reportImplicit emite o sinal ImCD9 (limiar ultrapassado) e apaga as ocorrências relacionadas ao conflito informado.


#### <a id="CDAgent.store"></a>func CDAgent.store

```go
func (a *CDAgent) store(step, table, recordID string, content interface{}, traceID bool) error
```

store grava content na tabela e emite o pedido Store com o rótulo step. traceID decide se o recordId aparece na mensagem emitida (os templates de ICD4 e ImCD6 não o incluem).


#### <a id="CDAgent.tableData"></a>func CDAgent.tableData

```go
func (a *CDAgent) tableData(table string, records []Record) TableData
```

tableData monta a resposta de um FetchAll, com o horário atual. Uma lista nula vira lista vazia, para o JSON trazer "records": \[].


### <a id="CRAgent"></a>type CRAgent

```go
type CRAgent struct {
	cfg  CRConfig
	rank map[string]int // xApp -> posição na lista de prioridade (0 = maior)

	mu      sync.Mutex
	penalty map[string]time.Time // chave de penalidade -> fim da penalidade
}
```

CRAgent é o Conflict Resolution Agent. É seguro para uso concorrente.


#### <a id="NewCRAgent"></a>func NewCRAgent

```go
func NewCRAgent(cfg CRConfig) *CRAgent
```

NewCRAgent cria um CR Agent. Nomes repetidos na lista de prioridade ficam com a primeira posição.


#### <a id="CRAgent.Mode"></a>func CRAgent.Mode

```go
func (c *CRAgent) Mode() CRMode
```

Mode devolve o modo configurado.


#### <a id="CRAgent.OnImplicit"></a>func CRAgent.OnImplicit

```go
func (c *CRAgent) OnImplicit(sig ConflictSignal, now time.Time)
```

OnImplicit trata um sinal ImCD9: em [ModePriority](#ModePriority) com ImplicitPenalty > 0, penaliza todos os xApps envolvidos que não sejam o mais prioritário, nos alvos das suas decisões.


#### <a id="CRAgent.Penalised"></a>func CRAgent.Penalised

```go
func (c *CRAgent) Penalised(msg ControlMessage, now time.Time) (bool, string)
```

Penalised informa se msg está bloqueada por uma penalidade de conflito implícito ainda em vigor e, nesse caso, o motivo. Penalidades vencidas são apagadas.


#### <a id="CRAgent.Resolve"></a>func CRAgent.Resolve

```go
func (c *CRAgent) Resolve(msg ControlMessage, signals []ConflictSignal) Verdict
```

Resolve decide se msg entra em vigor, dados os conflitos que DCD e ICD detectaram para ela. Só o modo [ModePriority](#ModePriority) bloqueia: a mensagem é recusada se alguma decisão conflitante for de um xApp mais prioritário.


#### <a id="CRAgent.rankOf"></a>func CRAgent.rankOf

```go
func (c *CRAgent) rankOf(source string) int
```

rankOf devolve a posição do xApp na lista de prioridade; xApps fora da lista ficam depois de todos os listados (menor prioridade).


### <a id="CRConfig"></a>type CRConfig

```go
type CRConfig struct {
	Mode CRMode
	// Priority lista os xApps (campo source) do mais para o menos prioritário.
	Priority []string
	// ImplicitPenalty é por quanto tempo um xApp de menor prioridade fica
	// bloqueado num alvo depois de um conflito implícito (0 desliga).
	ImplicitPenalty time.Duration
}
```

CRConfig configura o CR Agent.


### <a id="CRMode"></a>type CRMode

```go
type CRMode string
```

CRMode seleciona o esquema de resolução de conflitos.


#### <a id="valores-3"></a>Constantes de CRMode

<a id="ModeDisabled"></a><a id="ModeNone"></a><a id="ModePriority"></a>

```go
const (
	ModeDisabled CRMode = "disabled" // CMF desabilitado: sem detecção, tudo é permitido
	ModeNone     CRMode = "none"     // detecta e informa, nunca bloqueia
	ModePriority CRMode = "priority" // bloqueia o xApp de menor prioridade
)
```

Modos do CR Agent.


### <a id="ChangedParameterGroup"></a>type ChangedParameterGroup

```go
type ChangedParameterGroup struct {
	GroupName string         `json:"groupName"`
	Message   ControlMessage `json:"message"`
}
```

ChangedParameterGroup associa uma mensagem de controle a um PG (item de ICD4).


### <a id="ChangedParameterGroups"></a>type ChangedParameterGroups

```go
type ChangedParameterGroups struct {
	ChangedParameterGroups []ChangedParameterGroup `json:"changedParameterGroups"`
}
```

ChangedParameterGroups é o conteúdo gravado pelo passo ICD4.

	{"changedParameterGroups": [{"groupName": "...", "message": {...}}]}


#### <a id="notedGroups"></a>func notedGroups

```go
func notedGroups(groups []ParameterGroup, msg ControlMessage) ChangedParameterGroups
```

notedGroups devolve os PGs que contêm o parâmetro alterado por msg, já no formato gravado por ICD4.


### <a id="Config"></a>type Config

```go
type Config struct {
	// DefaultControlTimespan vale para mensagens sem controlTimespan.
	DefaultControlTimespan time.Duration
	// MaxClockSkew: um timestamp de mensagem mais distante que isso do relógio
	// do CM é trocado pelo horário de recepção (protege contra relógios de xApp
	// desajustados).
	MaxClockSkew time.Duration
	ImCD         ImCDConfig
	PMon         PMonConfig
	CR           CRConfig
	// ParameterGroups inicializa a tabela ParameterGroups quando ela está vazia.
	ParameterGroups []ParameterGroup
	// HistorySize limita a lista em memória dos sinais de conflito recentes.
	HistorySize int
}
```

Config configura o [Framework](#Framework).


#### <a id="DefaultConfig"></a>func DefaultConfig

```go
func DefaultConfig() Config
```

DefaultConfig devolve uma configuração pronta para uso: timespan padrão de 500 ms (como nos templates), CR Agent no modo [ModeNone](#ModeNone) e o PMon com os KPIs de [DefaultKPIs](#DefaultKPIs).


### <a id="ConflictSignal"></a>type ConflictSignal

```go
type ConflictSignal struct {
	Source            string                  `json:"source"`
	Command           string                  `json:"command"`
	ConflictType      string                  `json:"conflictType"`
	Timestamp         string                  `json:"timestamp"`
	GroupName         string                  `json:"groupName,omitempty"`
	Decisions         []Decision              `json:"decisions,omitempty"`
	DegradKPI         string                  `json:"degradKPI,omitempty"`
	DegradOccurrences []DegradationOccurrence `json:"degradOccurrences,omitempty"`
}
```

ConflictSignal é a notificação que o CD Agent envia ao CR Agent.

DCD5: {"source": "DCD", "command": "Notify", "conflictType": "direct", "timestamp": "...", "decisions": \[{"content": {...}}]}

ICD7: igual, com "groupName", "source": "ICD" e "conflictType": "indirect".

ImCD9: {"source": "ImCD", "command": "Notify", "conflictType": "implicit", "timestamp": "...", "degradKPI": "AverageDLThroughput", "degradOccurrences": \[{"timestamp": "...", "decisions": \[{...}]}]}


#### <a id="preActionSignal"></a>func preActionSignal

```go
func preActionSignal(source, conflictType, group string, conflicting []storedDecision,
	recordID string, msg ControlMessage, now time.Time) ConflictSignal
```

preActionSignal monta o sinal DCD5 ou ICD7: as decisões conflitantes mais a própria mensagem nova, em ordem cronológica.


#### <a id="ConflictSignal.Messages"></a>func ConflictSignal.Messages

```go
func (s ConflictSignal) Messages() []ControlMessage
```

Messages devolve todas as mensagens de controle citadas pelo sinal, tanto as decisões diretas/indiretas quanto as das ocorrências de degradação.


### <a id="ControlMessage"></a>type ControlMessage

```go
type ControlMessage struct {
	Source          string `json:"source"`
	Command         string `json:"command"`
	TargetParameter string `json:"targetParameter"`
	TargetValue     string `json:"targetValue"`
	TargetCell      string `json:"targetCell,omitempty"`
	TargetUE        string `json:"targetUE,omitempty"`
	TargetBearer    string `json:"targetBearer,omitempty"`
	Timestamp       string `json:"timestamp"`
	ControlTimespan string `json:"controlTimespan"`
}
```

ControlMessage é a mensagem de controle da RAN emitida por um xApp e redirecionada ao CMF pela infraestrutura de mensagens da Near-RT RIC (passos DCD1 e ICD1).

Template de referência ("DCD 1 E2 control message.json"):

	{"source": "xApp1", "command": "Modify", "targetParameter": "TxPower",
	 "targetValue": "32", "targetCell": "000-000-000-000001",
	 "timestamp": "Wed Jan 01 00:00:00.000 2020", "controlTimespan": "500"}

ControlTimespan é a duração, em milissegundos, durante a qual o xApp espera que a decisão fique em vigor. TargetUE e TargetBearer estendem o template para os outros dois tipos de alvo citados no artigo; exatamente um alvo deve estar preenchido.


#### <a id="messagesOf"></a>func messagesOf

```go
func messagesOf(ds []storedDecision) []ControlMessage
```

messagesOf extrai as mensagens de controle das decisões, na mesma ordem.


#### <a id="ControlMessage.EffectiveAt"></a>func ControlMessage.EffectiveAt

```go
func (m ControlMessage) EffectiveAt(now time.Time) bool
```

EffectiveAt informa se a decisão está em vigor no instante now, isto é, timestamp \<= now \<= timestamp + controlTimespan. Uma mensagem com timestamp ou timespan inválido nunca é considerada em vigor.


#### <a id="ControlMessage.Target"></a>func ControlMessage.Target

```go
func (m ControlMessage) Target() (kind, id string)
```

Target devolve o tipo do alvo de controle (Cell, UE ou Bearer) e o seu identificador. Devolve duas strings vazias quando nenhum alvo foi informado.


#### <a id="ControlMessage.TargetKey"></a>func ControlMessage.TargetKey

```go
func (m ControlMessage) TargetKey() string
```

TargetKey identifica o alvo de forma única entre os tipos de alvo, no formato "\<tipo>:\<id>" (por exemplo "Cell:7"). Duas decisões só podem conflitar quando têm a mesma TargetKey.


#### <a id="ControlMessage.Time"></a>func ControlMessage.Time

```go
func (m ControlMessage) Time() (time.Time, error)
```

Time devolve o instante em que a decisão foi tomada (campo timestamp).


#### <a id="ControlMessage.Timespan"></a>func ControlMessage.Timespan

```go
func (m ControlMessage) Timespan() (time.Duration, error)
```

Timespan devolve a duração da decisão (campo controlTimespan, em ms). Valores negativos ou não numéricos são erro.


### <a id="Database"></a>type Database

```go
type Database interface {
	// Store grava (ou sobrescreve) um registro.
	Store(table, recordID string, content json.RawMessage) error
	// FetchAll devolve todos os registros de uma tabela, ordenados por
	// recordId (ver [SortRecords]).
	FetchAll(table string) ([]Record, error)
	// Remove apaga registros; identificadores inexistentes são ignorados.
	Remove(table string, recordIDs ...string) error
}
```

Database é o banco da Near-RT RIC visto pelo CMF: um conjunto de tabelas de registros JSON indexados por recordId. É o destino dos comandos Store (DCD2, ICD4, ImCD6) e FetchAll (DCD3, ICD2, ICD5, ImCD2, ImCD4, ImCD7).

As implementações devem ser seguras para uso concorrente.


### <a id="Decision"></a>type Decision

```go
type Decision struct {
	Content ControlMessage `json:"content"`
}
```

Decision envolve uma mensagem de controle dentro de um sinal de conflito (DCD5, ICD7).


#### <a id="decisionsOf"></a>func decisionsOf

```go
func decisionsOf(ds []storedDecision) []Decision
```

decisionsOf converte decisões armazenadas no formato de DCD5/ICD7.


### <a id="Degradation"></a>type Degradation

```go
type Degradation struct {
	SourceID  string    // nó da RAN que enviou os dados de PM
	Attribute string    // nome do atributo de PM (ex. "AverageDLThroughputMbps")
	KPI       string    // nome do KPI usado em ImCD6/ImCD9 (ex. "AverageDLThroughput")
	Time      time.Time // instante da amostra degradada
	Value     float64   // valor observado
	Baseline  float64   // linha de base do PMon no momento da amostra
}
```

Degradation é uma degradação de KPI da RAN que o PMon informa ao ImCD.


### <a id="DegradationOccurrence"></a>type DegradationOccurrence

```go
type DegradationOccurrence struct {
	Timestamp string           `json:"timestamp"`
	Decisions []ControlMessage `json:"decisions"`
}
```

DegradationOccurrence é uma ocorrência de degradação de KPI dentro de ImCD9.


### <a id="FetchAllRequest"></a>type FetchAllRequest

```go
type FetchAllRequest struct {
	Command string `json:"command"`
	Table   string `json:"table"`
}
```

FetchAllRequest pede a leitura de uma tabela inteira (DCD3, ICD2, ICD5, ImCD2, ImCD4, ImCD7).

	{"command": "FetchAll", "table": "RecentlyChangedParameters"}


### <a id="Framework"></a>type Framework

```go
type Framework struct {
	cfg      Config
	db       Database
	now      func() time.Time
	trace    Tracer
	newID    func() string
	onSignal func(ConflictSignal)

	cd   *CDAgent
	cr   *CRAgent
	pmon *PMon

	mu      sync.Mutex // serializa a detecção (ler, comparar e gravar)
	histMu  sync.Mutex // protege history
	history []ConflictSignal
}
```

Framework é o componente CM da Near-RT RIC. É seguro para uso concorrente: a detecção é serializada por um mutex, porque ler o banco, comparar e gravar precisa ser uma operação atômica.


#### <a id="New"></a>func New

```go
func New(db Database, cfg Config, opts ...Option) (*Framework, error)
```

New cria um Framework sobre o banco db e, se a tabela ParameterGroups estiver vazia, grava nela cfg.ParameterGroups. Devolve erro se a configuração for inválida (ver validateConfig) ou se o banco falhar.


#### <a id="Framework.EvaluateControl"></a>func Framework.EvaluateControl

```go
func (f *Framework) EvaluateControl(msg ControlMessage) (Verdict, error)
```

EvaluateControl processa uma mensagem de controle da RAN (DCD1/ICD1) e devolve o veredito do CR Agent.

No modo [ModeDisabled](#ModeDisabled) ("CMF desabilitado" do artigo) toda decisão é permitida sem detecção. Nos demais modos a mensagem passa pelo DCD e pelo ICD; os sinais encontrados vão para o CR Agent, que decide. Uma decisão bloqueada é apagada das tabelas "Recently changed", porque nunca chegou à RAN.


#### <a id="Framework.HandlePMData"></a>func Framework.HandlePMData

```go
func (f *Framework) HandlePMData(pm PMData) ([]ConflictSignal, error)
```

HandlePMData processa um relatório de PM (ImCD1) e devolve os sinais de conflito implícito (ImCD9) que ele disparou. Com o CMF desabilitado ou com o ImCD desligado os dados são aceitos e ignorados.


#### <a id="Framework.Mode"></a>func Framework.Mode

```go
func (f *Framework) Mode() CRMode
```

Mode devolve o modo do CR Agent.


#### <a id="Framework.ParameterGroups"></a>func Framework.ParameterGroups

```go
func (f *Framework) ParameterGroups() ([]ParameterGroup, error)
```

ParameterGroups devolve as definições de PG gravadas no banco.


#### <a id="Framework.RecentSignals"></a>func Framework.RecentSignals

```go
func (f *Framework) RecentSignals() []ConflictSignal
```

RecentSignals devolve uma cópia dos sinais de conflito recentes, do mais antigo para o mais novo.


#### <a id="Framework.SetParameterGroups"></a>func Framework.SetParameterGroups

```go
func (f *Framework) SetParameterGroups(groups []ParameterGroup) error
```

SetParameterGroups substitui as definições de PG ("configuradas manualmente pela operadora", segundo o artigo). Os grupos são validados antes de qualquer escrita: nomes não vazios e únicos, parâmetros com nome e tipo de alvo.


#### <a id="Framework.Table"></a>func Framework.Table

```go
func (f *Framework) Table(name string) (TableData, error)
```

Table devolve o conteúdo atual de uma tabela do CMF, no formato das respostas FetchAll do artigo (DCD4, ICD3, ICD6, ImCD8). Nome de tabela desconhecido é [ErrInvalidMessage](#ErrInvalidMessage).


#### <a id="Framework.clearTable"></a>func Framework.clearTable

```go
func (f *Framework) clearTable(table string) error
```

clearTable apaga todos os registros de uma tabela; f.mu deve estar travado.


#### <a id="Framework.detectPreAction"></a>func Framework.detectPreAction

```go
func (f *Framework) detectPreAction(id string, msg ControlMessage) ([]ConflictSignal, error)
```

detectPreAction executa DCD e ICD e junta os sinais dos dois.


#### <a id="Framework.emit"></a>func Framework.emit

```go
func (f *Framework) emit(step string, msg interface{})
```

emit envia um passo do fluxo ao Tracer, se houver.


#### <a id="Framework.groupChangesTable"></a>func Framework.groupChangesTable

```go
func (f *Framework) groupChangesTable() (TableData, error)
```

groupChangesTable devolve RecentlyChangedParameterGroups na visão por grupo de ICD6. Registros que não decodificam são omitidos.


#### <a id="Framework.normalize"></a>func Framework.normalize

```go
func (f *Framework) normalize(msg ControlMessage) (ControlMessage, error)
```

normalize valida msg e preenche os valores padrão: comando Modify, timestamp de recepção (ou corrigido, se o relógio do xApp estiver desajustado) e controlTimespan padrão.


#### <a id="Framework.normalizeTimespan"></a>func Framework.normalizeTimespan

```go
func (f *Framework) normalizeTimespan(msg *ControlMessage) error
```

normalizeTimespan aplica o controlTimespan padrão e rejeita valores inválidos ou acima de maxControlTimespan.


#### <a id="Framework.normalizeTimestamp"></a>func Framework.normalizeTimestamp

```go
func (f *Framework) normalizeTimestamp(msg *ControlMessage) error
```

normalizeTimestamp usa o horário de recepção quando o timestamp falta ou se afasta mais que MaxClockSkew do relógio do CM, e reescreve o timestamp no formato dos templates.


#### <a id="Framework.occurrencesTable"></a>func Framework.occurrencesTable

```go
func (f *Framework) occurrencesTable() (TableData, error)
```

occurrencesTable devolve RANKPIDegradationOccurences na visão de ImCD8. Registros que não decodificam são omitidos.


#### <a id="Framework.parameterGroupsLocked"></a>func Framework.parameterGroupsLocked

```go
func (f *Framework) parameterGroupsLocked() ([]ParameterGroup, error)
```

parameterGroupsLocked é ParameterGroups para quem já tem f.mu.


#### <a id="Framework.rawTable"></a>func Framework.rawTable

```go
func (f *Framework) rawTable(name string) (TableData, error)
```

rawTable devolve os registros da tabela como estão gravados.


#### <a id="Framework.record"></a>func Framework.record

```go
func (f *Framework) record(sigs []ConflictSignal)
```

record guarda os sinais no histórico (descartando os mais antigos acima de HistorySize) e os repassa ao signal handler.


#### <a id="Framework.resolve"></a>func Framework.resolve

```go
func (f *Framework) resolve(msg ControlMessage, signals []ConflictSignal) Verdict
```

resolve consulta o CR Agent: primeiro as penalidades de conflitos implícitos em vigor, depois a resolução dos conflitos detectados agora.


#### <a id="Framework.seedParameterGroups"></a>func Framework.seedParameterGroups

```go
func (f *Framework) seedParameterGroups() error
```

seedParameterGroups grava os PGs da configuração se a tabela estiver vazia; PGs já configurados pela operadora são preservados.


### <a id="GroupParameter"></a>type GroupParameter

```go
type GroupParameter struct {
	ChangeTarget  string `json:"changeTarget"`
	ParameterName string `json:"parameterName"`
}
```

GroupParameter é um membro de um Parameter Group: o tipo de alvo e o nome do parâmetro.


### <a id="ImCDConfig"></a>type ImCDConfig

```go
type ImCDConfig struct {
	// Disabled desliga o ImCD: os dados de PM são aceitos e ignorados (sem
	// análise do PMon e sem sinal ImCD). A avaliação do artigo usa só DCD e
	// ICD ("ImCD is not applicable in the considered scenario").
	Disabled bool
	// Retention é quanto tempo uma mensagem de controle continua nas tabelas
	// "Recently changed" depois de vencido o seu controlTimespan, para que dados
	// de PM que cheguem com atraso ainda possam ser correlacionados com ela.
	// Uma decisão é correlacionada com uma degradação de KPI quando estava em
	// vigor no instante da degradação (timestamp <= t <= timestamp +
	// controlTimespan), como nas mensagens de referência ImCD6/ImCD8.
	Retention time.Duration
	// OccurrenceWindow limita por quanto tempo uma ocorrência de degradação de
	// KPI fica em RANKPIDegradationOccurences.
	OccurrenceWindow time.Duration
	// OccurrenceThreshold é o valor do contador de ocorrências que dispara ImCD9.
	OccurrenceThreshold int
	// MinDecisions é o número de mensagens de controle recentes sobre o mesmo
	// parâmetro ou PG (de pelo menos dois xApps diferentes) a partir do qual o
	// parâmetro conta como "alterado por muitas mensagens".
	MinDecisions int
	// NodeScoped restringe a correlação aos alvos do nó da RAN que enviou os
	// dados de PM: o próprio nó, ou o id do nó seguido de um separador (dados
	// de PM do nó "000-000-000" correlacionam com decisões sobre a célula
	// "000-000-000-000001"). Com false, toda decisão recente é considerada.
	NodeScoped bool
}
```

ImCDConfig ajusta a detecção de conflitos implícitos.


### <a id="KPIDefinition"></a>type KPIDefinition

```go
type KPIDefinition struct {
	// Attribute é o nome do atributo de PM em ImCD1 (ex. "AverageDLThroughputMbps").
	Attribute string `json:"attribute"`
	// KPI é o nome informado em ImCD6/ImCD9 (ex. "AverageDLThroughput"); se
	// vazio, vale Attribute.
	KPI string `json:"kpi"`
	// HigherIsBetter é true para KPIs do tipo vazão e false para KPIs do tipo
	// falha ou latência.
	HigherIsBetter bool `json:"higherIsBetter"`
}
```

KPIDefinition diz ao PMon como ler um atributo de PM.


#### <a id="DefaultKPIs"></a>func DefaultKPIs

```go
func DefaultKPIs() []KPIDefinition
```

DefaultKPIs são os KPIs do template de PM de referência (ImCD1), com os nomes de ImCD6/ImCD9, mais a satisfação média dos UEs por célula do cenário NORI.


### <a id="KPIDegradationMessage"></a>type KPIDegradationMessage

```go
type KPIDegradationMessage struct {
	ConflictingDecisions []ControlMessage `json:"conflictingDecisions"`
}
```

KPIDegradationMessage é o objeto "message" de ImCD6.


### <a id="KPIDegradationRecord"></a>type KPIDegradationRecord

```go
type KPIDegradationRecord struct {
	KPI                  string           `json:"KPI"`
	Timestamp            string           `json:"timestamp"`
	ConflictingDecisions []ControlMessage `json:"conflictingDecisions"`
}
```

KPIDegradationRecord é a visão por registro devolvida por ImCD8 (o mesmo conteúdo de [KPIDegradationStored](#KPIDegradationStored), com as decisões no primeiro nível).

	{"KPI": "AverageDLThroughput", "timestamp": "...", "conflictingDecisions": [...]}


### <a id="KPIDegradationStored"></a>type KPIDegradationStored

```go
type KPIDegradationStored struct {
	KPI       string                `json:"KPI"`
	Timestamp string                `json:"timestamp"`
	Message   KPIDegradationMessage `json:"message"`
}
```

KPIDegradationStored é o conteúdo gravado por ImCD6.

	{"KPI": "AverageDLThroughput", "timestamp": "...", "message": {"conflictingDecisions": [...]}}


#### <a id="KPIDegradationStored.record"></a>func KPIDegradationStored.record

```go
func (s KPIDegradationStored) record() KPIDegradationRecord
```

record converte o conteúdo gravado por ImCD6 na visão de ImCD8.


### <a id="MemoryDatabase"></a>type MemoryDatabase

```go
type MemoryDatabase struct {
	mu     sync.RWMutex
	tables map[string]map[string]json.RawMessage
}
```

MemoryDatabase é um [Database](#Database) local ao processo, usado nos testes e para rodar o CMF sem o banco da Near-RT RIC (controls.db.backend = "memory"). Os dados se perdem quando o processo termina.


#### <a id="NewMemoryDatabase"></a>func NewMemoryDatabase

```go
func NewMemoryDatabase() *MemoryDatabase
```

NewMemoryDatabase devolve um MemoryDatabase vazio.


#### <a id="MemoryDatabase.FetchAll"></a>func MemoryDatabase.FetchAll

```go
func (d *MemoryDatabase) FetchAll(table string) ([]Record, error)
```

FetchAll implementa [Database](#Database). Devolve cópias dos conteúdos.


#### <a id="MemoryDatabase.Remove"></a>func MemoryDatabase.Remove

```go
func (d *MemoryDatabase) Remove(table string, recordIDs ...string) error
```

Remove implementa [Database](#Database).


#### <a id="MemoryDatabase.Store"></a>func MemoryDatabase.Store

```go
func (d *MemoryDatabase) Store(table, recordID string, content json.RawMessage) error
```

Store implementa [Database](#Database). O conteúdo é copiado: o chamador pode reutilizar o buffer.


### <a id="Option"></a>type Option

```go
type Option func(*Framework)
```

Option personaliza um [Framework](#Framework) (padrão "functional options").


#### <a id="WithClock"></a>func WithClock

```go
func WithClock(now func() time.Time) Option
```

WithClock troca o relógio do sistema (usado nos testes).


#### <a id="WithIDGenerator"></a>func WithIDGenerator

```go
func WithIDGenerator(g func() string) Option
```

WithIDGenerator troca o gerador de identificadores de registro (testes).


#### <a id="WithSignalHandler"></a>func WithSignalHandler

```go
func WithSignalHandler(h func(ConflictSignal)) Option
```

WithSignalHandler registra uma função chamada a cada sinal de conflito (DCD5, ICD7, ImCD9), por exemplo para registrar em log.


#### <a id="WithTracer"></a>func WithTracer

```go
func WithTracer(t Tracer) Option
```

WithTracer registra uma função que recebe cada passo do fluxo de mensagens.


### <a id="PMAttribute"></a>type PMAttribute

```go
type PMAttribute struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}
```

PMAttribute é o valor de um contador ou KPI (sempre como texto).


### <a id="PMData"></a>type PMData

```go
type PMData struct {
	Source PMSource `json:"source"`
	Event  PMEvent  `json:"event"`
}
```

PMData são os dados de gerência de desempenho (PM) informados por um nó da RAN e consumidos pelo PMon (ImCD1).

	{"source": {"name": "CU-UP1", "id": "000-000-000"},
	 "event": {"id": "Perf00000001", "timestamp": "...", "type": "perfStream",
	           "data": {"attributes": [{"name": "AverageDLThroughputMbps", "value": "12"}]}}}


### <a id="PMEvent"></a>type PMEvent

```go
type PMEvent struct {
	ID        string      `json:"id"`
	Timestamp string      `json:"timestamp"`
	Type      string      `json:"type"`
	Data      PMEventData `json:"data"`
}
```

PMEvent é um relatório de PM.


### <a id="PMEventData"></a>type PMEventData

```go
type PMEventData struct {
	Attributes []PMAttribute `json:"attributes"`
}
```

PMEventData contém os atributos informados.


### <a id="PMSource"></a>type PMSource

```go
type PMSource struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}
```

PMSource identifica o nó da RAN que enviou os dados de PM.


### <a id="PMon"></a>type PMon

```go
type PMon struct {
	cfg  PMonConfig
	kpis map[string]KPIDefinition // atributo -> definição

	mu        sync.Mutex
	baselines map[string]*baseline // "<nó>\x00<atributo>" -> linha de base
}
```

PMon é o componente de monitoração de desempenho. É seguro para uso concorrente.


#### <a id="NewPMon"></a>func NewPMon

```go
func NewPMon(cfg PMonConfig) *PMon
```

NewPMon cria um PMon para os KPIs de cfg.


#### <a id="PMon.Analyse"></a>func PMon.Analyse

```go
func (p *PMon) Analyse(pm PMData, now time.Time) []Degradation
```

Analyse processa um relatório de PM (ImCD1) e devolve as degradações de KPI que ele contém. Atributos que não são KPIs configurados, ou cujo valor não é um número finito, são ignorados. O instante de cada degradação é o timestamp do relatório; se ele não puder ser lido, vale now.


#### <a id="PMon.baselineOf"></a>func PMon.baselineOf

```go
func (p *PMon) baselineOf(node, attribute string) *baseline
```

baselineOf devolve (criando se preciso) a linha de base de (nó, atributo); p.mu deve estar travado.


#### <a id="PMon.degraded"></a>func PMon.degraded

```go
func (p *PMon) degraded(def KPIDefinition, v, base float64) bool
```

degraded informa se v se afasta de base, no sentido pior do KPI, mais que o limiar relativo. Uma linha de base zero nunca indica degradação (o desvio relativo não é definido).


#### <a id="PMon.observe"></a>func PMon.observe

```go
func (p *PMon) observe(b *baseline, def KPIDefinition, v float64) (Degradation, bool)
```

observe incorpora a amostra v à linha de base b. Durante o aquecimento a linha de base é a média simples das amostras; depois, uma amostra degradada é devolvida (sem atualizar a linha de base) e as demais atualizam a EWMA.


### <a id="PMonConfig"></a>type PMonConfig

```go
type PMonConfig struct {
	KPIs []KPIDefinition
	// DegradationThreshold é o desvio relativo, no sentido pior, considerado
	// significativo; 0.1 = 10 %.
	DegradationThreshold float64
	// WarmupSamples é o número de amostras usadas para formar a linha de base
	// antes que qualquer degradação possa ser sinalizada.
	WarmupSamples int
	// EWMAAlpha é o peso de uma amostra nova (não degradada) na linha de base.
	EWMAAlpha float64
}
```

PMonConfig ajusta o detector de degradação.


### <a id="ParameterGroup"></a>type ParameterGroup

```go
type ParameterGroup struct {
	GroupName  string           `json:"groupName"`
	Parameters []GroupParameter `json:"parameters"`
}
```

ParameterGroup (PG) é um conjunto de parâmetros que influenciam a mesma área de operação da RAN; é o conteúdo de um registro de ParameterGroups (ICD3, ImCD5). Os grupos são configurados pela operadora (MNO).

	{"groupName": "CellAffectHandoverBoundary", "parameters": [{"changeTarget": "Cell", "parameterName": "TxPower"}]}


#### <a id="DefaultParameterGroups"></a>func DefaultParameterGroups

```go
func DefaultParameterGroups() []ParameterGroup
```

DefaultParameterGroups são os Parameter Groups do template de referência (ICD3), com o grupo da fronteira de handover estendido com os parâmetros do MRO usados na avaliação do artigo (histerese e time-to-trigger do handover, que junto com o CIO escrito pelo MLB definem a fronteira de handover).


#### <a id="ParameterGroup.Contains"></a>func ParameterGroup.Contains

```go
func (g ParameterGroup) Contains(kind, name string) bool
```

Contains informa se o grupo inclui o parâmetro name para o tipo de alvo kind. A comparação do tipo de alvo ignora maiúsculas e minúsculas.


### <a id="ParameterGroupChanges"></a>type ParameterGroupChanges

```go
type ParameterGroupChanges struct {
	GroupName string           `json:"groupName"`
	Messages  []ControlMessage `json:"messages"`
}
```

ParameterGroupChanges é a visão por grupo devolvida pelo passo ICD6.

	{"groupName": "CellAffectHandoverBoundary", "messages": [{...}, {...}]}


### <a id="Record"></a>type Record

```go
type Record struct {
	RecordID string          `json:"recordId"`
	Content  json.RawMessage `json:"content"`
}
```

Record é um registro de uma tabela: o identificador e o conteúdo JSON.


#### <a id="groupView"></a>func groupView

```go
func groupView(changes []groupChange, groups []ParameterGroup) []Record
```

groupView converte as alterações achatadas em registros de ICD6 ({"groupName": ..., "messages": \[...]}): um registro por grupo, na ordem das definições de PG (grupos desconhecidos vêm depois, em ordem alfabética), com as mensagens da mais nova para a mais antiga.


### <a id="StoreRequest"></a>type StoreRequest

```go
type StoreRequest struct {
	Command  string          `json:"command"`
	Table    string          `json:"table"`
	RecordID string          `json:"recordId,omitempty"`
	Content  json.RawMessage `json:"content"`
}
```

StoreRequest é uma escrita no banco da Near-RT RIC (DCD2, ICD4, ImCD6).

	{"command": "Store", "table": "RecentlyChangedParameters", "recordId": "1", "content": {...}}


### <a id="TableData"></a>type TableData

```go
type TableData struct {
	Table     string   `json:"table"`
	Timestamp string   `json:"timestamp"`
	Records   []Record `json:"records"`
}
```

TableData é a resposta a um FetchAll (DCD4, ICD3, ICD6, ImCD3, ImCD5, ImCD8).

	{"table": "...", "timestamp": "...", "records": [{"recordId": "0", "content": {...}}]}


### <a id="Tracer"></a>type Tracer

```go
type Tracer func(step string, message interface{})
```

Tracer recebe cada passo do fluxo de mensagens do CMF: o rótulo do passo (por exemplo "DCD2") e a mensagem trocada naquele passo.


### <a id="Verdict"></a>type Verdict

```go
type Verdict struct {
	Allowed   bool             `json:"allowed"`             // a decisão pode ir para a RAN?
	Reason    string           `json:"reason,omitempty"`    // motivo do bloqueio
	RecordID  string           `json:"recordId,omitempty"`  // id da decisão no banco
	Conflicts []ConflictSignal `json:"conflicts,omitempty"` // conflitos detectados
}
```

Verdict é a decisão do CR Agent sobre uma mensagem de controle; é também a resposta JSON de /ric/v1/cmf/evaluate.


### <a id="baseline"></a>type baseline

```go
type baseline struct {
	samples int     // amostras já incorporadas
	value   float64 // média (durante o aquecimento) ou EWMA
}
```

baseline é a linha de base de um par (nó, atributo).


### <a id="groupChange"></a>type groupChange

```go
type groupChange struct {
	recordID string
	group    string
	msg      ControlMessage
	at       time.Time
}
```

groupChange é uma entrada de RecentlyChangedParameterGroups, achatada: uma por grupo em que a mensagem foi anotada.


### <a id="occurrence"></a>type occurrence

```go
type occurrence struct {
	id string
	v  KPIDegradationRecord
	at time.Time
}
```

occurrence é um registro de RANKPIDegradationOccurences decodificado.


#### <a id="matchingOccurrences"></a>func matchingOccurrences

```go
func matchingOccurrences(occs []occurrence, kpi, sig string) []occurrence
```

matchingOccurrences é o contador do ImCD: as ocorrências do mesmo KPI correlacionadas com as mesmas decisões de xApp (mesma assinatura).


### <a id="storedDecision"></a>type storedDecision

```go
type storedDecision struct {
	recordID string
	msg      ControlMessage
	at       time.Time // instante da decisão (timestamp da mensagem)
}
```

storedDecision é um registro de RecentlyChangedParameters já decodificado.


#### <a id="indirectConflicts"></a>func indirectConflicts

```go
func indirectConflicts(changes []groupChange, group, recordID string, msg ControlMessage, now time.Time) []storedDecision
```

indirectConflicts seleciona, entre as alterações recentes do grupo group, as decisões em vigor de outros xApps sobre o mesmo alvo e outro parâmetro.


---
Arquivos: `cdagent.go`, `cragent.go`, `database.go`, `doc.go`, `framework.go`, `messages.go`, `pmon.go`
