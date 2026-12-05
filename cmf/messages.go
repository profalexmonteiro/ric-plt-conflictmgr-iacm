// Definição das mensagens do CMF.
//
// As estruturas deste arquivo reproduzem, campo a campo, as mensagens JSON que
// Adamczyk & Kliks publicaram como templates de referência do CMF (material
// suplementar: https://github.com/czezy/O-RAN_CMF_CM2023, diretório
// json_messages/). Ao lado de cada estrutura está o rótulo do passo das
// Figs. 3 e 4 do artigo que a transporta (DCD1..DCD5, ICD1..ICD7, ImCD1..ImCD9).
//
// Todo valor que os templates codificam como texto (targetValue,
// controlTimespan, timestamps, valores de atributos de PM) continua como
// string aqui: assim o JSON gerado por este pacote é idêntico ao dos templates.

package cmf

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Tabelas do banco de dados (Fig. 2 do artigo). Os nomes são os literais dos
// templates de referência, inclusive a grafia original de
// "RANKPIDegradationOccurences".
const (
	TableRecentlyChangedParameters      = "RecentlyChangedParameters"      // DCD2..DCD4, ImCD2..ImCD3
	TableParameterGroups                = "ParameterGroups"                // ICD2..ICD3, ImCD4..ImCD5
	TableRecentlyChangedParameterGroups = "RecentlyChangedParameterGroups" // ICD4..ICD6
	TableRANKPIDegradationOccurences    = "RANKPIDegradationOccurences"    // ImCD6..ImCD8
)

// Comandos das mensagens: Store e FetchAll são enviados ao banco da Near-RT RIC
// (via SDL), Notify ao CR Agent e Modify é o comando das mensagens de controle.
const (
	CommandStore    = "Store"
	CommandFetchAll = "FetchAll"
	CommandNotify   = "Notify"
	CommandModify   = "Modify"
)

// Detectores (campo "source" de um sinal de conflito) e tipos de conflito.
const (
	SourceDCD  = "DCD"
	SourceICD  = "ICD"
	SourceImCD = "ImCD"

	ConflictDirect   = "direct"
	ConflictIndirect = "indirect"
	ConflictImplicit = "implicit"
)

// Tipos de alvo de controle. O artigo cita usuários, células e bearers; os
// templates usam só a célula ("targetCell"). O campo "changeTarget" das
// definições de Parameter Group usa estes mesmos literais ("Cell" nos templates).
const (
	TargetCell   = "Cell"
	TargetUE     = "UE"
	TargetBearer = "Bearer"
)

// TimestampLayout é o formato de data e hora dos templates de referência, por
// exemplo "Wed Jan 01 00:00:00.000 2020" (sempre em UTC).
const TimestampLayout = "Mon Jan 02 15:04:05.000 2006"

// FormatTimestamp converte t para UTC e o formata com [TimestampLayout].
func FormatTimestamp(t time.Time) string {
	return t.UTC().Format(TimestampLayout)
}

// ParseTimestamp interpreta uma data e hora no formato dos templates e, para
// interoperar com outros clientes, também em RFC 3339 (com ou sem fração de
// segundo). O resultado está sempre em UTC.
func ParseTimestamp(s string) (time.Time, error) {
	s = strings.TrimSpace(s)
	if t, err := time.ParseInLocation(TimestampLayout, s, time.UTC); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t.UTC(), nil
	}
	return time.Time{}, fmt.Errorf("unsupported timestamp %q (expected %q or RFC 3339)", s, TimestampLayout)
}

// ControlMessage é a mensagem de controle da RAN emitida por um xApp e
// redirecionada ao CMF pela infraestrutura de mensagens da Near-RT RIC
// (passos DCD1 e ICD1).
//
// Template de referência ("DCD 1 E2 control message.json"):
//
//	{"source": "xApp1", "command": "Modify", "targetParameter": "TxPower",
//	 "targetValue": "32", "targetCell": "000-000-000-000001",
//	 "timestamp": "Wed Jan 01 00:00:00.000 2020", "controlTimespan": "500"}
//
// ControlTimespan é a duração, em milissegundos, durante a qual o xApp espera
// que a decisão fique em vigor. TargetUE e TargetBearer estendem o template
// para os outros dois tipos de alvo citados no artigo; exatamente um alvo deve
// estar preenchido.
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

// Target devolve o tipo do alvo de controle (Cell, UE ou Bearer) e o seu
// identificador. Devolve duas strings vazias quando nenhum alvo foi informado.
func (m ControlMessage) Target() (kind, id string) {
	switch {
	case m.TargetCell != "":
		return TargetCell, m.TargetCell
	case m.TargetUE != "":
		return TargetUE, m.TargetUE
	case m.TargetBearer != "":
		return TargetBearer, m.TargetBearer
	}
	return "", ""
}

// TargetKey identifica o alvo de forma única entre os tipos de alvo, no
// formato "<tipo>:<id>" (por exemplo "Cell:7"). Duas decisões só podem
// conflitar quando têm a mesma TargetKey.
func (m ControlMessage) TargetKey() string {
	kind, id := m.Target()
	return kind + ":" + id
}

// Time devolve o instante em que a decisão foi tomada (campo timestamp).
func (m ControlMessage) Time() (time.Time, error) { return ParseTimestamp(m.Timestamp) }

// Timespan devolve a duração da decisão (campo controlTimespan, em ms).
// Valores negativos ou não numéricos são erro.
func (m ControlMessage) Timespan() (time.Duration, error) {
	ms, err := strconv.ParseInt(strings.TrimSpace(m.ControlTimespan), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid controlTimespan %q: %w", m.ControlTimespan, err)
	}
	if ms < 0 {
		return 0, fmt.Errorf("invalid controlTimespan %q: negative", m.ControlTimespan)
	}
	return time.Duration(ms) * time.Millisecond, nil
}

// EffectiveAt informa se a decisão está em vigor no instante now, isto é,
// timestamp <= now <= timestamp + controlTimespan. Uma mensagem com timestamp
// ou timespan inválido nunca é considerada em vigor.
func (m ControlMessage) EffectiveAt(now time.Time) bool {
	start, err := m.Time()
	if err != nil {
		return false
	}
	span, err := m.Timespan()
	if err != nil {
		return false
	}
	return !now.Before(start) && !now.After(start.Add(span))
}

// StoreRequest é uma escrita no banco da Near-RT RIC (DCD2, ICD4, ImCD6).
//
//	{"command": "Store", "table": "RecentlyChangedParameters", "recordId": "1", "content": {...}}
type StoreRequest struct {
	Command  string          `json:"command"`
	Table    string          `json:"table"`
	RecordID string          `json:"recordId,omitempty"`
	Content  json.RawMessage `json:"content"`
}

// FetchAllRequest pede a leitura de uma tabela inteira (DCD3, ICD2, ICD5,
// ImCD2, ImCD4, ImCD7).
//
//	{"command": "FetchAll", "table": "RecentlyChangedParameters"}
type FetchAllRequest struct {
	Command string `json:"command"`
	Table   string `json:"table"`
}

// Record é um registro de uma tabela: o identificador e o conteúdo JSON.
type Record struct {
	RecordID string          `json:"recordId"`
	Content  json.RawMessage `json:"content"`
}

// TableData é a resposta a um FetchAll (DCD4, ICD3, ICD6, ImCD3, ImCD5, ImCD8).
//
//	{"table": "...", "timestamp": "...", "records": [{"recordId": "0", "content": {...}}]}
type TableData struct {
	Table     string   `json:"table"`
	Timestamp string   `json:"timestamp"`
	Records   []Record `json:"records"`
}

// GroupParameter é um membro de um Parameter Group: o tipo de alvo e o nome
// do parâmetro.
type GroupParameter struct {
	ChangeTarget  string `json:"changeTarget"`
	ParameterName string `json:"parameterName"`
}

// ParameterGroup (PG) é um conjunto de parâmetros que influenciam a mesma área
// de operação da RAN; é o conteúdo de um registro de ParameterGroups (ICD3,
// ImCD5). Os grupos são configurados pela operadora (MNO).
//
//	{"groupName": "CellAffectHandoverBoundary", "parameters": [{"changeTarget": "Cell", "parameterName": "TxPower"}]}
type ParameterGroup struct {
	GroupName  string           `json:"groupName"`
	Parameters []GroupParameter `json:"parameters"`
}

// Contains informa se o grupo inclui o parâmetro name para o tipo de alvo
// kind. A comparação do tipo de alvo ignora maiúsculas e minúsculas.
func (g ParameterGroup) Contains(kind, name string) bool {
	for _, p := range g.Parameters {
		if p.ParameterName == name && strings.EqualFold(p.ChangeTarget, kind) {
			return true
		}
	}
	return false
}

// ChangedParameterGroup associa uma mensagem de controle a um PG (item de ICD4).
type ChangedParameterGroup struct {
	GroupName string         `json:"groupName"`
	Message   ControlMessage `json:"message"`
}

// ChangedParameterGroups é o conteúdo gravado pelo passo ICD4.
//
//	{"changedParameterGroups": [{"groupName": "...", "message": {...}}]}
type ChangedParameterGroups struct {
	ChangedParameterGroups []ChangedParameterGroup `json:"changedParameterGroups"`
}

// ParameterGroupChanges é a visão por grupo devolvida pelo passo ICD6.
//
//	{"groupName": "CellAffectHandoverBoundary", "messages": [{...}, {...}]}
type ParameterGroupChanges struct {
	GroupName string           `json:"groupName"`
	Messages  []ControlMessage `json:"messages"`
}

// Decision envolve uma mensagem de controle dentro de um sinal de conflito
// (DCD5, ICD7).
type Decision struct {
	Content ControlMessage `json:"content"`
}

// ConflictSignal é a notificação que o CD Agent envia ao CR Agent.
//
// DCD5: {"source": "DCD", "command": "Notify", "conflictType": "direct", "timestamp": "...", "decisions": [{"content": {...}}]}
//
// ICD7: igual, com "groupName", "source": "ICD" e "conflictType": "indirect".
//
// ImCD9: {"source": "ImCD", "command": "Notify", "conflictType": "implicit", "timestamp": "...",
// "degradKPI": "AverageDLThroughput", "degradOccurrences": [{"timestamp": "...", "decisions": [{...}]}]}
type ConflictSignal struct {
	TargetCell        string                  `json:"targetCell,omitempty"`
	Origin            string                  `json:"origin,omitempty"`
	Actors            []string                `json:"actors,omitempty"`
	Source            string                  `json:"source"`
	Command           string                  `json:"command"`
	ConflictType      string                  `json:"conflictType"`
	Timestamp         string                  `json:"timestamp"`
	GroupName         string                  `json:"groupName,omitempty"`
	Decisions         []Decision              `json:"decisions,omitempty"`
	DegradKPI         string                  `json:"degradKPI,omitempty"`
	DegradOccurrences []DegradationOccurrence `json:"degradOccurrences,omitempty"`
}

// Messages devolve todas as mensagens de controle citadas pelo sinal, tanto as
// decisões diretas/indiretas quanto as das ocorrências de degradação.
func (s ConflictSignal) Messages() []ControlMessage {
	var out []ControlMessage
	for _, d := range s.Decisions {
		out = append(out, d.Content)
	}
	for _, o := range s.DegradOccurrences {
		out = append(out, o.Decisions...)
	}
	return out
}

// DegradationOccurrence é uma ocorrência de degradação de KPI dentro de ImCD9.
type DegradationOccurrence struct {
	Timestamp string           `json:"timestamp"`
	Decisions []ControlMessage `json:"decisions"`
}

// PMData são os dados de gerência de desempenho (PM) informados por um nó da
// RAN e consumidos pelo PMon (ImCD1).
//
//	{"source": {"name": "CU-UP1", "id": "000-000-000"},
//	 "event": {"id": "Perf00000001", "timestamp": "...", "type": "perfStream",
//	           "data": {"attributes": [{"name": "AverageDLThroughputMbps", "value": "12"}]}}}
type PMData struct {
	Source PMSource `json:"source"`
	Event  PMEvent  `json:"event"`
}

// PMSource identifica o nó da RAN que enviou os dados de PM.
type PMSource struct {
	Name string `json:"name"`
	ID   string `json:"id"`
}

// PMEvent é um relatório de PM.
type PMEvent struct {
	ID        string      `json:"id"`
	Timestamp string      `json:"timestamp"`
	Type      string      `json:"type"`
	Data      PMEventData `json:"data"`
}

// PMEventData contém os atributos informados.
type PMEventData struct {
	Attributes []PMAttribute `json:"attributes"`
}

// PMAttribute é o valor de um contador ou KPI (sempre como texto).
type PMAttribute struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// KPIDegradationMessage é o objeto "message" de ImCD6.
type KPIDegradationMessage struct {
	ConflictingDecisions []ControlMessage `json:"conflictingDecisions"`
}

// KPIDegradationStored é o conteúdo gravado por ImCD6.
//
//	{"KPI": "AverageDLThroughput", "timestamp": "...", "message": {"conflictingDecisions": [...]}}
type KPIDegradationStored struct {
	KPI       string                `json:"KPI"`
	Timestamp string                `json:"timestamp"`
	Message   KPIDegradationMessage `json:"message"`
}

// KPIDegradationRecord é a visão por registro devolvida por ImCD8 (o mesmo
// conteúdo de [KPIDegradationStored], com as decisões no primeiro nível).
//
//	{"KPI": "AverageDLThroughput", "timestamp": "...", "conflictingDecisions": [...]}
type KPIDegradationRecord struct {
	KPI                  string           `json:"KPI"`
	Timestamp            string           `json:"timestamp"`
	ConflictingDecisions []ControlMessage `json:"conflictingDecisions"`
}

// record converte o conteúdo gravado por ImCD6 na visão de ImCD8.
func (s KPIDegradationStored) record() KPIDegradationRecord {
	return KPIDegradationRecord{KPI: s.KPI, Timestamp: s.Timestamp, ConflictingDecisions: s.Message.ConflictingDecisions}
}
