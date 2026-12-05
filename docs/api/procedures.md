# Pacote procedures

`import "conflict-manager/procedures"` — diretório `ric-plt-conflictmgr/procedures`

**Sumário:** [Visão geral](#visao-geral) · [badRequest](#badRequest) · [decode](#decode) · [decodeLimit](#decodeLimit) · [isJSONArray](#isJSONArray) · [parseEvents](#parseEvents) · [parseParameterGroups](#parseParameterGroups) · [writeJSON](#writeJSON) · [API](#API) · [E2GuidanceRequest](#E2GuidanceRequest) · [E2GuidanceResponse](#E2GuidanceResponse) · [Logger](#Logger) · [RouteRegistrar](#RouteRegistrar) · [errorBody](#errorBody) · [evaluateRequest](#evaluateRequest)

## <a id="visao-geral"></a>Visão geral

Package procedures expõe a API REST do Conflict Manager (componente CM da Near-RT RIC). As rotas são registradas no servidor HTTP do xapp-frame (porta 8080, Service service-ricplt-conflictmgr-http.ricplt):

	POST /ric/v1/cmf/control          mensagem de controle no formato do CMF (DCD1/ICD1)
	POST /ric/v1/cmf/evaluate         idem, aceitando também o pedido legado
	                                  {source, cellId, parameterId, value} dos xApps NORI
	POST /ric/v1/cmf/pmdata           dados de PM enviados pelos nós da RAN (ImCD1)
	GET  /ric/v1/cmf/parametergroups  definições de Parameter Group (formato ICD3)
	PUT  /ric/v1/cmf/parametergroups  substitui as definições (lista de grupos ou tabela ICD3)
	GET  /ric/v1/cmf/conflicts        sinais de conflito recentes (DCD5 / ICD7 / ImCD9)
	GET  /ric/v1/cmf/tables/<tabela>  visão FetchAll de uma tabela do CMF
	POST /ric/v1/conflictmgr/e2guidance  requisição de E2 guidance da Fase 1 (e2guidance.go)

Arquivos CSV de resultados (results.go), quando habilitados:

	GET  /ric/v1/cmf/results          execução atual: diretório, arquivos, linhas
	POST /ric/v1/cmf/results/events   eventos de handover / RLF / bloqueio de chamada
	POST /ric/v1/cmf/results/samples  disponibilidade por BS e satisfação dos usuários
	POST /ric/v1/cmf/results/restart  fecha os arquivos e inicia uma nova execução

O fluxo de controle do artigo é "toda mensagem de controle da RAN passa pelo componente CM, que a deixa entrar em vigor ou a bloqueia": a resposta de /control e /evaluate é o veredito do CR Agent ({"allowed": ...}).

Toda requisição tem o corpo limitado (http.MaxBytesReader) e é validada; entrada inválida gera HTTP 400 e erros internos geram HTTP 500 sem detalhes (o detalhe vai para o log).


## <a id="valores-1"></a>Constantes

<a id="maxResultsBodyBytes"></a><a id="maxEventsPerRequest"></a>

```go
const (
	maxResultsBodyBytes = 4 << 20 // 4 MiB: um lote grande de eventos
	maxEventsPerRequest = 20000
)
```

<a id="maxBodyBytes"></a>

```go
const maxBodyBytes = 64 << 10
```

maxBodyBytes limita o corpo de cada requisição (64 KiB).

<a id="maxGuidanceParams"></a>

```go
const maxGuidanceParams = 64
```

maxGuidanceParams limita os parâmetros de uma requisição.


## <a id="valores-2"></a>Variáveis

<a id="errBadRequest"></a>

```go
var errBadRequest = errors.New("bad request")
```

errBadRequest marca erros de decodificação da requisição (HTTP 400).

<a id="legacyParameterNames"></a>

```go
var legacyParameterNames = map[int64]string{
	1: "HOMeasurementOffset",
	2: "HOHysteresis",
	3: "HOTimeToTrigger",
}
```

legacyParameterNames converte os ids de parâmetro da RAN usados pelos xApps NORI (convenção de RicControlCallback() em nori-cmf.cc) em nomes do CMF.


## <a id="funcoes"></a>Funções


### <a id="badRequest"></a>func badRequest

```go
func badRequest(err error) error
```

badRequest embrulha um erro de decodificação como errBadRequest.


### <a id="decode"></a>func decode

```go
func decode(w http.ResponseWriter, r *http.Request, v interface{}) error
```

decode lê um único valor JSON do corpo, limitado a maxBodyBytes.


### <a id="decodeLimit"></a>func decodeLimit

```go
func decodeLimit(w http.ResponseWriter, r *http.Request, v interface{}, limit int64) error
```

decodeLimit lê um único valor JSON do corpo, limitado a limit bytes; dados depois do valor são erro.


### <a id="isJSONArray"></a>func isJSONArray

```go
func isJSONArray(raw json.RawMessage) bool
```

isJSONArray informa se o JSON bruto começa com "\[".


### <a id="parseEvents"></a>func parseEvents

```go
func parseEvents(raw json.RawMessage) ([]csvresults.Event, error)
```

parseEvents aceita três formas de corpo: uma lista de eventos, {"events": \[...]} ou um único evento. Lotes acima de maxEventsPerRequest são recusados.


### <a id="parseParameterGroups"></a>func parseParameterGroups

```go
func parseParameterGroups(raw json.RawMessage) ([]cmf.ParameterGroup, error)
```

parseParameterGroups aceita uma lista de grupos (\[{"groupName": ...}]) ou a tabela no formato de ICD3 ({"records": \[{"content": {...}}]}).


### <a id="writeJSON"></a>func writeJSON

```go
func writeJSON(w http.ResponseWriter, code int, v interface{})
```

writeJSON responde com o código HTTP e v codificado em JSON.


## <a id="tipos"></a>Tipos


### <a id="API"></a>type API

```go
type API struct {
	FW  *cmf.Framework
	Log Logger
	// GuidanceTimespanMs é o controlTimespan das requisições de E2 guidance da
	// Fase 1 (controls.stateDuration).
	GuidanceTimespanMs int64
	// Results, quando não é nil, grava os arquivos CSV de resultados: as
	// decisões permitidas aqui formam as colunas cio / hyst / ttt.
	Results *csvresults.Recorder
}
```

API atende a interface REST.


#### <a id="API.E2Guidance"></a>func API.E2Guidance

```go
func (a *API) E2Guidance(req E2GuidanceRequest) (E2GuidanceResponse, error)
```

E2Guidance avalia uma requisição da Fase 1: cada parâmetro de ParamList é submetido ao CMF como uma mensagem de controle, e os que forem bloqueados ou tiverem conflito entram em ConflictingRanParamList.


#### <a id="API.Register"></a>func API.Register

```go
func (a *API) Register(r RouteRegistrar)
```

Register instala todas as rotas. As rotas de resultados só existem quando Results não é nil.


#### <a id="API.fail"></a>func API.fail

```go
func (a *API) fail(w http.ResponseWriter, err error)
```

fail responde a um erro: 400 com a mensagem para entrada inválida, 500 com "internal error" (e o detalhe no log) para os demais.


#### <a id="API.guidanceMessage"></a>func API.guidanceMessage

```go
func (a *API) guidanceMessage(req E2GuidanceRequest) (cmf.ControlMessage, error)
```

guidanceMessage monta a mensagem de controle comum a todos os parâmetros da requisição: origem, comando, timespan e alvo (UE ou célula).


#### <a id="API.handleConflicts"></a>func API.handleConflicts

```go
func (a *API) handleConflicts(w http.ResponseWriter, r *http.Request)
```

handleConflicts devolve os sinais de conflito recentes (\[] se não houver).


#### <a id="API.handleControl"></a>func API.handleControl

```go
func (a *API) handleControl(w http.ResponseWriter, r *http.Request)
```

handleControl atende /control e /evaluate: avalia a decisão no CMF e responde com o veredito. Uma decisão permitida sobre uma célula atualiza os parâmetros em vigor dos CSVs de resultados.


#### <a id="API.handleE2Guidance"></a>func API.handleE2Guidance

```go
func (a *API) handleE2Guidance(w http.ResponseWriter, r *http.Request)
```

handleE2Guidance decodifica a requisição e responde com a avaliação.


#### <a id="API.handleGetGroups"></a>func API.handleGetGroups

```go
func (a *API) handleGetGroups(w http.ResponseWriter, r *http.Request)
```

handleGetGroups devolve a tabela ParameterGroups.


#### <a id="API.handlePMData"></a>func API.handlePMData

```go
func (a *API) handlePMData(w http.ResponseWriter, r *http.Request)
```

handlePMData atende /pmdata e responde {"conflicts": \[ImCD9...]}.


#### <a id="API.handlePutGroups"></a>func API.handlePutGroups

```go
func (a *API) handlePutGroups(w http.ResponseWriter, r *http.Request)
```

handlePutGroups substitui as definições de PG e devolve a tabela nova.


#### <a id="API.handleResultsEvents"></a>func API.handleResultsEvents

```go
func (a *API) handleResultsEvents(w http.ResponseWriter, r *http.Request)
```

handleResultsEvents grava um lote de eventos. O lote é validado inteiro antes de qualquer escrita.


#### <a id="API.handleResultsInfo"></a>func API.handleResultsInfo

```go
func (a *API) handleResultsInfo(w http.ResponseWriter, r *http.Request)
```

handleResultsInfo descreve a execução atual (diretório, arquivos, linhas).


#### <a id="API.handleResultsRestart"></a>func API.handleResultsRestart

```go
func (a *API) handleResultsRestart(w http.ResponseWriter, r *http.Request)
```

handleResultsRestart fecha os arquivos atuais e abre uma nova execução.


#### <a id="API.handleResultsSample"></a>func API.handleResultsSample

```go
func (a *API) handleResultsSample(w http.ResponseWriter, r *http.Request)
```

handleResultsSample grava uma amostra de disponibilidade e satisfação.


#### <a id="API.handleTable"></a>func API.handleTable

```go
func (a *API) handleTable(w http.ResponseWriter, r *http.Request, table string)
```

handleTable devolve a visão FetchAll de uma tabela.


#### <a id="API.logVerdict"></a>func API.logVerdict

```go
func (a *API) logVerdict(msg cmf.ControlMessage, v cmf.Verdict)
```

logVerdict registra em log as decisões que tiveram conflito.


#### <a id="API.registerResults"></a>func API.registerResults

```go
func (a *API) registerResults(r RouteRegistrar)
```

registerResults instala as rotas dos arquivos de resultados.


### <a id="E2GuidanceRequest"></a>type E2GuidanceRequest

```go
type E2GuidanceRequest struct {
	TransactionID uint64   `json:"transactionID"`
	ResourceType  uint64   `json:"resourceType"` // constants.ResourceUE ou constants.ResourceCell
	ResourceID    uint64   `json:"resourceID"`
	ParamList     []uint64 `json:"paramList"` // ids dos parâmetros da RAN
	Source        string   `json:"source,omitempty"`
}
```

E2GuidanceRequest reproduz o E2GuidanceReq da Fase 1.


### <a id="E2GuidanceResponse"></a>type E2GuidanceResponse

```go
type E2GuidanceResponse struct {
	TransactionID           uint64   `json:"transactionID"`
	IsRequestConflicting    bool     `json:"isRequestConflicting"`
	ConflictingRanParamList []uint64 `json:"conflictingRanParamList"`
	Cause                   string   `json:"cause"`
}
```

E2GuidanceResponse reproduz o E2GuidanceResp da Fase 1.


### <a id="Logger"></a>type Logger

```go
type Logger interface {
	Info(pattern string, args ...interface{})
	Debug(pattern string, args ...interface{})
	Warn(pattern string, args ...interface{})
	Error(pattern string, args ...interface{})
}
```

Logger é o subconjunto do logger do xapp-frame usado aqui.


### <a id="RouteRegistrar"></a>type RouteRegistrar

```go
type RouteRegistrar func(path string, h http.HandlerFunc, method string)
```

RouteRegistrar registra uma rota HTTP (xapp.Resource.InjectRoute no xapp-frame; um mapa nos testes).


### <a id="errorBody"></a>type errorBody

```go
type errorBody struct {
	Allowed bool   `json:"allowed"`
	Error   string `json:"error"`
}
```

errorBody é o corpo das respostas de erro. Allowed é sempre false, para um xApp que só lê "allowed" nunca tomar um erro como permissão.


### <a id="evaluateRequest"></a>type evaluateRequest

```go
type evaluateRequest struct {
	cmf.ControlMessage
	CellID      *json.Number `json:"cellId,omitempty"`
	ParameterID *json.Number `json:"parameterId,omitempty"`
	Value       *json.Number `json:"value,omitempty"`
}
```

evaluateRequest aceita tanto a mensagem de controle do CMF quanto o pedido legado {source, cellId, parameterId, value}; os campos do CMF, quando presentes, têm precedência.


#### <a id="evaluateRequest.toControlMessage"></a>func evaluateRequest.toControlMessage

```go
func (e evaluateRequest) toControlMessage() (cmf.ControlMessage, error)
```

toControlMessage completa a mensagem do CMF com os campos legados. Um parameterId sem nome conhecido vira "RANParameter-\<id>".


---
Arquivos: `doc.go`, `e2guidance.go`, `handlers.go`, `results.go`
