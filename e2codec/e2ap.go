package e2codec

import "fmt"

// AckRequest é o RICcontrolAckRequest (E2AP §9.2.21).
type AckRequest int

// Valores de AckRequest. AckAbsent omite o IE.
const (
	AckAbsent AckRequest = iota - 1
	NoAck
	Ack
)

// ControlRequest são os IEs do E2AP RICcontrolRequest (E2AP §9.1.1.7).
type ControlRequest struct {
	RequestorID   uint16
	InstanceID    uint16
	RANFunctionID uint16 // 0..4095
	CallProcessID []byte // opcional
	Header        []byte // RICcontrolHeader (E2SM)
	Message       []byte // RICcontrolMessage (E2SM)
	AckRequest    AckRequest
}

// IDs de IE e código de procedimento do E2AP.
const (
	procRICcontrol          = 4
	ieRANfunctionID         = 5
	ieRICcallProcessID      = 20
	ieRICcontrolAckRequest  = 21
	ieRICcontrolHeader      = 22
	ieRICcontrolMessage     = 23
	ieRICrequestID          = 29
	criticalityReject       = 0
	criticalityIgnore       = 1
	maxRANFunctionID        = 4095
	maxProtocolIEsInMessage = 65535
)

// EncodeControlRequest codifica a E2AP-PDU initiatingMessage RICcontrolRequest.
func EncodeControlRequest(c ControlRequest) ([]byte, error) {
	if c.RANFunctionID > maxRANFunctionID {
		return nil, fmt.Errorf("e2codec: RAN function ID %d out of range", c.RANFunctionID)
	}
	if len(c.Header) == 0 || len(c.Message) == 0 {
		return nil, fmt.Errorf("e2codec: control header and message are mandatory")
	}
	type ie struct {
		id    uint16
		value []byte
	}
	var ies []ie
	reqID := &writer{}
	reqID.bits(0, 1) // RICrequestID: extensão
	reqID.uint16(c.RequestorID)
	reqID.uint16(c.InstanceID)
	ies = append(ies, ie{ieRICrequestID, reqID.b})
	fn := &writer{}
	fn.uint16(c.RANFunctionID) // INTEGER (0..4095): dois octetos alinhados
	ies = append(ies, ie{ieRANfunctionID, fn.b})
	for _, o := range []struct {
		id uint16
		v  []byte
	}{{ieRICcallProcessID, c.CallProcessID}, {ieRICcontrolHeader, c.Header}, {ieRICcontrolMessage, c.Message}} {
		if o.v == nil {
			continue
		}
		w := &writer{}
		if err := w.octetString(o.v); err != nil {
			return nil, err
		}
		ies = append(ies, ie{o.id, w.b})
	}
	if c.AckRequest == NoAck || c.AckRequest == Ack {
		w := &writer{}
		w.bits(0, 1) // ENUMERATED {noAck, ack, ...}: extensão + 1 bit
		w.bits(uint64(c.AckRequest), 1)
		ies = append(ies, ie{ieRICcontrolAckRequest, w.b})
	}

	body := &writer{}
	body.bits(0, 1) // RICcontrolRequest: extensão
	body.uint16(uint16(len(ies)))
	for _, f := range ies {
		body.uint16(f.id)
		body.bits(criticalityReject, 2)
		if err := body.openType(f.value); err != nil {
			return nil, err
		}
	}

	pdu := &writer{}
	pdu.bits(0, 1) // E2AP-PDU: extensão
	pdu.bits(0, 2) // initiatingMessage
	pdu.octets([]byte{procRICcontrol})
	pdu.bits(criticalityIgnore, 2)
	if err := pdu.openType(body.b); err != nil {
		return nil, err
	}
	return pdu.b, nil
}
