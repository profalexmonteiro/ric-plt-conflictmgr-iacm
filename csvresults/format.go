// Formatação de números e aritmética dos KPIs dos resultados de referência.
//
// Os CSVs do repositório suplementar de Adamczyk & Kliks
// (https://github.com/czezy/O-RAN_CMF_CM2023, simulation_results/) foram
// escritos por um simulador em Python: os números reais são strings de
// repr() do Python ("1.0", "0.08", "17.140000000000107", "nan") e os KPIs da
// rede vêm dos valores por BS com uma ordem de soma específica. As funções
// abaixo reproduzem as duas coisas, para que as mesmas entradas gerem arquivos
// idênticos byte a byte (verificado contra os 78 arquivos de referência, ver
// results_test.go).

package csvresults

import (
	"math"
	"strconv"
	"strings"
)

// PyFloat formata v como o repr(float) do Python: o menor número de dígitos
// que reconstrói o valor exato; notação fixa para 1e-4 <= |v| < 1e16, com
// ".0" para valores inteiros; notação científica ("1e-05", "1.5e+16") fora
// dessa faixa; e "nan", "inf", "-inf".
func PyFloat(v float64) string {
	switch {
	case math.IsNaN(v):
		return "nan"
	case math.IsInf(v, 1):
		return "inf"
	case math.IsInf(v, -1):
		return "-inf"
	}
	if v == 0 {
		if math.Signbit(v) {
			return "-0.0"
		}
		return "0.0"
	}
	e := strconv.FormatFloat(v, 'e', -1, 64)
	exp, _ := strconv.Atoi(e[strings.IndexByte(e, 'e')+1:])
	if exp < -4 || exp >= 16 {
		// Aqui Go e Python concordam: expoente com pelo menos dois dígitos e sinal.
		return e
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.ContainsRune(s, '.') {
		s += ".0"
	}
	return s
}

// numpyMean é o numpy.mean de um vetor float64: a soma por pares do numpy
// (8 acumuladores, blocos de 128) dividida pelo número de elementos. É assim
// que os arquivos "avail" de referência fazem a média da disponibilidade das BSs.
// A ordem das somas importa: com outra ordem o último dígito pode mudar.
func numpyMean(a []float64) float64 {
	if len(a) == 0 {
		return math.NaN()
	}
	return pairwiseSum(a) / float64(len(a))
}

// pairwiseSum reproduz o pairwise_sum do numpy
// (numpy/core/src/umath/loops_utils.h):
//   - menos de 8 elementos: soma simples, partindo de -0.0;
//   - até 128: 8 somas parciais intercaladas, combinadas em árvore;
//   - acima: divide ao meio (em múltiplo de 8) e soma as duas metades.
func pairwiseSum(a []float64) float64 {
	n := len(a)
	switch {
	case n < 8:
		res := math.Copysign(0, -1)
		for _, x := range a {
			res += x
		}
		return res
	case n <= 128:
		var r [8]float64
		copy(r[:], a[:8])
		i := 8
		for ; i < n-n%8; i += 8 {
			for k := 0; k < 8; k++ {
				r[k] += a[i+k]
			}
		}
		res := ((r[0] + r[1]) + (r[2] + r[3])) + ((r[4] + r[5]) + (r[6] + r[7]))
		for ; i < n; i++ {
			res += a[i]
		}
		return res
	default:
		half := n / 2
		half -= half % 8
		return pairwiseSum(a[:half]) + pairwiseSum(a[half:])
	}
}

// jainIndex é a "lb ratio" dos resultados de referência: o índice de justiça
// de Jain, (soma x)^2 / (n * soma x^2), das cargas das BSs (carga = 1 -
// disponibilidade), com somas simples da esquerda para a direita. Vale 1
// quando todas as cargas são iguais e cai quando a carga se concentra em
// poucas BSs. Com todas as cargas zero o resultado é nan (0/0), como nos arquivos.
func jainIndex(loads []float64) float64 {
	if len(loads) == 0 {
		return math.NaN()
	}
	sum, sumSq := 0.0, 0.0
	for _, x := range loads {
		sum += x
	}
	for _, x := range loads {
		sumSq += x * x
	}
	return sum * sum / (float64(len(loads)) * sumSq)
}

// meanOf é a média simples da esquerda para a direita; nan para lista vazia.
func meanOf(v []float64) float64 {
	if len(v) == 0 {
		return math.NaN()
	}
	s := 0.0
	for _, x := range v {
		s += x
	}
	return s / float64(len(v))
}
