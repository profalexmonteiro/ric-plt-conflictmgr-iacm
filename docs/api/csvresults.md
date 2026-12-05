# Pacote csvresults

`import "conflict-manager/csvresults"` — diretório `ric-plt-conflictmgr/csvresults`

**Sumário:** [Visão geral](#visao-geral) · [PyFloat](#PyFloat) · [ScenarioNames](#ScenarioNames) · [checkID](#checkID) · [ctimeStamp](#ctimeStamp) · [finite](#finite) · [isNaNOrInf](#isNaNOrInf) · [jainIndex](#jainIndex) · [meanOf](#meanOf) · [numpyMean](#numpyMean) · [pairwiseSum](#pairwiseSum) · [sampleSatisfaction](#sampleSatisfaction) · [validName](#validName) · [validateCells](#validateCells) · [CellSample](#CellSample) · [Config](#Config) · [Event](#Event) · [ID](#ID) · [Option](#Option) · [Recorder](#Recorder) · [RunInfo](#RunInfo) · [Sample](#Sample) · [csvFile](#csvFile) · [lastHandover](#lastHandover) · [params](#params) · [parsedSample](#parsedSample) · [preparedEvent](#preparedEvent)

## <a id="visao-geral"></a>Visão geral

Package csvresults grava os arquivos CSV de resultados da avaliação do CMF de Adamczyk & Kliks, exatamente no layout do diretório "simulation\_results" do repositório suplementar ([https://github.com/czezy/O-RAN\_CMF\_CM2023](https://github.com/czezy/O-RAN_CMF_CM2023)):

	<diretório>/<cenário>/<tipo>_<Wed_Aug_3_16-34-11_2022>_<usuáriosPorBS>_<tag>.csv

	avail   time,availability                                disponibilidade média das BSs (carga = 1 - avail)
	satis   time,satisfaction                                satisfação média dos usuários
	lb      time,lb ratio                                    índice de Jain das cargas das BSs
	cb      time,user,x pos,y pos                            bloqueios de chamada
	rlf     time,current bs,user,conn_sinr,x pos,y pos       falhas de enlace de rádio
	ho      time,previous bs,current bs,user,conn_sinr,x pos,y pos   handovers
	pp      time,current bs,user,conn_sinr,x pos,y pos,ho pp time    handovers ping-pong
	bs-<id> time,current bs,availability,cio,hyst,ttt        disponibilidade e parâmetros por BS

As linhas terminam em "\\r\\n" (csv.writer do Python) e os números reais são strings de repr() do Python ([PyFloat](#PyFloat)). Cenário e tag são "no\_CM"/"MROMLB" (CM desabilitado), "prio\_MRO"/"prioMRO" e "prio\_MLB"/"prioMLB" (CR Agent priorizando MRO ou MLB); ver [ScenarioNames](#ScenarioNames).

O componente CM não enxerga os usuários, então a RAN (o cenário ns-3 ou um coletor de KPIs) informa por REST os eventos de handover, RLF e bloqueio de chamada e as amostras de disponibilidade por BS e de satisfação dos usuários. O próprio CM fornece o que ele sabe: os valores de cio / hyst / ttt em vigor (as últimas decisões que ele permitiu), os handovers ping-pong (deduzidos dos handovers pela regra do artigo: volta à BS anterior em até 10 s), a disponibilidade da rede (média do numpy) e a lb ratio.

Uso típico: [New](#New) cria os arquivos da primeira execução, [Recorder.Start](#Recorder.Start) inicia a amostragem por timer, [Recorder.RecordEvents](#Recorder.RecordEvents) e [Recorder.RecordSample](#Recorder.RecordSample) recebem os dados, [Recorder.Restart](#Recorder.Restart) abre uma nova execução e [Recorder.Close](#Recorder.Close) fecha tudo.


## <a id="valores-1"></a>Constantes

<a id="SamplingTimer"></a><a id="SamplingReport"></a>

```go
const (
	// SamplingTimer: o CM consulta os valores a cada SampleInterval, como o
	// simulador de referência ("os indicadores de desempenho da rede eram lidos
	// a cada segundo"); as linhas recebem os tempos 0.0, 1.0, 2.0 ... segundos
	// desde o início da execução e trazem os últimos valores informados.
	SamplingTimer = "timer"
	// SamplingReport: uma linha por amostra informada, com o tempo da amostra.
	// É o modo do experimento com o ns-3, que informa o tempo de simulação.
	SamplingReport = "report"
)
```

Modos de amostragem.

<a id="EventHandover"></a><a id="EventRLF"></a><a id="EventCallBlockade"></a>

```go
const (
	EventHandover     = "handover"
	EventRLF          = "rlf"
	EventCallBlockade = "callBlockade"
)
```

Tipos de evento.

<a id="ParamCIO"></a><a id="ParamHyst"></a><a id="ParamTTT"></a>

```go
const (
	ParamCIO  = "HOMeasurementOffset"
	ParamHyst = "HOHysteresis"
	ParamTTT  = "HOTimeToTrigger"
)
```

Nomes dos parâmetros das colunas dos arquivos bs-\<id> (campo targetParameter das mensagens de controle do CMF).

<a id="maxCells"></a><a id="maxUsers"></a>

```go
const (
	maxCells = 1024    // BSs (e arquivos bs-<id>) por execução
	maxUsers = 1 << 17 // usuários acompanhados para detectar ping-pong
)
```

Limites de memória contra entrada abusiva.

<a id="bsHeader"></a>

```go
const bsHeader = "time,current bs,availability,cio,hyst,ttt"
```

bsHeader é o cabeçalho dos arquivos bs-\<id>.


## <a id="valores-2"></a>Variáveis

<a id="ErrInvalid"></a>

```go
var ErrInvalid = errors.New("invalid results input")
```

ErrInvalid marca entrada inválida (a API REST responde HTTP 400).

<a id="errClosed"></a>

```go
var errClosed = errors.New("results: recorder closed")
```

errClosed é devolvido depois de Close ou de uma falha irrecuperável.

<a id="headers"></a>

```go
var headers = map[string]string{
	"avail": "time,availability",
	"cb":    "time,user,x pos,y pos",
	"ho":    "time,previous bs,current bs,user,conn_sinr,x pos,y pos",
	"lb":    "time,lb ratio",
	"pp":    "time,current bs,user,conn_sinr,x pos,y pos,ho pp time",
	"rlf":   "time,current bs,user,conn_sinr,x pos,y pos",
	"satis": "time,satisfaction",
}
```

Cabeçalhos dos arquivos, idênticos aos do repositório de referência.

<a id="namePattern"></a>

```go
var namePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
```

namePattern restringe nomes de cenário, tag e ids: só caracteres seguros em nomes de arquivo, o que impede path traversal ("../").

<a id="networkKinds"></a>

```go
var networkKinds = []string{"avail", "ho", "pp", "rlf", "cb", "lb", "satis"}
```

networkKinds são os arquivos de rede, na ordem de criação da referência.


## <a id="funcoes"></a>Funções


### <a id="PyFloat"></a>func PyFloat

```go
func PyFloat(v float64) string
```

PyFloat formata v como o repr(float) do Python: o menor número de dígitos que reconstrói o valor exato; notação fixa para 1e-4 \<= |v| \< 1e16, com ".0" para valores inteiros; notação científica ("1e-05", "1.5e+16") fora dessa faixa; e "nan", "inf", "-inf".


### <a id="ScenarioNames"></a>func ScenarioNames

```go
func ScenarioNames(mode string, priority, xapps []string) (scenario, tag string)
```

ScenarioNames devolve o diretório de cenário e a tag de arquivo do repositório de referência para um modo do CR Agent ("disabled", "none", "priority") e a sua lista de prioridade: "no\_CM"/\<xApps concatenados> sem resolução de conflitos e "prio\_\<primeiro>"/"prio\<primeiro>" com priorização.


### <a id="checkID"></a>func checkID

```go
func checkID(name string, id ID) error
```

checkID valida um id que vai compor uma linha ou um nome de arquivo.


### <a id="ctimeStamp"></a>func ctimeStamp

```go
func ctimeStamp(t time.Time) string
```

ctimeStamp é o carimbo de tempo da referência: "\_".join(time.ctime().split()) com ':' trocado por '-', por exemplo Wed\_Aug\_3\_16-34-11\_2022.


### <a id="finite"></a>func finite

```go
func finite(name string, v *float64) (float64, error)
```

finite exige que o campo opcional v esteja presente e seja um número finito.


### <a id="isNaNOrInf"></a>func isNaNOrInf

```go
func isNaNOrInf(v float64) bool
```

isNaNOrInf informa se v não é um número finito.


### <a id="jainIndex"></a>func jainIndex

```go
func jainIndex(loads []float64) float64
```

jainIndex é a "lb ratio" dos resultados de referência: o índice de justiça de Jain, (soma x)^2 / (n \* soma x^2), das cargas das BSs (carga = 1 - disponibilidade), com somas simples da esquerda para a direita. Vale 1 quando todas as cargas são iguais e cai quando a carga se concentra em poucas BSs. Com todas as cargas zero o resultado é nan (0/0), como nos arquivos.


### <a id="meanOf"></a>func meanOf

```go
func meanOf(v []float64) float64
```

meanOf é a média simples da esquerda para a direita; nan para lista vazia.


### <a id="numpyMean"></a>func numpyMean

```go
func numpyMean(a []float64) float64
```

numpyMean é o numpy.mean de um vetor float64: a soma por pares do numpy (8 acumuladores, blocos de 128) dividida pelo número de elementos. É assim que os arquivos "avail" de referência fazem a média da disponibilidade das BSs. A ordem das somas importa: com outra ordem o último dígito pode mudar.


### <a id="pairwiseSum"></a>func pairwiseSum

```go
func pairwiseSum(a []float64) float64
```

pairwiseSum reproduz o pairwise\_sum do numpy (numpy/core/src/umath/loops\_utils.h):

  - menos de 8 elementos: soma simples, partindo de -0.0;
  - até 128: 8 somas parciais intercaladas, combinadas em árvore;
  - acima: divide ao meio (em múltiplo de 8) e soma as duas metades.


### <a id="sampleSatisfaction"></a>func sampleSatisfaction

```go
func sampleSatisfaction(s Sample) (float64, error)
```

sampleSatisfaction devolve a satisfação média da amostra: o valor informado ou a média dos valores por usuário; nan quando não há usuários.


### <a id="validName"></a>func validName

```go
func validName(s string) bool
```

validName informa se s pode compor um nome de arquivo.


### <a id="validateCells"></a>func validateCells

```go
func validateCells(cells []string) error
```

validateCells confere quantidade, formato e unicidade dos ids de célula.


## <a id="tipos"></a>Tipos


### <a id="CellSample"></a>type CellSample

```go
type CellSample struct {
	ID           ID       `json:"id"`
	Availability *float64 `json:"availability"`
}
```

CellSample é a disponibilidade (PRBs livres / todos os PRBs) de uma BS.


### <a id="Config"></a>type Config

```go
type Config struct {
	// Directory contém os diretórios de cenário ("results").
	Directory string
	// Scenario é o diretório do cenário e Tag o sufixo dos arquivos, por
	// exemplo "prio_MRO" e "prioMRO".
	Scenario string
	Tag      string
	// UsersPerBS é o número que aparece nos nomes de arquivo (20 nas
	// execuções de referência).
	UsersPerBS int
	// Cells são os ids das BSs, na ordem usada para os KPIs da rede; um
	// arquivo bs-<id> para cada. Vazio: as células são aprendidas das amostras.
	Cells []string
	// Sampling é SamplingTimer ou SamplingReport.
	Sampling       string
	SampleInterval time.Duration
	// PingPongPeriod: um handover de volta à BS anterior dentro deste período
	// é um ping-pong (10 s na simulação de referência).
	PingPongPeriod time.Duration
	// InitialCIO [dB], InitialHyst [dB] e InitialTTT [s] valem para toda BS
	// antes de qualquer decisão (0.0, 1.0 e 0.08 em todos os arquivos bs de
	// referência).
	InitialCIO, InitialHyst, InitialTTT float64
}
```

Config configura o [Recorder](#Recorder).


#### <a id="DefaultConfig"></a>func DefaultConfig

```go
func DefaultConfig() Config
```

DefaultConfig reproduz a simulação de referência: 19 BSs com ids 1..19, 20 usuários por BS, leitura a cada segundo e período de ping-pong de 10 s.


#### <a id="Config.validate"></a>func Config.validate

```go
func (c *Config) validate() error
```

validate confere a configuração antes de qualquer arquivo ser criado.


### <a id="Event"></a>type Event

```go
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
```

Event é um evento da RAN informado ao CM.


### <a id="ID"></a>type ID

```go
type ID string
```

ID é o identificador de um usuário ou BS: aceita um inteiro ou uma string JSON e é gravado como veio.


#### <a id="ID.UnmarshalJSON"></a>func ID.UnmarshalJSON

```go
func (id *ID) UnmarshalJSON(b []byte) error
```

UnmarshalJSON aceita 12 ou "12". Números não inteiros são recusados.


### <a id="Option"></a>type Option

```go
type Option func(*Recorder)
```

Option configura um [Recorder](#Recorder).


#### <a id="WithClock"></a>func WithClock

```go
func WithClock(now func() time.Time) Option
```

WithClock substitui time.Now (usado nos testes).


### <a id="Recorder"></a>type Recorder

```go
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
	closed  bool
	stop    chan struct{} // fechado para parar o timer
	stopped chan struct{} // fechado quando a goroutine do timer termina
}
```

Recorder grava os arquivos de resultados de uma execução. É seguro para uso concorrente: todo o estado mutável é protegido por mu.


#### <a id="New"></a>func New

```go
func New(cfg Config, opts ...Option) (*Recorder, error)
```

New cria o diretório do cenário e os arquivos da primeira execução. Chame [Recorder.Start](#Recorder.Start) para iniciar a amostragem por timer e [Recorder.Close](#Recorder.Close) no fim.


#### <a id="Recorder.Close"></a>func Recorder.Close

```go
func (r *Recorder) Close() error
```

Close para a amostragem e fecha os arquivos. Chamadas repetidas não fazem nada.


#### <a id="Recorder.Info"></a>func Recorder.Info

```go
func (r *Recorder) Info() RunInfo
```

Info descreve a execução corrente.


#### <a id="Recorder.ObserveDecision"></a>func Recorder.ObserveDecision

```go
func (r *Recorder) ObserveDecision(cell, parameter, value string)
```

ObserveDecision registra uma decisão que entrou em vigor: uma decisão sobre uma célula em HOMeasurementOffset (cio), HOHysteresis (hyst) ou HOTimeToTrigger (ttt). Outros parâmetros e valores não numéricos são ignorados. O valor vale, como uma configuração da RAN, até a próxima decisão.


#### <a id="Recorder.Poll"></a>func Recorder.Poll

```go
func (r *Recorder) Poll() error
```

Poll grava uma amostra do timer (tempo = leituras \* SampleInterval). Start a chama em 0 s e depois a cada SampleInterval; é exportada para os testes.


#### <a id="Recorder.RecordEvents"></a>func Recorder.RecordEvents

```go
func (r *Recorder) RecordEvents(events []Event) error
```

RecordEvents grava as linhas de handover (e do ping-pong deduzido), RLF e bloqueio de chamada. O lote inteiro é validado antes: se um evento for inválido, nada é gravado.


#### <a id="Recorder.RecordSample"></a>func Recorder.RecordSample

```go
func (r *Recorder) RecordSample(s Sample) error
```

RecordSample guarda a disponibilidade por BS e a satisfação informadas. No modo report também grava as linhas avail, lb, satis e bs-\<id> daquele instante; no modo timer a próxima leitura as grava.


#### <a id="Recorder.Restart"></a>func Recorder.Restart

```go
func (r *Recorder) Restart(onError func(error)) (RunInfo, error)
```

Restart fecha os arquivos atuais e abre uma nova execução (novos nomes de arquivo, tempo de volta a 0). Os cio / hyst / ttt em vigor são mantidos: são configuração da RAN, não dados da execução. Como os nomes têm resolução de segundos, um reinício no mesmo segundo da execução atual é recusado (ErrInvalid) em vez de colidir com os arquivos existentes.


#### <a id="Recorder.Start"></a>func Recorder.Start

```go
func (r *Recorder) Start(onError func(error))
```

Start inicia a amostragem por timer (nada faz no modo report ou se já estiver rodando). onError recebe os erros de escrita das leituras em segundo plano. A goroutine termina em [Recorder.Close](#Recorder.Close) ou [Recorder.Restart](#Recorder.Restart).


#### <a id="Recorder.addCell"></a>func Recorder.addCell

```go
func (r *Recorder) addCell(id string) error
```

addCell passa a acompanhar uma BS e cria o seu arquivo bs-\<id>.


#### <a id="Recorder.applySample"></a>func Recorder.applySample

```go
func (r *Recorder) applySample(s Sample, parsed parsedSample) error
```

applySample incorpora a amostra ao estado; r.mu deve estar travado. Com células configuradas, uma célula desconhecida é erro; sem elas, as células são aprendidas na ordem em que aparecem nas amostras.


#### <a id="Recorder.closeFiles"></a>func Recorder.closeFiles

```go
func (r *Recorder) closeFiles() error
```

closeFiles descarrega e fecha todos os arquivos; devolve o primeiro erro.


#### <a id="Recorder.elapsed"></a>func Recorder.elapsed

```go
func (r *Recorder) elapsed() float64
```

elapsed devolve os segundos desde o início da execução no relógio do CM.


#### <a id="Recorder.flush"></a>func Recorder.flush

```go
func (r *Recorder) flush() error
```

flush descarrega os buffers de todos os arquivos; devolve o primeiro erro.


#### <a id="Recorder.handover"></a>func Recorder.handover

```go
func (r *Recorder) handover(t float64, p preparedEvent) error
```

handover grava a linha ho e, quando o usuário volta à BS de onde saiu dentro de PingPongPeriod, a linha pp (atribuída à BS de volta, com o tempo entre os dois handovers). A tabela de últimos handovers é limitada a maxUsers.


#### <a id="Recorder.isPingPong"></a>func Recorder.isPingPong

```go
func (r *Recorder) isPingPong(last lastHandover, from, to string, t float64) bool
```

isPingPong aplica a regra do artigo: o handover from->to desfaz o anterior (to->from) dentro de PingPongPeriod.


#### <a id="Recorder.open"></a>func Recorder.open

```go
func (r *Recorder) open(kind, header string) error
```

open cria o arquivo de um tipo e grava o cabeçalho.


#### <a id="Recorder.openRun"></a>func Recorder.openRun

```go
func (r *Recorder) openRun() error
```

openRun zera o estado da execução e abre um novo conjunto de arquivos; r.mu deve estar travado. Em caso de erro, fecha o que já tinha aberto.


#### <a id="Recorder.paramsOf"></a>func Recorder.paramsOf

```go
func (r *Recorder) paramsOf(cell string) *params
```

paramsOf devolve (criando com os valores iniciais) os parâmetros em vigor de uma BS; r.mu deve estar travado.


#### <a id="Recorder.pollLoop"></a>func Recorder.pollLoop

```go
func (r *Recorder) pollLoop(stop <-chan struct{}, stopped chan<- struct{}, onError func(error))
```

pollLoop lê imediatamente (tempo 0) e depois a cada SampleInterval, até stop ser fechado; fecha stopped ao sair.


#### <a id="Recorder.pruneHandovers"></a>func Recorder.pruneHandovers

```go
func (r *Recorder) pruneHandovers(now float64)
```

pruneHandovers esquece os handovers mais antigos que PingPongPeriod: eles não podem mais gerar ping-pong.


#### <a id="Recorder.resetRunState"></a>func Recorder.resetRunState

```go
func (r *Recorder) resetRunState()
```

resetRunState zera o que pertence a uma execução. Os parâmetros em vigor (r.params) não são zerados: são configuração da RAN, não dados da execução.


#### <a id="Recorder.row"></a>func Recorder.row

```go
func (r *Recorder) row(kind string, fields ...string) error
```

row grava uma linha de dados no arquivo do tipo kind e a conta em RunInfo.Rows.


#### <a id="Recorder.stopTimer"></a>func Recorder.stopTimer

```go
func (r *Recorder) stopTimer()
```

stopTimer para a goroutine do timer, se houver, e espera ela terminar.


#### <a id="Recorder.stopTimerIfRunning"></a>func Recorder.stopTimerIfRunning

```go
func (r *Recorder) stopTimerIfRunning() bool
```

stopTimerIfRunning para o timer e informa se ele estava rodando.


#### <a id="Recorder.write"></a>func Recorder.write

```go
func (r *Recorder) write(cf *csvFile, fields ...string) error
```

write grava uma linha no formato do csv.writer do Python: campos separados por "," e terminados em "\\r\\n". Os campos nunca precisam de aspas (ids validados e números).


#### <a id="Recorder.writeEvent"></a>func Recorder.writeEvent

```go
func (r *Recorder) writeEvent(p preparedEvent) error
```

writeEvent grava a linha de um evento; r.mu deve estar travado.


#### <a id="Recorder.writeSample"></a>func Recorder.writeSample

```go
func (r *Recorder) writeSample(t float64) error
```

writeSample grava as linhas avail, lb, satis e bs-\<id> do instante t; r.mu deve estar travado.


### <a id="RunInfo"></a>type RunInfo

```go
type RunInfo struct {
	Directory string    `json:"directory"`
	Scenario  string    `json:"scenario"`
	Started   time.Time `json:"started"`
	Sampling  string    `json:"sampling"`
	Files     []string  `json:"files"`
	Rows      int64     `json:"rows"`
}
```

RunInfo descreve o conjunto de arquivos da execução corrente.


### <a id="Sample"></a>type Sample

```go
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
```

Sample é um relatório periódico de KPIs.


### <a id="csvFile"></a>type csvFile

```go
type csvFile struct {
	path string
	f    *os.File
	w    *bufio.Writer
}
```

csvFile é um arquivo de resultados aberto, com escrita bufferizada.


### <a id="lastHandover"></a>type lastHandover

```go
type lastHandover struct {
	t        float64
	from, to string
}
```

lastHandover é o último handover de um usuário, para detectar o ping-pong.


### <a id="params"></a>type params

```go
type params struct{ cio, hyst, ttt float64 }
```

params são os parâmetros de handover em vigor numa BS.


### <a id="parsedSample"></a>type parsedSample

```go
type parsedSample struct {
	avail map[string]float64 // id da BS -> disponibilidade
	satis float64            // satisfação média (nan sem usuários)
}
```

parsedSample é uma amostra validada.


#### <a id="parseSample"></a>func parseSample

```go
func parseSample(s Sample) (parsedSample, error)
```

parseSample valida a amostra sem tocar no estado do gravador: disponibilidade finita em \[0, 1] e satisfação finita.


### <a id="preparedEvent"></a>type preparedEvent

```go
type preparedEvent struct {
	e             Event
	t, sinr, x, y float64
}
```

preparedEvent é um evento já validado, com os números extraídos.


#### <a id="prepare"></a>func prepare

```go
func prepare(e Event) (preparedEvent, error)
```

prepare valida um evento conforme o seu tipo: todos precisam de usuário e posição; handover precisa das duas BSs e da SINR; RLF, da BS atual e da SINR.


---
Arquivos: `config.go`, `doc.go`, `events.go`, `format.go`, `recorder.go`, `samples.go`
