package e2codec

import (
	"errors"
	"fmt"
)

// ErrNotControlResponse indica uma E2AP-PDU válida que não é RIC CONTROL
// ACKNOWLEDGE nem RIC CONTROL FAILURE.
var ErrNotControlResponse = errors.New("e2codec: not a RIC control acknowledge or failure")

// Grupos do Cause do E2AP (E2AP §9.2.1), na ordem do CHOICE.
const (
	CauseRICrequest = iota
	CauseRICservice
	CauseE2node
	CauseTransport
	CauseProtocol
	CauseMisc
)

// causeRoots é o número de valores raiz de cada ENUMERATED do Cause
// (e2ap-v02.03): ricRequest 14, ricService 3, e2Node 1, transport 2,
// protocol 7, misc 4.
var causeRoots = [...]int{14, 3, 1, 2, 7, 4}

// Cause é o Cause E2AP de um RIC CONTROL FAILURE. Value é o índice no
// ENUMERATED do grupo; -1 para um valor de extensão.
type Cause struct {
	Group int
	Value int
}

// ControlResponse é a resposta do E2 Node ao RIC Control (E2AP §9.1.1.8 e
// §9.1.1.9). Cause só existe em uma falha.
type ControlResponse struct {
	Success       bool
	RequestorID   uint16
	InstanceID    uint16
	RANFunctionID uint16
	CallProcessID []byte // opcional
	Outcome       []byte // RICcontrolOutcome, opcional
	Cause         *Cause
}

const (
	ieCause             = 1
	ieRICcontrolOutcome = 32
)

// DecodeControlResponse decodifica uma E2AP-PDU successfulOutcome
// RICcontrolAcknowledge ou unsuccessfulOutcome RICcontrolFailure. IEs
// desconhecidos (CriticalityDiagnostics, extensões) são ignorados.
func DecodeControlResponse(b []byte) (ControlResponse, error) {
	var resp ControlResponse
	r := &reader{b: b}
	ext, err := r.bits(1)
	if err != nil {
		return resp, err
	}
	if ext != 0 {
		return resp, fmt.Errorf("%w: E2AP-PDU extension", ErrUnsupported)
	}
	choice, err := r.bits(2)
	if err != nil {
		return resp, err
	}
	switch choice {
	case 1:
		resp.Success = true
	case 2:
	default:
		return resp, ErrNotControlResponse
	}
	proc, err := r.octets(1)
	if err != nil {
		return resp, err
	}
	if proc[0] != procRICcontrol {
		return resp, ErrNotControlResponse
	}
	if _, err := r.bits(2); err != nil { // criticality
		return resp, err
	}
	body, err := r.openType()
	if err != nil {
		return resp, err
	}

	br := &reader{b: body}
	if ext, err = br.bits(1); err != nil {
		return resp, err
	}
	if ext != 0 {
		return resp, fmt.Errorf("%w: message extension", ErrUnsupported)
	}
	n, err := br.uint16()
	if err != nil {
		return resp, err
	}
	var haveReqID, haveFunc bool
	for i := 0; i < int(n); i++ {
		id, err := br.uint16()
		if err != nil {
			return resp, err
		}
		if _, err := br.bits(2); err != nil { // criticality
			return resp, err
		}
		value, err := br.openType()
		if err != nil {
			return resp, err
		}
		vr := &reader{b: value}
		switch id {
		case ieRICrequestID:
			if ext, err = vr.bits(1); err != nil {
				return resp, err
			}
			if ext != 0 {
				return resp, fmt.Errorf("%w: RICrequestID extension", ErrUnsupported)
			}
			if resp.RequestorID, err = vr.uint16(); err != nil {
				return resp, err
			}
			if resp.InstanceID, err = vr.uint16(); err != nil {
				return resp, err
			}
			haveReqID = true
		case ieRANfunctionID:
			if resp.RANFunctionID, err = vr.uint16(); err != nil {
				return resp, err
			}
			if resp.RANFunctionID > maxRANFunctionID {
				return resp, ErrMalformed
			}
			haveFunc = true
		case ieRICcallProcessID:
			if resp.CallProcessID, err = vr.openType(); err != nil {
				return resp, err
			}
		case ieRICcontrolOutcome:
			if resp.Outcome, err = vr.openType(); err != nil {
				return resp, err
			}
		case ieCause:
			if resp.Success {
				continue
			}
			c, err := decodeCause(vr)
			if err != nil {
				return resp, err
			}
			resp.Cause = &c
		}
	}
	if !haveReqID || !haveFunc {
		return resp, fmt.Errorf("%w: RICrequestID and RANfunctionID are mandatory", ErrMalformed)
	}
	if !resp.Success && resp.Cause == nil {
		return resp, fmt.Errorf("%w: RIC control failure without cause", ErrMalformed)
	}
	return resp, nil
}

func decodeCause(r *reader) (Cause, error) {
	ext, err := r.bits(1)
	if err != nil {
		return Cause{}, err
	}
	if ext != 0 {
		return Cause{}, fmt.Errorf("%w: Cause extension", ErrUnsupported)
	}
	g, err := r.bits(3)
	if err != nil {
		return Cause{}, err
	}
	if int(g) >= len(causeRoots) {
		return Cause{}, ErrMalformed
	}
	c := Cause{Group: int(g)}
	if ext, err = r.bits(1); err != nil {
		return Cause{}, err
	}
	if ext != 0 {
		c.Value = -1
		return c, nil
	}
	roots := causeRoots[g]
	width := 0
	for 1<<uint(width) < roots {
		width++
	}
	v, err := r.bits(width)
	if err != nil {
		return Cause{}, err
	}
	if int(v) >= roots {
		return Cause{}, ErrMalformed
	}
	c.Value = int(v)
	return c, nil
}

// uint16 lê um INTEGER (0..65535) ou (0..4095): dois octetos alinhados.
func (r *reader) uint16() (uint16, error) {
	b, err := r.octets(2)
	if err != nil {
		return 0, err
	}
	return uint16(b[0])<<8 | uint16(b[1]), nil
}

// openType lê um valor de tipo aberto (ou OCTET STRING sem restrição):
// comprimento e octetos.
func (r *reader) openType() ([]byte, error) {
	n, err := r.length()
	if err != nil {
		return nil, err
	}
	return r.octets(n)
}
