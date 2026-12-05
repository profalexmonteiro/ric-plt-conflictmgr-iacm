// Comando godocgen gera a documentação de referência dos pacotes Go do
// Conflict Manager (ric-plt-conflictmgr) em Markdown e em HTML.
//
// Ele lê apenas o código-fonte (go/parser + go/doc): não compila nada, não
// precisa do RMR nem do módulo xapp-frame, e por isso roda em qualquer
// imagem golang >= 1.19, a primeira com o pacote go/doc/comment, que sabe
// imprimir os comentários de documentação em Markdown e em HTML.
//
// Uso no próprio repositório (site completo, com índice e CSS):
//
//	go run . -root ../../.. -out ../../api -index
//
// Uso pelo repositório O-RAN_CMF_NORI (páginas dentro do site do projeto):
//
//	go run . -root ric-plt-conflictmgr -out docs/api/go \
//	    -site "O-RAN_CMF_NORI · documentação de referência" -css ../style.css -home ../index.html
//
// Para cada pacote encontrado sob -root (fora de vendor/, testdata/,
// diretórios ocultos e submódulos Go com go.mod próprio) são gravados
// <pacote>.md e <pacote>.html, além de packages.json, a lista de pacotes que
// outros geradores podem usar para montar os seus índices.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// modulePrefix é o caminho do módulo seguido de "/": links de documentação
// para pacotes com esse prefixo apontam para as páginas geradas aqui.
var modulePrefix string

// pkgInfo resume um pacote para os índices.
type pkgInfo struct {
	Name       string `json:"name"`
	ImportPath string `json:"import_path"`
	Dir        string `json:"dir"`
	Synopsis   string `json:"synopsis"`
	File       string `json:"file"` // nome base, sem extensão
}

func main() {
	root := flag.String("root", ".", "raiz do módulo Go (onde fica o go.mod)")
	out := flag.String("out", "api", "diretório de saída")
	opts := siteOptions{}
	flag.StringVar(&opts.Name, "site", "Conflict Manager · documentação de referência", "nome do site no cabeçalho das páginas")
	flag.StringVar(&opts.CSS, "css", "style.css", "caminho da folha de estilo, relativo às páginas")
	flag.StringVar(&opts.Home, "home", "index.html", "link do cabeçalho, relativo às páginas")
	index := flag.Bool("index", false, "grava também index.md, index.html e style.css em -out")
	flag.Parse()

	module, err := modulePath(filepath.Join(*root, "go.mod"))
	if err != nil {
		log.Fatal(err)
	}
	modulePrefix = module + "/"
	pkgs, err := generate(*root, *out, module, opts)
	if err != nil {
		log.Fatal(err)
	}
	if *index {
		if err := writeIndex(*out, module, pkgs, opts); err != nil {
			log.Fatal(err)
		}
	}
	log.Printf("%d pacotes documentados em %s", len(pkgs), *out)
}

// generate documenta todos os pacotes sob root e grava packages.json.
func generate(root, out, module string, opts siteOptions) ([]pkgInfo, error) {
	dirs, err := packageDirs(root)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return nil, err
	}
	var pkgs []pkgInfo
	for _, dir := range dirs {
		rel, _ := filepath.Rel(root, dir)
		importPath := module
		if rel != "." {
			importPath = module + "/" + filepath.ToSlash(rel)
		}
		info, err := renderPackage(dir, importPath, filepath.ToSlash(rel), out, opts)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", dir, err)
		}
		if info != nil {
			pkgs = append(pkgs, *info)
		}
	}
	data, _ := json.MarshalIndent(pkgs, "", "  ")
	return pkgs, os.WriteFile(filepath.Join(out, "packages.json"), append(data, '\n'), 0o644)
}

// modulePath devolve o caminho do módulo declarado no go.mod.
func modulePath(gomod string) (string, error) {
	data, err := os.ReadFile(gomod)
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[0] == "module" {
			return f[1], nil
		}
	}
	return "", fmt.Errorf("%s: diretiva module não encontrada", gomod)
}

// packageDirs lista, em ordem, os diretórios com arquivos .go que não são de
// teste. Ignora vendor/, testdata/, diretórios ocultos e módulos aninhados
// (como este próprio gerador), que não fazem parte do módulo documentado.
func packageDirs(root string) ([]string, error) {
	seen := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && skipDir(path, name) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(name, ".go") && !strings.HasSuffix(name, "_test.go") {
			seen[filepath.Dir(path)] = true
		}
		return nil
	})
	dirs := make([]string, 0, len(seen))
	for d := range seen {
		dirs = append(dirs, d)
	}
	sort.Strings(dirs)
	return dirs, err
}

// skipDir informa se um subdiretório fica fora da documentação.
func skipDir(path, name string) bool {
	if name == "vendor" || name == "testdata" || strings.HasPrefix(name, ".") {
		return true
	}
	_, err := os.Stat(filepath.Join(path, "go.mod"))
	return err == nil // módulo aninhado
}
