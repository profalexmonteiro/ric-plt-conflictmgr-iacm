// Renderização de um pacote: as mesmas seções, na mesma ordem, em Markdown e em HTML.

package main

import (
	"bytes"
	"fmt"
	"go/doc"
	"go/doc/comment"
	"go/format"
	"go/token"
	"html"
	"path/filepath"
	"strings"
)

// renderer escreve um pacote ao mesmo tempo em Markdown e em HTML, para que
// as duas saídas tenham sempre as mesmas seções, na mesma ordem.
type renderer struct {
	pkg  *doc.Package
	fset *token.FileSet
	md   bytes.Buffer
	htm  bytes.Buffer
	nval int // contador para âncoras únicas dos blocos de const/var
}

// docMarkdown e docHTML convertem um comentário de documentação usando o
// parser do próprio pacote, que resolve links como [Framework] para âncoras.
func (r *renderer) docMarkdown(text string) string {
	p := r.pkg.Printer()
	p.HeadingLevel = 4
	p.DocLinkURL = func(l *comment.DocLink) string { return docLinkURL(l, ".md") }
	// Sem IDs {#hdr-...}: o GitHub e o GitLab os mostrariam como texto.
	p.HeadingID = func(*comment.Heading) string { return "" }
	return string(p.Markdown(r.pkg.Parser().Parse(text)))
}

func (r *renderer) docHTML(text string) string {
	p := r.pkg.Printer()
	p.HeadingLevel = 4
	p.DocLinkURL = func(l *comment.DocLink) string { return docLinkURL(l, ".html") }
	return string(p.HTML(r.pkg.Parser().Parse(text)))
}

// docLinkURL aponta links locais para a âncora da declaração e links de
// outros pacotes para o pkg.go.dev (os pacotes do próprio módulo não estão
// lá; para eles usa-se a página gerada ao lado, com a extensão ext).
func docLinkURL(link *comment.DocLink, ext string) string {
	name := link.Name
	if link.Recv != "" {
		name = link.Recv + "." + name
	}
	if link.ImportPath == "" {
		return "#" + name
	}
	if strings.HasPrefix(link.ImportPath, modulePrefix) {
		page := strings.ReplaceAll(strings.TrimPrefix(link.ImportPath, modulePrefix), "/", "_")
		if name == "" {
			return page + ext
		}
		return page + ext + "#" + name
	}
	u := "https://pkg.go.dev/" + link.ImportPath
	if name != "" {
		u += "#" + name
	}
	return u
}

// source imprime uma declaração Go formatada (sem corpo de função: o go/doc
// já o remove).
func (r *renderer) source(node any) string {
	var b bytes.Buffer
	if err := format.Node(&b, r.fset, node); err != nil {
		return fmt.Sprintf("/* erro ao formatar: %v */", err)
	}
	return b.String()
}

func (r *renderer) heading(level int, id, text string) {
	fmt.Fprintf(&r.md, "\n%s <a id=\"%s\"></a>%s\n\n", strings.Repeat("#", level), id, text)
	fmt.Fprintf(&r.htm, "<h%d id=\"%s\">%s</h%d>\n", level, html.EscapeString(id), html.EscapeString(text), level)
}

func (r *renderer) code(src string) {
	fmt.Fprintf(&r.md, "```go\n%s\n```\n\n", src)
	fmt.Fprintf(&r.htm, "<pre><code class=\"go\">%s</code></pre>\n", html.EscapeString(src))
}

func (r *renderer) text(docText string) {
	if strings.TrimSpace(docText) == "" {
		return
	}
	r.md.WriteString(r.docMarkdown(docText))
	r.md.WriteString("\n")
	r.htm.WriteString(r.docHTML(docText))
}

func (r *renderer) values(title string, vals []*doc.Value, level int) {
	if len(vals) == 0 {
		return
	}
	r.nval++
	r.heading(level, fmt.Sprintf("valores-%d", r.nval), title)
	for _, v := range vals {
		// Uma âncora por nome declarado, para os links [ModePriority] etc.
		for _, n := range v.Names {
			fmt.Fprintf(&r.md, "<a id=\"%s\"></a>", n)
			fmt.Fprintf(&r.htm, "<a id=\"%s\"></a>", html.EscapeString(n))
		}
		r.md.WriteString("\n\n")
		r.code(r.source(v.Decl))
		r.text(v.Doc)
	}
}

func (r *renderer) funcs(fns []*doc.Func, level int, recv string) {
	for _, f := range fns {
		id := f.Name
		if recv != "" {
			id = recv + "." + f.Name
		}
		label := "func " + id
		r.heading(level, id, label)
		r.code(r.source(f.Decl))
		r.text(f.Doc)
	}
}

// render produz as duas saídas do pacote.
func (r *renderer) render(rel string) ([]byte, []byte) {
	p := r.pkg
	title := "Pacote " + p.Name
	fmt.Fprintf(&r.md, "# %s\n\n`import \"%s\"` — diretório `ric-plt-conflictmgr/%s`\n\n", title, p.ImportPath, rel)
	fmt.Fprintf(&r.htm, "<h1>%s</h1>\n<p><code>import &quot;%s&quot;</code> — diretório <code>ric-plt-conflictmgr/%s</code></p>\n",
		html.EscapeString(title), html.EscapeString(p.ImportPath), html.EscapeString(rel))

	// Sumário: tipos e funções com links para as âncoras.
	r.md.WriteString("**Sumário:** [Visão geral](#visao-geral)")
	r.htm.WriteString("<nav class=\"toc\"><strong>Sumário:</strong> <a href=\"#visao-geral\">Visão geral</a>")
	for _, f := range p.Funcs {
		fmt.Fprintf(&r.md, " · [%s](#%s)", f.Name, f.Name)
		fmt.Fprintf(&r.htm, " · <a href=\"#%s\">%s</a>", f.Name, f.Name)
	}
	for _, t := range p.Types {
		fmt.Fprintf(&r.md, " · [%s](#%s)", t.Name, t.Name)
		fmt.Fprintf(&r.htm, " · <a href=\"#%s\">%s</a>", t.Name, t.Name)
	}
	r.md.WriteString("\n")
	r.htm.WriteString("</nav>\n")

	r.heading(2, "visao-geral", "Visão geral")
	r.text(p.Doc)

	r.values("Constantes", p.Consts, 2)
	r.values("Variáveis", p.Vars, 2)
	if len(p.Funcs) > 0 {
		r.heading(2, "funcoes", "Funções")
		r.funcs(p.Funcs, 3, "")
	}
	if len(p.Types) > 0 {
		r.heading(2, "tipos", "Tipos")
	}
	for _, t := range p.Types {
		r.heading(3, t.Name, "type "+t.Name)
		r.code(r.source(t.Decl))
		r.text(t.Doc)
		r.values("Constantes de "+t.Name, t.Consts, 4)
		r.values("Variáveis de "+t.Name, t.Vars, 4)
		r.funcs(t.Funcs, 4, "")
		r.funcs(t.Methods, 4, t.Name)
	}

	files := make([]string, 0, len(p.Filenames))
	for _, f := range p.Filenames {
		files = append(files, filepath.Base(f))
	}
	fmt.Fprintf(&r.md, "\n---\nArquivos: %s\n", "`"+strings.Join(files, "`, `")+"`")
	fmt.Fprintf(&r.htm, "<hr><p class=\"files\">Arquivos: <code>%s</code></p>\n", html.EscapeString(strings.Join(files, ", ")))
	return r.md.Bytes(), r.htm.Bytes()
}

// summary devolve o primeiro parágrafo da documentação do pacote numa linha.
// (doc.Synopsis corta na primeira frase e tropeça em abreviações como "dez.")
func summary(text string) string {
	first := strings.SplitN(strings.TrimSpace(text), "\n\n", 2)[0]
	return strings.Join(strings.Fields(first), " ")
}
