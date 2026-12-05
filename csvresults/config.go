// Configuração do gravador de resultados e validação de nomes e identificadores.

package csvresults

import (
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ErrInvalid marca entrada inválida (a API REST responde HTTP 400).
var ErrInvalid = errors.New("invalid results input")

// Modos de amostragem.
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

// Tipos de evento.
const (
	EventHandover     = "handover"
	EventRLF          = "rlf"
	EventCallBlockade = "callBlockade"
)

// Nomes dos parâmetros das colunas dos arquivos bs-<id> (campo targetParameter
// das mensagens de controle do CMF).
const (
	ParamCIO  = "HOMeasurementOffset"
	ParamHyst = "HOHysteresis"
	ParamTTT  = "HOTimeToTrigger"
)

// Limites de memória contra entrada abusiva.
const (
	maxCells = 1024    // BSs (e arquivos bs-<id>) por execução
	maxUsers = 1 << 17 // usuários acompanhados para detectar ping-pong
)

// namePattern restringe nomes de cenário, tag e ids: só caracteres seguros em
// nomes de arquivo, o que impede path traversal ("../").
var namePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// validName informa se s pode compor um nome de arquivo.
func validName(s string) bool { return namePattern.MatchString(s) && s != "-" }

// Config configura o [Recorder].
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
	// Audit grava também a trilha de auditoria do Intent-Aware
	// (verdict_*.csv e signal_*.csv, ver audit.go). Desligada por padrão para
	// manter o conjunto de arquivos idêntico ao de referência.
	Audit bool
}

// DefaultConfig reproduz a simulação de referência: 19 BSs com ids 1..19,
// 20 usuários por BS, leitura a cada segundo e período de ping-pong de 10 s.
func DefaultConfig() Config {
	cells := make([]string, 19)
	for i := range cells {
		cells[i] = strconv.Itoa(i + 1)
	}
	return Config{
		Directory:      "results",
		UsersPerBS:     20,
		Cells:          cells,
		Sampling:       SamplingTimer,
		SampleInterval: time.Second,
		PingPongPeriod: 10 * time.Second,
		InitialCIO:     0.0,
		InitialHyst:    1.0,
		InitialTTT:     0.08,
	}
}

// ScenarioNames devolve o diretório de cenário e a tag de arquivo do
// repositório de referência para um modo do CR Agent ("disabled", "none",
// "priority") e a sua lista de prioridade: "no_CM"/<xApps concatenados> sem
// resolução de conflitos e "prio_<primeiro>"/"prio<primeiro>" com priorização.
func ScenarioNames(mode string, priority, xapps []string) (scenario, tag string) {
	if mode == "intent_aware_origin_cmf" {
		return "intent_aware_origin_cmf", "intentAware"
	}
	if mode == "priority" && len(priority) > 0 {
		return "prio_" + priority[0], "prio" + priority[0]
	}
	return "no_CM", strings.Join(xapps, "")
}

// validate confere a configuração antes de qualquer arquivo ser criado.
func (c *Config) validate() error {
	if c.Directory == "" {
		return errors.New("results: empty directory")
	}
	if !validName(c.Scenario) || !validName(c.Tag) {
		return fmt.Errorf("results: scenario %q and tag %q must match %s", c.Scenario, c.Tag, namePattern)
	}
	if c.UsersPerBS < 0 {
		return errors.New("results: negative usersPerBS")
	}
	if err := validateCells(c.Cells); err != nil {
		return err
	}
	switch c.Sampling {
	case SamplingTimer:
		if c.SampleInterval <= 0 {
			return errors.New("results: sampleInterval must be positive")
		}
	case SamplingReport:
	default:
		return fmt.Errorf("results: sampling must be %s or %s", SamplingTimer, SamplingReport)
	}
	if c.PingPongPeriod < 0 {
		return errors.New("results: negative pingPongPeriod")
	}
	return nil
}

// validateCells confere quantidade, formato e unicidade dos ids de célula.
func validateCells(cells []string) error {
	if len(cells) > maxCells {
		return fmt.Errorf("results: more than %d cells", maxCells)
	}
	seen := map[string]bool{}
	for _, id := range cells {
		if !validName(id) || seen[id] {
			return fmt.Errorf("results: invalid or duplicate cell id %q", id)
		}
		seen[id] = true
	}
	return nil
}

// ID é o identificador de um usuário ou BS: aceita um inteiro ou uma string
// JSON e é gravado como veio.
type ID string

// UnmarshalJSON aceita 12 ou "12". Números não inteiros são recusados.
func (id *ID) UnmarshalJSON(b []byte) error {
	var s string
	if len(b) > 0 && b[0] == '"' {
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
	} else {
		var n json.Number
		if err := json.Unmarshal(b, &n); err != nil {
			return err
		}
		if _, err := n.Int64(); err != nil {
			return fmt.Errorf("id %s is not an integer", n)
		}
		s = n.String()
	}
	*id = ID(s)
	return nil
}

// checkID valida um id que vai compor uma linha ou um nome de arquivo.
func checkID(name string, id ID) error {
	if !validName(string(id)) {
		return fmt.Errorf("%w: %s %q must match %s", ErrInvalid, name, id, namePattern)
	}
	return nil
}

// finite exige que o campo opcional v esteja presente e seja um número finito.
func finite(name string, v *float64) (float64, error) {
	if v == nil {
		return 0, fmt.Errorf("%w: missing %s", ErrInvalid, name)
	}
	if isNaNOrInf(*v) {
		return 0, fmt.Errorf("%w: %s is not finite", ErrInvalid, name)
	}
	return *v, nil
}
