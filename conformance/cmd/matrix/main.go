// Comando matrix: lê a saída de `go test -json` na entrada padrão e escreve a
// matriz de conformidade (Markdown) na saída padrão. Sai com código 1 se algum
// item de TS com teste falhou ou ficou sem resultado.
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"conflict-manager/conformance"
)

const module = "conflict-manager/"

type event struct {
	Action  string
	Package string
	Test    string
}

func main() {
	results := map[string]string{} // "pkg.Test" -> pass/fail/skip
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var e event
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Test == "" || strings.Contains(e.Test, "/") {
			continue
		}
		switch e.Action {
		case "pass", "fail", "skip":
			results[strings.TrimPrefix(e.Package, module)+"."+e.Test] = e.Action
		}
	}
	failed := false
	var b strings.Builder
	fmt.Fprintf(&b, "# Matriz de conformidade do IACM\n\nGerada por `conformance/run.sh` em %s a partir de `go test -json ./...`.\n",
		time.Now().UTC().Format("2006-01-02 15:04 UTC"))
	b.WriteString("Não edite à mão: o catálogo fica em `conformance/catalog.go`.\n\n")
	b.WriteString("Legenda: 🟢 atende/adotada · 🟡 parcial · 🔴 não atende, não conformidade conhecida ou não adotada · ⚪ não se aplica\n")
	counts := map[string]int{}
	for _, kind := range []conformance.Kind{conformance.TS, conformance.TR} {
		if kind == conformance.TS {
			b.WriteString("\n## Conformidade (TS)\n\nSó um item com todos os testes aprovados nesta execução é \"atende\". Justificativa não torna um item conforme.\n\n")
		} else {
			b.WriteString("\n## Alinhamento (TR, informativos)\n\nUm TR não cria requisito: aqui se registra se a solução foi adotada.\n\n")
		}
		b.WriteString("| Item | Documento | Ref. | O que se verifica | WP | Situação | Evidência / observação |\n|---|---|---|---|---|---|---|\n")
		for _, it := range conformance.Catalog {
			if it.Kind != kind {
				continue
			}
			status, evidence := evaluate(it, results)
			if kind == conformance.TS && strings.HasPrefix(status, "🔴 não atende") {
				failed = true
			}
			counts[string(kind)+" "+status]++
			fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n", it.ID, it.Doc, it.Ref, it.Title, it.WP, status, evidence)
		}
	}
	b.WriteString("\n## Resumo\n\n")
	for _, k := range sortedKeys(counts) {
		fmt.Fprintf(&b, "- %s: %d\n", k, counts[k])
	}
	fmt.Print(b.String())
	if failed {
		os.Exit(1)
	}
}

func evaluate(it conformance.Item, results map[string]string) (string, string) {
	var ev []string
	pass, fail, missing, skipped := 0, 0, 0, 0
	for _, t := range it.Tests {
		switch results[t] {
		case "pass":
			pass++
			ev = append(ev, "`"+t+"` ✔")
		case "fail":
			fail++
			ev = append(ev, "`"+t+"` ✘")
		case "skip":
			// Teste que depende do cluster (IACM_CLUSTER_CHECK=1): sem ele, o
			// item fica com a situação declarada.
			skipped++
			ev = append(ev, "`"+t+"` (pulado: rode com IACM_CLUSTER_CHECK=1 no cluster)")
		default:
			missing++
			ev = append(ev, "`"+t+"` (sem resultado)")
		}
	}
	if it.Note != "" {
		ev = append(ev, it.Note)
	}
	evidence := strings.ReplaceAll(strings.Join(ev, "; "), "|", "\\|")
	if it.Kind == conformance.TS {
		switch {
		case len(it.Tests) == 0:
			return declared(it.Declared), evidence
		case fail > 0:
			return "🔴 não atende (teste falhou)", evidence
		case missing > 0:
			return "🔴 não atende (sem resultado)", evidence
		case skipped > 0 && it.Cluster:
			return declared(it.Declared), evidence
		case skipped > 0:
			return "🔴 não atende (teste pulado)", evidence
		}
		return "🟢 atende", evidence
	}
	if fail > 0 || missing > 0 || skipped > 0 {
		return declared(it.Declared) + " ⚠ teste não aprovado", evidence
	}
	return declared(it.Declared), evidence
}

func declared(d conformance.Declared) string {
	switch d {
	case conformance.Adopted:
		return "🟢 " + string(d)
	case conformance.Partial:
		return "🟡 " + string(d)
	case conformance.NotApplicable:
		return "⚪ " + string(d)
	}
	return "🔴 " + string(d)
}

func sortedKeys(m map[string]int) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}
