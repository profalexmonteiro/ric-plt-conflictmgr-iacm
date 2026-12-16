// Copyright (c) 2023 Capgemini.

// Package config lê a configuração do Conflict Manager, que fica na seção
// "controls" do arquivo de configuração do xapp-frame (ver
// config/config-file.json e helm/conflictmgr/values.yaml).
//
// O parser usa só a biblioteca padrão. O xapp-frame (viper) converte todas as
// chaves para minúsculas e o encoding/json compara nomes de campo sem
// diferenciar maiúsculas, por isso o mapa "controls" é convertido via JSON.
//
// Campos omitidos no arquivo ficam nil e mantêm os valores padrão de
// [cmf.DefaultConfig] e [csvresults.DefaultConfig]: a configuração só precisa
// trazer o que muda.
package config

import (
	"encoding/json"
	"fmt"
	"time"

	"conflict-manager/cmf"
	"conflict-manager/csvresults"
	"conflict-manager/e2control"
	"conflict-manager/security"
)

// Backends do banco de dados do CMF.
const (
	BackendSDL    = "sdl"    // banco da Near-RT RIC via SDL (produção)
	BackendMemory = "memory" // memória do processo (testes, sem RIC)

	defaultNamespace = "conflictmgr" // prefixo dos namespaces SDL
)

// Controls é a seção "controls" do arquivo de configuração.
type Controls struct {
	DB      DBConfig `json:"db"`
	CMF     CMF      `json:"cmf"`
	Results Results  `json:"results"`
}

// Results configura os arquivos CSV de resultados (pacote csvresults). Campos
// omitidos mantêm os padrões de csvresults.DefaultConfig(); o cenário e a tag
// seguem os nomes do repositório de referência para o modo do CR Agent
// ("no_CM"/"MROMLB", "prio_MRO"/"prioMRO", "prio_MLB"/"prioMLB").
type Results struct {
	// Enabled: grava os arquivos (padrão true).
	Enabled          *bool             `json:"enabled"`
	Directory        *string           `json:"directory"`
	Scenario         *string           `json:"scenario"`
	Tag              *string           `json:"tag"`
	UsersPerBS       *int              `json:"usersPerBS"`
	Cells            []csvresults.ID   `json:"cells"`
	Sampling         *string           `json:"sampling"`
	SampleIntervalMs *int64            `json:"sampleIntervalMs"`
	PingPongPeriodMs *int64            `json:"pingPongPeriodMs"`
	Initial          InitialParameters `json:"initial"`
	// Audit grava a trilha de auditoria do Intent-Aware (verdict_*.csv e
	// signal_*.csv); padrão true.
	Audit *bool `json:"audit"`
}

// InitialParameters são o cio [dB], a hyst [dB] e o ttt [s] de cada BS antes
// de qualquer decisão.
type InitialParameters struct {
	CIO  *float64 `json:"cio"`
	Hyst *float64 `json:"hyst"`
	TTT  *float64 `json:"ttt"`
}

// DBConfig escolhe o backend do banco de dados.
type DBConfig struct {
	// Backend: "sdl" (padrão) ou "memory".
	Backend string `json:"backend"`
	// Namespace é o prefixo dos namespaces SDL (padrão "conflictmgr").
	Namespace string `json:"namespace"`
}

// CMF configura o Conflict Mitigation Framework. Campos omitidos mantêm os
// padrões de cmf.DefaultConfig().
type CMF struct {
	Mode                     *string              `json:"mode"`
	Priority                 []string             `json:"priority"`
	DefaultControlTimespanMs *int64               `json:"defaultControlTimespanMs"`
	MaxClockSkewMs           *int64               `json:"maxClockSkewMs"`
	Intent                   Intent               `json:"intent"`
	HistorySize              *int                 `json:"historySize"`
	ParameterGroups          []cmf.ParameterGroup `json:"parameterGroups"`
	// GroupDetection liga a detecção guiada por ParameterGroups (WP6).
	GroupDetection bool `json:"groupDetection"`
	// Security são os controles do WG11 (WP1); modo off por padrão.
	Security security.Config `json:"security"`
	// E2Control é a E2_Control_API gRPC com imposição do veredito (WP7).
	E2Control e2control.Config `json:"e2control"`
	// Guidance restringe os callbacks de E2 Guidance Modification (WP2).
	Guidance GuidanceConfig `json:"guidance"`
}

// GuidanceConfig configura as notificações de E2 Guidance Modification.
type GuidanceConfig struct {
	// CallbackHosts, se não vazio, lista os hosts aceitos nos callbacks.
	CallbackHosts []string `json:"callbackHosts"`
}

// Intent configura o registro de escopos e a janela de evidências.
type Intent struct {
	Tuning    cmf.CycleTuning     `json:"tuning"`
	CycleOnly bool                `json:"cycleOnly"`
	Policies  []cmf.A1Envelope    `json:"policies"`
	Scopes    map[string][]string `json:"scopes"`
	WindowMs  *int64              `json:"windowMs"`
}

// Parse decodifica a seção "controls" (como devolvida por
// xapp.Config.Get("controls")) e aplica os padrões de banco. Um backend diferente de "sdl" ou "memory" é erro.
func Parse(raw interface{}) (Controls, error) {
	var c Controls
	if raw != nil {
		b, err := json.Marshal(normalizeMaps(raw))
		if err != nil {
			return c, fmt.Errorf("controls: %w", err)
		}
		if err := json.Unmarshal(b, &c); err != nil {
			return c, fmt.Errorf("controls: %w", err)
		}
	}
	if c.CMF.Mode != nil && *c.CMF.Mode != cmf.ModeIntentAware {
		return c, fmt.Errorf("controls.cmf.mode must be %s", cmf.ModeIntentAware)
	}
	if c.DB.Backend == "" {
		c.DB.Backend = BackendSDL
	}
	if c.DB.Backend != BackendSDL && c.DB.Backend != BackendMemory {
		return c, fmt.Errorf("controls.db.backend must be sdl or memory, got %q", c.DB.Backend)
	}
	if c.DB.Namespace == "" {
		c.DB.Namespace = defaultNamespace
	}
	if err := c.CMF.Security.Validate(); err != nil {
		return c, fmt.Errorf("controls.cmf.%w", err)
	}
	return c, nil
}

// normalizeMaps converte map[interface{}]interface{} (como o YAML produz) em
// map[string]interface{}, recursivamente, para o valor poder ser codificado
// em JSON.
func normalizeMaps(v interface{}) interface{} {
	switch x := v.(type) {
	case map[interface{}]interface{}:
		m := make(map[string]interface{}, len(x))
		for k, val := range x {
			m[fmt.Sprint(k)] = normalizeMaps(val)
		}
		return m
	case map[string]interface{}:
		for k, val := range x {
			x[k] = normalizeMaps(val)
		}
		return x
	case []interface{}:
		for i, val := range x {
			x[i] = normalizeMaps(val)
		}
		return x
	}
	return v
}

// override copia *src para *dst quando o campo foi informado (src != nil).
func override[T any](dst *T, src *T) {
	if src != nil {
		*dst = *src
	}
}

// overrideMs copia uma duração informada em milissegundos.
func overrideMs(dst *time.Duration, src *int64) {
	if src != nil {
		*dst = time.Duration(*src) * time.Millisecond
	}
}

// ResultsConfig monta a configuração de csvresults e informa se os arquivos
// devem ser gravados. Usa os nomes do Intent-Aware salvo override explícito.
func (c Controls) ResultsConfig() (cfg csvresults.Config, enabled bool) {
	r := c.Results
	cfg = csvresults.DefaultConfig()
	enabled = r.Enabled == nil || *r.Enabled

	cfg.Scenario, cfg.Tag = csvresults.ScenarioNames(cmf.ModeIntentAware, nil, nil)
	override(&cfg.Scenario, r.Scenario)
	override(&cfg.Tag, r.Tag)
	override(&cfg.Directory, r.Directory)
	override(&cfg.UsersPerBS, r.UsersPerBS)
	override(&cfg.Sampling, r.Sampling)
	overrideMs(&cfg.SampleInterval, r.SampleIntervalMs)
	overrideMs(&cfg.PingPongPeriod, r.PingPongPeriodMs)
	override(&cfg.InitialCIO, r.Initial.CIO)
	override(&cfg.InitialHyst, r.Initial.Hyst)
	override(&cfg.InitialTTT, r.Initial.TTT)
	cfg.Audit = r.Audit == nil || *r.Audit
	if r.Cells != nil {
		cfg.Cells = make([]string, len(r.Cells))
		for i, id := range r.Cells {
			cfg.Cells[i] = string(id)
		}
	}
	return cfg, enabled
}

// FrameworkConfig monta a configuração do CMF a partir de cmf.DefaultConfig().
func (c Controls) FrameworkConfig() cmf.Config {
	f := cmf.DefaultConfig()
	m := c.CMF
	f.Intent.Scopes = m.Intent.Scopes
	f.Intent.CycleOnly = m.Intent.CycleOnly
	f.Intent.Tuning = m.Intent.Tuning
	f.Intent.Policies = m.Intent.Policies
	overrideMs(&f.Intent.Window, m.Intent.WindowMs)

	if m.Mode != nil {
		f.CR.Mode = *m.Mode
	}
	if len(m.Priority) > 0 {
		f.CR.Priority = m.Priority
	}
	overrideMs(&f.DefaultControlTimespan, m.DefaultControlTimespanMs)
	overrideMs(&f.MaxClockSkew, m.MaxClockSkewMs)
	override(&f.HistorySize, m.HistorySize)

	if len(m.ParameterGroups) > 0 {
		f.ParameterGroups = m.ParameterGroups
	}
	f.GroupDetection = m.GroupDetection
	return f
}
