package e2codec

import "fmt"

// RANParameter é um RANParameter-Item com RANParameter-ELEMENT inteiro.
type RANParameter struct {
	ID      uint64
	KeyFlag bool
	Value   int64
}

// MaxRANParameters limita os itens decodificados de uma mensagem.
const MaxRANParameters = 64

// DecodeRCControlMessage decodifica E2SM-RC-ControlMessage (escolha
// controlMessage-Format1) e devolve os parâmetros da ranParameters-List.
//
//	E2SM-RC-ControlMessage ::= CHOICE { controlMessage-Format1 ..., ... }
//	E2SM-RC-ControlMessage-Format1 ::= SEQUENCE {
//	    ranParameters-List SEQUENCE (SIZE(1..maxnoofAssociatedRANInfo)) OF RANParameter-Item OPTIONAL, ... }
//	RANParameter-Item ::= SEQUENCE { ranParameterItem-ID INTEGER (0..4294967295),
//	    ranParameterItem-valueType RANParameter-ValueType, ... }
//	RANParameter-ValueType ::= CHOICE { ranParameter-Element, ranParameter-Structure, ranParameter-List, ... }
//	RANParameter-ELEMENT ::= SEQUENCE { keyFlag BOOLEAN, ranParameter-Value RANParameter-Value, ... }
//	RANParameter-Value ::= CHOICE { valueInt INTEGER, valueOctS OCTET STRING, ... }
func DecodeRCControlMessage(b []byte) ([]RANParameter, error) {
	r := &reader{b: b}
	ext, err := r.bits(1) // CHOICE: extensão (índice de 0 bits: uma só raiz)
	if err != nil {
		return nil, err
	}
	if ext != 0 {
		return nil, fmt.Errorf("%w: control message format extension", ErrUnsupported)
	}
	hdr, err := r.bits(2) // Format1: bit de extensão e bitmap do OPTIONAL
	if err != nil {
		return nil, err
	}
	if hdr&2 != 0 {
		return nil, fmt.Errorf("%w: Format1 extension additions", ErrUnsupported)
	}
	if hdr&1 == 0 {
		return nil, fmt.Errorf("%w: empty ranParameters-List", ErrMalformed)
	}
	n, err := r.length() // SIZE(1..2^32-1): ub >= 64K, determinante geral
	if err != nil {
		return nil, err
	}
	if n < 1 || n > MaxRANParameters {
		return nil, fmt.Errorf("%w: %d RAN parameters", ErrUnsupported, n)
	}
	out := make([]RANParameter, 0, n)
	for i := 0; i < n; i++ {
		p, err := decodeRANParameterItem(r)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		out = append(out, p)
	}
	if rest := len(b)*8 - r.pos; rest >= 8 {
		return nil, fmt.Errorf("%w: %d trailing bits", ErrMalformed, rest)
	}
	return out, nil
}

func decodeRANParameterItem(r *reader) (RANParameter, error) {
	var p RANParameter
	if ext, err := r.bits(1); err != nil || ext != 0 {
		return p, unsupportedOr(err, "RANParameter-Item extension")
	}
	id, err := r.bigConstrained(0, 2) // INTEGER (0..4294967295): 1 a 4 octetos
	if err != nil {
		return p, err
	}
	p.ID = id
	// ValueType: extensão + índice de 2 bits; ELEMENT: extensão + keyFlag;
	// Value: extensão + índice de 1 bit.
	head, err := r.bits(7)
	if err != nil {
		return p, err
	}
	if head>>6 != 0 || (head>>4)&3 != 0 {
		return p, fmt.Errorf("%w: only ranParameter-Element is supported", ErrUnsupported)
	}
	if (head>>3)&1 != 0 {
		return p, fmt.Errorf("%w: RANParameter-ELEMENT extension", ErrUnsupported)
	}
	p.KeyFlag = (head>>2)&1 == 1
	if head&3 != 0 {
		return p, fmt.Errorf("%w: only valueInt is supported", ErrUnsupported)
	}
	if p.Value, err = r.unconstrainedInt(); err != nil {
		return p, err
	}
	return p, nil
}

func unsupportedOr(err error, what string) error {
	if err != nil {
		return err
	}
	return fmt.Errorf("%w: %s", ErrUnsupported, what)
}

// EncodeRCControlMessage codifica E2SM-RC-ControlMessage-Format1 com um
// RANParameter-ELEMENT inteiro por parâmetro (a codificação dos xApps NORI).
func EncodeRCControlMessage(params []RANParameter) ([]byte, error) {
	if len(params) == 0 || len(params) > MaxRANParameters {
		return nil, fmt.Errorf("%w: 1 to %d parameters", ErrUnsupported, MaxRANParameters)
	}
	w := &writer{}
	w.bits(0b001, 3) // CHOICE sem extensão; Format1 sem extensão; lista presente
	if err := w.length(len(params)); err != nil {
		return nil, err
	}
	for _, p := range params {
		if p.ID > 0xFFFFFFFF {
			return nil, fmt.Errorf("%w: RAN parameter ID %d", ErrUnsupported, p.ID)
		}
		id := minimalUnsigned(p.ID)
		w.bits(0, 1) // RANParameter-Item: extensão
		w.bits(uint64(len(id)-1), 2)
		w.octets(id)
		key := uint64(0)
		if p.KeyFlag {
			key = 1
		}
		// ValueType ext+índice 00, ELEMENT ext, keyFlag, Value ext+índice 0.
		w.bits(key<<2, 7)
		v := minimalSigned(p.Value)
		if err := w.length(len(v)); err != nil {
			return nil, err
		}
		w.octets(v)
	}
	return w.b, nil
}

func minimalUnsigned(v uint64) []byte {
	out := []byte{byte(v)}
	for v >>= 8; v > 0; v >>= 8 {
		out = append([]byte{byte(v)}, out...)
	}
	return out
}

func minimalSigned(v int64) []byte {
	out := []byte{byte(v)}
	for {
		next := v >> 8
		if (next == 0 && out[0]&0x80 == 0) || (next == -1 && out[0]&0x80 != 0) {
			return out
		}
		v = next
		out = append([]byte{byte(v)}, out...)
	}
}
