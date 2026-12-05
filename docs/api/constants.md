# Pacote constants

`import "conflict-manager/constants"` — diretório `ric-plt-conflictmgr/constants`

**Sumário:** [Visão geral](#visao-geral)

## <a id="visao-geral"></a>Visão geral

Package constants reúne as constantes compartilhadas pelos pacotes do Conflict Manager: as rotas da API REST, os tipos de recurso das requisições de E2 guidance (herdadas da Fase 1 do Conflict Manager da O-RAN SC) e o controlTimespan padrão dessas requisições.


## <a id="valores-1"></a>Constantes

<a id="ResourceUE"></a><a id="ResourceCell"></a><a id="ResourceSlice"></a><a id="ResourceE2"></a><a id="ResourceMisc"></a>

```go
const (
	ResourceUE uint64 = iota
	ResourceCell
	ResourceSlice
	ResourceE2
	ResourceMisc
)
```

Tipos de recurso das requisições de E2 guidance da Fase 1 (campo resourceType). Só UE e célula são alvos de controle do CMF.

<a id="URLControl"></a><a id="URLEvaluate"></a><a id="URLPMData"></a><a id="URLParameterGroups"></a><a id="URLConflicts"></a><a id="URLTables"></a><a id="URLE2Guidance"></a><a id="URLResults"></a><a id="URLResultsEvents"></a><a id="URLResultsSamples"></a><a id="URLResultsRestart"></a>

```go
const (
	URLControl         = "/ric/v1/cmf/control"         // POST: mensagem de controle no formato do CMF
	URLEvaluate        = "/ric/v1/cmf/evaluate"        // POST: idem, aceita também o formato legado dos xApps NORI
	URLPMData          = "/ric/v1/cmf/pmdata"          // POST: dados de PM (ImCD1)
	URLParameterGroups = "/ric/v1/cmf/parametergroups" // GET/PUT: definições de Parameter Group
	URLConflicts       = "/ric/v1/cmf/conflicts"       // GET: sinais de conflito recentes
	URLTables          = "/ric/v1/cmf/tables/"         // GET: visão FetchAll de uma tabela (sufixo = nome)
	URLE2Guidance      = "/ric/v1/conflictmgr/e2guidance"

	// Arquivos CSV de resultados (pacote csvresults).
	URLResults        = "/ric/v1/cmf/results"         // GET: execução atual
	URLResultsEvents  = "/ric/v1/cmf/results/events"  // POST: eventos da RAN
	URLResultsSamples = "/ric/v1/cmf/results/samples" // POST: amostras por BS
	URLResultsRestart = "/ric/v1/cmf/results/restart" // POST: nova execução
)
```

Rotas REST do Conflict Manager (ver o pacote procedures).

<a id="DefaultStateDurationMs"></a>

```go
const DefaultStateDurationMs = 5000
```

DefaultStateDurationMs é o controlTimespan padrão, em milissegundos, das requisições de E2 guidance da Fase 1 (controls.stateDuration).


---
Arquivos: `constants.go`
