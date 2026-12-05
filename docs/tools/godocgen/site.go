// Montagem do site: leitura de um pacote, página HTML completa e índice.

package main

import (
	_ "embed"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"html"
	"os"
	"path/filepath"
	"strings"
)

// styleCSS é a folha de estilo das páginas (claro/escuro automático).
//
//go:embed style.css
var styleCSS string

// siteOptions controla o cabeçalho e os links das páginas HTML, para que as
// mesmas páginas sirvam no site do CM e dentro do site do O-RAN_CMF_NORI.
type siteOptions struct {
	Name string // texto do link do cabeçalho
	CSS  string // caminho da folha de estilo
	Home string // destino do link do cabeçalho
}

// renderPackage documenta o pacote de dir e grava <base>.md e <base>.html.
// Devolve nil para diretórios sem arquivos Go de produção.
func renderPackage(dir, importPath, rel, out string, opts siteOptions) (*pkgInfo, error) {
	fset := token.NewFileSet()
	files, err := parsePackage(fset, dir)
	if err != nil || len(files) == 0 {
		return nil, err
	}
	// AllDecls: o pacote main e os helpers não exportados também interessam a
	// quem mantém o código, não só a quem o importa.
	pkg, err := doc.NewFromFiles(fset, files, importPath, doc.AllDecls)
	if err != nil {
		return nil, err
	}

	base := strings.ReplaceAll(rel, "/", "_")
	if base == "." || base == "" {
		base = pkg.Name
	}
	r := &renderer{pkg: pkg, fset: fset}
	md, frag := r.render(rel)
	if err := os.WriteFile(filepath.Join(out, base+".md"), md, 0o644); err != nil {
		return nil, err
	}
	htm := page("Pacote Go "+pkg.Name, string(frag), opts)
	if err := os.WriteFile(filepath.Join(out, base+".html"), []byte(htm), 0o644); err != nil {
		return nil, err
	}
	return &pkgInfo{
		Name:       pkg.Name,
		ImportPath: importPath,
		Dir:        rel,
		Synopsis:   summary(pkg.Doc),
		File:       base,
	}, nil
}

// parsePackage lê, com comentários, os arquivos .go de produção de dir.
func parsePackage(fset *token.FileSet, dir string) ([]*ast.File, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []*ast.File
	for _, e := range entries {
		n := e.Name()
		if e.IsDir() || !strings.HasSuffix(n, ".go") || strings.HasSuffix(n, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, n), nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, nil
}

// page embrulha um fragmento HTML no modelo comum das páginas.
func page(title, body string, opts siteOptions) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="pt-BR">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s · %s</title>
<link rel="stylesheet" href="%s">
</head>
<body>
<header><a href="%s">%s</a></header>
<main>
%s
</main>
<footer>Gerado a partir dos comentários do código. Não edite à mão: rode o gerador de novo.</footer>
</body>
</html>
`, html.EscapeString(title), html.EscapeString(opts.Name), html.EscapeString(opts.CSS),
		html.EscapeString(opts.Home), html.EscapeString(opts.Name), body)
}

// writeIndex grava index.md, index.html e style.css: a página inicial do site
// do CM, com um resumo de cada pacote.
func writeIndex(out, module string, pkgs []pkgInfo, opts siteOptions) error {
	var md, htm strings.Builder
	const intro = "Referência gerada a partir dos comentários do código. Para a visão geral, a API REST, " +
		"os arquivos CSV e a implantação, veja o README.md do repositório."
	fmt.Fprintf(&md, "# Conflict Manager — documentação de referência\n\n%s\n\n", intro)
	fmt.Fprintf(&md, "Módulo `%s`. Para regenerar: `docs/generate_docs.sh`.\n\n| Pacote | Resumo |\n|---|---|\n", module)
	fmt.Fprintf(&htm, "<h1>Conflict Manager — documentação de referência</h1>\n<p>%s</p>\n", html.EscapeString(intro))
	fmt.Fprintf(&htm, "<p>Módulo <code>%s</code>. Para regenerar: <code>docs/generate_docs.sh</code>.</p>\n", html.EscapeString(module))
	htm.WriteString("<table>\n<tr><th>Pacote</th><th>Resumo</th></tr>\n")
	for _, p := range pkgs {
		syn := strings.ReplaceAll(p.Synopsis, "|", "\\|")
		fmt.Fprintf(&md, "| [%s](%s.md) | %s |\n", p.ImportPath, p.File, syn)
		fmt.Fprintf(&htm, "<tr><td><a href=\"%s.html\">%s</a></td><td>%s</td></tr>\n",
			html.EscapeString(p.File), html.EscapeString(p.ImportPath), html.EscapeString(p.Synopsis))
	}
	htm.WriteString("</table>\n")

	files := map[string]string{
		"index.md":   md.String(),
		"index.html": page("Índice", htm.String(), opts),
		"style.css":  styleCSS,
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(out, name), []byte(content), 0o644); err != nil {
			return err
		}
	}
	return nil
}
