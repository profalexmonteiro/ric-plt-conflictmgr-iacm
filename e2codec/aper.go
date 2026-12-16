// Package e2codec implementa, em ASN.1 APER (X.691, variante alinhada), o
// subconjunto de E2SM-RC e E2AP de que o Conflict Manager precisa para a E2
// Control API (RICAPI §6.2.3; WP7 do plano de conformidade):
//
//   - decodificar E2SM-RC-ControlMessage-Format1 com RANParameter-ELEMENT de
//     valor inteiro, o formato que os xApps do testbed NORI enviam
//     (e2sm-kpm-rc.asn dos xApps);
//   - codificar a PDU E2AP RICcontrolRequest (E2AP v02.03, procedureCode 4)
//     que a plataforma envia ao E2 Node depois de admitir o controle.
//
// Os vetores de teste foram gerados com o pycrate e as definições ASN.1 dos
// próprios xApps (xapp-*/src/asn1_defs). Estruturas fora desse subconjunto
// (RANParameter-STRUCTURE, RANParameter-LIST, valueOctS, extensões) são
// recusadas com ErrUnsupported: o CM não admite o que não consegue avaliar.
package e2codec

import (
	"errors"
	"fmt"
)

var (
	// ErrMalformed indica bytes que não formam uma codificação APER válida.
	ErrMalformed = errors.New("e2codec: malformed APER encoding")
	// ErrUnsupported indica uma construção válida, mas fora do subconjunto.
	ErrUnsupported = errors.New("e2codec: unsupported E2SM-RC construct")
)

// reader lê bits e octetos alinhados de um buffer APER.
type reader struct {
	b   []byte
	pos int // posição em bits
}

func (r *reader) bits(n int) (uint64, error) {
	if n > 64 || r.pos+n > len(r.b)*8 {
		return 0, ErrMalformed
	}
	var v uint64
	for i := 0; i < n; i++ {
		bit := (r.b[r.pos/8] >> (7 - uint(r.pos%8))) & 1
		v = v<<1 | uint64(bit)
		r.pos++
	}
	return v, nil
}

func (r *reader) align() { r.pos = (r.pos + 7) &^ 7 }

func (r *reader) octets(n int) ([]byte, error) {
	r.align()
	if n < 0 || r.pos/8+n > len(r.b) {
		return nil, ErrMalformed
	}
	out := r.b[r.pos/8 : r.pos/8+n]
	r.pos += 8 * n
	return out, nil
}

// length lê um determinante de comprimento geral (X.691 §11.9.3); fragmentos
// (comprimentos ≥ 16K) não são aceitos.
func (r *reader) length() (int, error) {
	r.align()
	first, err := r.bits(8)
	if err != nil {
		return 0, err
	}
	switch {
	case first&0x80 == 0:
		return int(first), nil
	case first&0xC0 == 0x80:
		second, err := r.bits(8)
		if err != nil {
			return 0, err
		}
		return int(first&0x3F)<<8 | int(second), nil
	}
	return 0, fmt.Errorf("%w: fragmented length", ErrUnsupported)
}

// bigConstrained lê um inteiro restrito de faixa maior que 64K (caso de
// comprimento indefinido, X.691 §11.5.7.4): número de octetos em lenBits
// bits, depois os octetos alinhados.
func (r *reader) bigConstrained(lb uint64, lenBits int) (uint64, error) {
	n, err := r.bits(lenBits)
	if err != nil {
		return 0, err
	}
	raw, err := r.octets(int(n) + 1)
	if err != nil {
		return 0, err
	}
	var v uint64
	for _, c := range raw {
		v = v<<8 | uint64(c)
	}
	return lb + v, nil
}

// unconstrainedInt lê um INTEGER sem restrição (complemento de dois).
func (r *reader) unconstrainedInt() (int64, error) {
	n, err := r.length()
	if err != nil {
		return 0, err
	}
	if n < 1 || n > 8 {
		return 0, fmt.Errorf("%w: integer of %d octets", ErrUnsupported, n)
	}
	raw, err := r.octets(n)
	if err != nil {
		return 0, err
	}
	v := int64(int8(raw[0]))
	for _, c := range raw[1:] {
		v = v<<8 | int64(c)
	}
	return v, nil
}

// writer monta um buffer APER.
type writer struct {
	b   []byte
	pos int
}

func (w *writer) bits(v uint64, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.pos%8 == 0 {
			w.b = append(w.b, 0)
		}
		if v>>uint(i)&1 == 1 {
			w.b[len(w.b)-1] |= 1 << (7 - uint(w.pos%8))
		}
		w.pos++
	}
}

func (w *writer) align() { w.pos = len(w.b) * 8 }

func (w *writer) octets(p []byte) {
	w.align()
	w.b = append(w.b, p...)
	w.pos = len(w.b) * 8
}

// length escreve um determinante de comprimento geral.
func (w *writer) length(n int) error {
	w.align()
	switch {
	case n < 128:
		w.octets([]byte{byte(n)})
	case n < 16384:
		w.octets([]byte{0x80 | byte(n>>8), byte(n)})
	default:
		return fmt.Errorf("%w: length %d needs fragmentation", ErrUnsupported, n)
	}
	return nil
}

func (w *writer) uint16(v uint16) { w.octets([]byte{byte(v >> 8), byte(v)}) }

// openType escreve um valor de tipo aberto: comprimento e octetos.
func (w *writer) openType(p []byte) error {
	if err := w.length(len(p)); err != nil {
		return err
	}
	w.octets(p)
	return nil
}

func (w *writer) octetString(p []byte) error { return w.openType(p) }
