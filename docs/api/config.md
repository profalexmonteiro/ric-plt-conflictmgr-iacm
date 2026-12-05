# Pacote config

`import "conflict-manager/config"` — diretório `ric-plt-conflictmgr/config`

**Sumário:** [Visão geral](#visao-geral) · [normalizeMaps](#normalizeMaps) · [override](#override) · [overrideMs](#overrideMs) · [CMF](#CMF) · [Controls](#Controls) · [DBConfig](#DBConfig) · [ImCD](#ImCD) · [InitialParameters](#InitialParameters) · [PMon](#PMon) · [Results](#Results)

## <a id="visao-geral"></a>Visão geral

Package config lê a configuração do Conflict Manager, que fica na seção "controls" do arquivo de configuração do xapp-frame (ver config/config-file.json e helm/conflictmgr/values.yaml).

O parser usa só a biblioteca padrão. O xapp-frame (viper) converte todas as chaves para minúsculas e o encoding/json compara nomes de campo sem diferenciar maiúsculas, por isso o mapa "controls" é convertido via JSON.

Campos omitidos no arquivo ficam nil e mantêm os valores padrão de [cmf.DefaultConfig](cmf.md#DefaultConfig) e [csvresults.DefaultConfig](csvresults.md#DefaultConfig): a configuração só precisa trazer o que muda.


## <a id="valores-1"></a>Constantes

<a id="BackendSDL"></a><a id="BackendMemory"></a><a id="defaultNamespace"></a>

```go
const (
	BackendSDL    = "sdl"    // banco da Near-RT RIC via SDL (produção)
	BackendMemory = "memory" // memória do processo (testes, sem RIC)

	defaultNamespace = "conflictmgr" // prefixo dos namespaces SDL
)
```

Backends do banco de dados do CMF.


## <a id="funcoes"></a>Funções


### <a id="normalizeMaps"></a>func normalizeMaps

```go
func normalizeMaps(v interface{}) interface{}
```

normalizeMaps converte map\[interface{}]interface{} (como o YAML produz) em map\[string]interface{}, recursivamente, para o valor poder ser codificado em JSON.


### <a id="override"></a>func override

```go
func override[T any](dst *T, src *T)
```

override copia \*src para \*dst quando o campo foi informado (src != nil).


### <a id="overrideMs"></a>func overrideMs

```go
func overrideMs(dst *time.Duration, src *int64)
```

overrideMs copia uma duração informada em milissegundos.


## <a id="tipos"></a>Tipos


### <a id="CMF"></a>type CMF

```go
type CMF struct {
	Mode                     *string              `json:"mode"`
	Priority                 []string             `json:"priority"`
	DefaultControlTimespanMs *int64               `json:"defaultControlTimespanMs"`
	MaxClockSkewMs           *int64               `json:"maxClockSkewMs"`
	ImplicitPenaltyMs        *int64               `json:"implicitPenaltyMs"`
	HistorySize              *int                 `json:"historySize"`
	ImCD                     ImCD                 `json:"imcd"`
	PMon                     PMon                 `json:"pmon"`
	ParameterGroups          []cmf.ParameterGroup `json:"parameterGroups"`
}
```

CMF configura o Conflict Mitigation Framework. Campos omitidos mantêm os padrões de cmf.DefaultConfig().


### <a id="Controls"></a>type Controls

```go
type Controls struct {
	// StateDuration é o controlTimespan, em ms, das requisições de E2 guidance
	// da Fase 1 (-1 ou 0: constants.DefaultStateDurationMs).
	StateDuration int64    `json:"stateDuration"`
	DB            DBConfig `json:"db"`
	CMF           CMF      `json:"cmf"`
	Results       Results  `json:"results"`
}
```

Controls é a seção "controls" do arquivo de configuração.


#### <a id="Parse"></a>func Parse

```go
func Parse(raw interface{}) (Controls, error)
```

Parse decodifica a seção "controls" (como devolvida por xapp.Config.Get("controls")) e aplica os padrões de StateDuration e do banco. Um backend diferente de "sdl" ou "memory" é erro.


#### <a id="Controls.FrameworkConfig"></a>func Controls.FrameworkConfig

```go
func (c Controls) FrameworkConfig() cmf.Config
```

FrameworkConfig monta a configuração do CMF a partir de cmf.DefaultConfig().


#### <a id="Controls.ResultsConfig"></a>func Controls.ResultsConfig

```go
func (c Controls) ResultsConfig(fw cmf.Config) (cfg csvresults.Config, enabled bool)
```

ResultsConfig monta a configuração de csvresults e informa se os arquivos devem ser gravados. Os nomes do cenário seguem o modo do CR Agent de fw (ver csvresults.ScenarioNames), salvo se scenario/tag forem informados.


### <a id="DBConfig"></a>type DBConfig

```go
type DBConfig struct {
	// Backend: "sdl" (padrão) ou "memory".
	Backend string `json:"backend"`
	// Namespace é o prefixo dos namespaces SDL (padrão "conflictmgr").
	Namespace string `json:"namespace"`
}
```

DBConfig escolhe o backend do banco de dados.


### <a id="ImCD"></a>type ImCD

```go
type ImCD struct {
	// Enabled: false desliga o ImCD (padrão true).
	Enabled             *bool  `json:"enabled"`
	RetentionMs         *int64 `json:"retentionMs"`
	OccurrenceWindowMs  *int64 `json:"occurrenceWindowMs"`
	OccurrenceThreshold *int   `json:"occurrenceThreshold"`
	MinDecisions        *int   `json:"minDecisions"`
	NodeScoped          *bool  `json:"nodeScoped"`
}
```

ImCD configura a detecção de conflitos implícitos.


### <a id="InitialParameters"></a>type InitialParameters

```go
type InitialParameters struct {
	CIO  *float64 `json:"cio"`
	Hyst *float64 `json:"hyst"`
	TTT  *float64 `json:"ttt"`
}
```

InitialParameters são o cio \[dB], a hyst \[dB] e o ttt \[s] de cada BS antes de qualquer decisão.


### <a id="PMon"></a>type PMon

```go
type PMon struct {
	DegradationThreshold *float64            `json:"degradationThreshold"`
	WarmupSamples        *int                `json:"warmupSamples"`
	EWMAAlpha            *float64            `json:"ewmaAlpha"`
	KPIs                 []cmf.KPIDefinition `json:"kpis"`
}
```

PMon configura a monitoração de desempenho.


### <a id="Results"></a>type Results

```go
type Results struct {
	// Enabled: grava os arquivos (padrão true).
	Enabled          *bool             `json:"enabled"`
	Directory        *string           `json:"directory"`
	Scenario         *string           `json:"scenario"`
	Tag              *string           `json:"tag"`
	XApps            []string          `json:"xapps"`
	UsersPerBS       *int              `json:"usersPerBS"`
	Cells            []csvresults.ID   `json:"cells"`
	Sampling         *string           `json:"sampling"`
	SampleIntervalMs *int64            `json:"sampleIntervalMs"`
	PingPongPeriodMs *int64            `json:"pingPongPeriodMs"`
	Initial          InitialParameters `json:"initial"`
}
```

Results configura os arquivos CSV de resultados (pacote csvresults). Campos omitidos mantêm os padrões de csvresults.DefaultConfig(); o cenário e a tag seguem os nomes do repositório de referência para o modo do CR Agent ("no\_CM"/"MROMLB", "prio\_MRO"/"prioMRO", "prio\_MLB"/"prioMLB").


---
Arquivos: `config.go`
