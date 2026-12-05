// Acesso ao banco de dados da Near-RT RIC.
//
// "Os dados guardados pelo CMF ficam no banco da Near-RT RIC, acessível pela
// Shared Data Layer (SDL)" (Adamczyk & Kliks, 2023). A interface Database
// abstrai esse acesso: em produção a lógica do CD Agent roda sobre o SDL
// (pacote sdlstore) e nos testes sobre MemoryDatabase.

package cmf

import (
	"encoding/json"
	"sort"
	"strconv"
	"sync"
)

// Database é o banco da Near-RT RIC visto pelo CMF: um conjunto de tabelas de
// registros JSON indexados por recordId. É o destino dos comandos Store
// (DCD2, ICD4, ImCD6) e FetchAll (DCD3, ICD2, ICD5, ImCD2, ImCD4, ImCD7).
//
// As implementações devem ser seguras para uso concorrente.
type Database interface {
	// Store grava (ou sobrescreve) um registro.
	Store(table, recordID string, content json.RawMessage) error
	// FetchAll devolve todos os registros de uma tabela, ordenados por
	// recordId (ver [SortRecords]).
	FetchAll(table string) ([]Record, error)
	// Remove apaga registros; identificadores inexistentes são ignorados.
	Remove(table string, recordIDs ...string) error
}

// SortRecords ordena os registros por recordId: numericamente quando os dois
// identificadores comparados são números, lexicograficamente nos demais casos.
// Assim "2" vem antes de "10", como nos templates de referência.
func SortRecords(records []Record) {
	sort.SliceStable(records, func(i, j int) bool {
		a, errA := strconv.ParseUint(records[i].RecordID, 10, 64)
		b, errB := strconv.ParseUint(records[j].RecordID, 10, 64)
		if errA == nil && errB == nil {
			return a < b
		}
		return records[i].RecordID < records[j].RecordID
	})
}

// MemoryDatabase é um [Database] local ao processo, usado nos testes e para
// rodar o CMF sem o banco da Near-RT RIC (controls.db.backend = "memory").
// Os dados se perdem quando o processo termina.
type MemoryDatabase struct {
	mu     sync.RWMutex
	tables map[string]map[string]json.RawMessage
}

// NewMemoryDatabase devolve um MemoryDatabase vazio.
func NewMemoryDatabase() *MemoryDatabase {
	return &MemoryDatabase{tables: make(map[string]map[string]json.RawMessage)}
}

// Store implementa [Database]. O conteúdo é copiado: o chamador pode reutilizar
// o buffer.
func (d *MemoryDatabase) Store(table, recordID string, content json.RawMessage) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, ok := d.tables[table]
	if !ok {
		t = make(map[string]json.RawMessage)
		d.tables[table] = t
	}
	t[recordID] = append(json.RawMessage(nil), content...)
	return nil
}

// FetchAll implementa [Database]. Devolve cópias dos conteúdos.
func (d *MemoryDatabase) FetchAll(table string) ([]Record, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()
	t := d.tables[table]
	out := make([]Record, 0, len(t))
	for id, c := range t {
		out = append(out, Record{RecordID: id, Content: append(json.RawMessage(nil), c...)})
	}
	SortRecords(out)
	return out, nil
}

// Remove implementa [Database].
func (d *MemoryDatabase) Remove(table string, recordIDs ...string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	t := d.tables[table]
	for _, id := range recordIDs {
		delete(t, id)
	}
	return nil
}
