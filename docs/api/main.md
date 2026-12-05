# Pacote main

`import "conflict-manager/main"` — diretório `ric-plt-conflictmgr/main`

**Sumário:** [Visão geral](#visao-geral) · [fatal](#fatal) · [logSignal](#logSignal) · [main](#main) · [openDatabase](#openDatabase) · [startResults](#startResults) · [rmrConsumer](#rmrConsumer)

## <a id="visao-geral"></a>Visão geral

Comando conflictmgr: o Conflict Manager, componente CM da Near-RT RIC.

Implementa o Conflict Mitigation Framework (CMF) de Adamczyk & Kliks, "Conflict Mitigation Framework and Conflict Detection in O-RAN Near-RT RIC", IEEE Communications Magazine, dez. 2023: CD Agent (DCD, ICD, ImCD), PMon e CR Agent, com as tabelas do CMF no banco da Near-RT RIC via SDL.

Roda como componente da plataforma (namespace ricplt, chart helm/conflictmgr) sobre o xapp-frame, que fornece a configuração (CFG\_FILE), o logger, o SDL e o servidor HTTP. Os xApps falam com o CM por REST (pacote procedures); o CM não troca mensagens RMR.


## <a id="funcoes"></a>Funções


### <a id="fatal"></a>func fatal

```go
func fatal(pattern string, args ...interface{})
```

fatal registra o erro e encerra o processo; o Kubernetes reinicia o pod.


### <a id="logSignal"></a>func logSignal

```go
func logSignal(s cmf.ConflictSignal)
```

logSignal registra cada sinal de conflito, em JSON, no log.


### <a id="main"></a>func main

```go
func main()
```


### <a id="openDatabase"></a>func openDatabase

```go
func openDatabase(c config.DBConfig) cmf.Database
```

openDatabase abre o banco do CMF: o SDL da Near-RT RIC (esperando até ele responder) ou a memória do processo.


### <a id="startResults"></a>func startResults

```go
func startResults(controls config.Controls) *csvresults.Recorder
```

startResults cria os arquivos CSV de resultados e inicia a amostragem, se habilitados na configuração; devolve nil quando desabilitados.


## <a id="tipos"></a>Tipos


### <a id="rmrConsumer"></a>type rmrConsumer

```go
type rmrConsumer struct{}
```

rmrConsumer descarta as mensagens RMR: o componente CM é acessado por REST. O xapp-frame exige um consumidor, e todo buffer RMR recebido precisa ser liberado para não vazar memória da biblioteca C.


#### <a id="rmrConsumer.Consume"></a>func rmrConsumer.Consume

```go
func (rmrConsumer) Consume(params *xapp.RMRParams) error
```

Consume implementa xapp.MessageConsumer.


---
Arquivos: `main.go`
