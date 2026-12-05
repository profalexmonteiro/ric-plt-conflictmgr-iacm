# Pacote sdlstore

`import "conflict-manager/sdlstore"` — diretório `ric-plt-conflictmgr/sdlstore`

**Sumário:** [Visão geral](#visao-geral) · [jsonBytes](#jsonBytes) · [Database](#Database) · [KV](#KV)

## <a id="visao-geral"></a>Visão geral

Package sdlstore implementa o banco de dados do CMF ([cmf.Database](cmf.md#Database)) sobre a Shared Data Layer (SDL) da Near-RT RIC, isto é, sobre o Redis do dbaas.

Cada tabela do CMF fica no seu próprio namespace SDL, "\<prefixo>.\<tabela>" (por exemplo "conflictmgr.RecentlyChangedParameters"), com uma chave por recordId e o conteúdo do registro, em JSON, como valor.

A interface [KV](#KV) é satisfeita pelo \*xapp.SDLStorage do xapp-frame; por isso este pacote não precisa de cgo nem de RMR e pode ser testado com um KV em memória.


## <a id="valores-1"></a>Constantes

<a id="defaultPrefix"></a>

```go
const defaultPrefix = "conflictmgr"
```

defaultPrefix é o prefixo de namespace usado quando nenhum é informado.


## <a id="funcoes"></a>Funções


### <a id="jsonBytes"></a>func jsonBytes

```go
func jsonBytes(ns, key string, v interface{}) ([]byte, error)
```

jsonBytes extrai o JSON de um valor lido do SDL (string ou \[]byte) e confere que ele é válido.


## <a id="tipos"></a>Tipos


### <a id="Database"></a>type Database

```go
type Database struct {
	kv     KV
	prefix string
}
```

Database implementa [cmf.Database](cmf.md#Database) sobre o SDL.


#### <a id="New"></a>func New

```go
func New(kv KV, prefix string) *Database
```

New devolve um Database que usa os namespaces "\<prefix>.\<tabela>". Um prefixo vazio vira "conflictmgr".


#### <a id="Database.FetchAll"></a>func Database.FetchAll

```go
func (d *Database) FetchAll(table string) ([]cmf.Record, error)
```

FetchAll implementa [cmf.Database](cmf.md#Database): lê todas as chaves do namespace e os valores numa única leitura múltipla (MRead). Chaves apagadas entre as duas leituras são ignoradas; valores de tipo inesperado ou JSON inválido são erro.


#### <a id="Database.Remove"></a>func Database.Remove

```go
func (d *Database) Remove(table string, recordIDs ...string) error
```

Remove implementa [cmf.Database](cmf.md#Database). Sem ids, não acessa o SDL.


#### <a id="Database.Store"></a>func Database.Store

```go
func (d *Database) Store(table, recordID string, content json.RawMessage) error
```

Store implementa [cmf.Database](cmf.md#Database). O conteúdo é gravado como string JSON.


#### <a id="Database.namespace"></a>func Database.namespace

```go
func (d *Database) namespace(table string) string
```

namespace devolve o namespace SDL de uma tabela.


### <a id="KV"></a>type KV

```go
type KV interface {
	Store(namespace string, key string, value interface{}) error
	MRead(namespace string, keys []string) (map[string]interface{}, error)
	ReadAllKeys(namespace string) ([]string, error)
	Delete(namespace string, keys []string) error
}
```

KV é o subconjunto de xapp.SDLStorage usado aqui.


---
Arquivos: `sdlstore.go`
