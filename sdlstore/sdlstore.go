// Package sdlstore implementa o banco de dados do CMF ([cmf.Database]) sobre a
// Shared Data Layer (SDL) da Near-RT RIC, isto é, sobre o Redis do dbaas.
//
// Cada tabela do CMF fica no seu próprio namespace SDL, "<prefixo>.<tabela>"
// (por exemplo "conflictmgr.RecentlyChangedParameters"), com uma chave por
// recordId e o conteúdo do registro, em JSON, como valor.
//
// A interface [KV] é satisfeita pelo *xapp.SDLStorage do xapp-frame; por isso
// este pacote não precisa de cgo nem de RMR e pode ser testado com um KV em
// memória.
package sdlstore

import (
	"encoding/json"
	"fmt"

	"conflict-manager/cmf"
)

// defaultPrefix é o prefixo de namespace usado quando nenhum é informado.
const defaultPrefix = "conflictmgr"

// KV é o subconjunto de xapp.SDLStorage usado aqui.
type KV interface {
	Store(namespace string, key string, value interface{}) error
	MRead(namespace string, keys []string) (map[string]interface{}, error)
	ReadAllKeys(namespace string) ([]string, error)
	Delete(namespace string, keys []string) error
}

// Database implementa [cmf.Database] sobre o SDL.
type Database struct {
	kv     KV
	prefix string
}

// New devolve um Database que usa os namespaces "<prefix>.<tabela>". Um prefixo
// vazio vira "conflictmgr".
func New(kv KV, prefix string) *Database {
	if prefix == "" {
		prefix = defaultPrefix
	}
	return &Database{kv: kv, prefix: prefix}
}

// namespace devolve o namespace SDL de uma tabela.
func (d *Database) namespace(table string) string { return d.prefix + "." + table }

// Store implementa [cmf.Database]. O conteúdo é gravado como string JSON.
func (d *Database) Store(table, recordID string, content json.RawMessage) error {
	return d.kv.Store(d.namespace(table), recordID, string(content))
}

// FetchAll implementa [cmf.Database]: lê todas as chaves do namespace e os
// valores numa única leitura múltipla (MRead). Chaves apagadas entre as duas
// leituras são ignoradas; valores de tipo inesperado ou JSON inválido são erro.
func (d *Database) FetchAll(table string) ([]cmf.Record, error) {
	ns := d.namespace(table)
	keys, err := d.kv.ReadAllKeys(ns)
	if err != nil {
		return nil, err
	}
	if len(keys) == 0 {
		return []cmf.Record{}, nil
	}
	vals, err := d.kv.MRead(ns, keys)
	if err != nil {
		return nil, err
	}
	out := make([]cmf.Record, 0, len(vals))
	for _, k := range keys {
		v, ok := vals[k]
		if !ok || v == nil {
			continue // apagada por outro cliente entre ReadAllKeys e MRead
		}
		raw, err := jsonBytes(ns, k, v)
		if err != nil {
			return nil, err
		}
		out = append(out, cmf.Record{RecordID: k, Content: json.RawMessage(raw)})
	}
	cmf.SortRecords(out)
	return out, nil
}

// jsonBytes extrai o JSON de um valor lido do SDL (string ou []byte) e
// confere que ele é válido.
func jsonBytes(ns, key string, v interface{}) ([]byte, error) {
	var raw []byte
	switch x := v.(type) {
	case string:
		raw = []byte(x)
	case []byte:
		raw = x
	default:
		return nil, fmt.Errorf("SDL %s/%s: unexpected value type %T", ns, key, v)
	}
	if !json.Valid(raw) {
		return nil, fmt.Errorf("SDL %s/%s: invalid JSON", ns, key)
	}
	return raw, nil
}

// Remove implementa [cmf.Database]. Sem ids, não acessa o SDL.
func (d *Database) Remove(table string, recordIDs ...string) error {
	if len(recordIDs) == 0 {
		return nil
	}
	return d.kv.Delete(d.namespace(table), recordIDs)
}
