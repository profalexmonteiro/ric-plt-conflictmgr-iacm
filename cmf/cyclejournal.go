package cmf

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
)

const maxCycleJournalRecords = 65536
const maxCycleJournalBytes = 64 << 20

// WithCycleJournalKey sets the HMAC key for the cycle journal. Use a distinct
// key for each coordinator namespace.
func WithCycleJournalKey(key []byte) Option {
	owned := append([]byte(nil), key...)
	return func(f *Framework) { f.cycleKey = owned }
}

type cycleJournalPayload struct {
	Version       int               `json:"version"`
	Configuration [sha256.Size]byte `json:"configuration"`
	Request       *CycleRequest     `json:"request,omitempty"`
	Ack           *CycleAck         `json:"ack,omitempty"`
	Effect        *CycleOperation   `json:"effect,omitempty"`
}

type cycleJournalRecord struct {
	Payload json.RawMessage `json:"payload"`
	MAC     string          `json:"mac"`
}

func (f *Framework) configureJournal(cfg Config) error {
	if len(f.cycleKey) < 32 || len(f.cycleKey) > 64 {
		return errors.New("cycle transport requires a 32–64 byte journal key")
	}
	settings, err := json.Marshal(struct {
		Intent   IntentConfig
		Priority []string
	}{cfg.Intent, cfg.CR.Priority})
	if err != nil {
		return err
	}
	f.cycleConfiguration = sha256.Sum256(settings)
	records, err := f.db.FetchAll(tableCycleOperations)
	if err != nil {
		return fmt.Errorf("read cycle journal: %w", err)
	}
	if len(records) > maxCycleJournalRecords {
		return errors.New("cycle journal is above capacity")
	}
	SortRecords(records)
	for i, r := range records {
		f.cycleJournalBytes += len(r.Content)
		if f.cycleJournalBytes > maxCycleJournalBytes {
			return errors.New("cycle journal is above byte capacity")
		}
		expectedID := cycleJournalID(i + 1)
		if r.RecordID != expectedID {
			return fmt.Errorf("cycle journal sequence gap at %s", expectedID)
		}
		var entry cycleJournalRecord
		if err := json.Unmarshal(r.Content, &entry); err != nil {
			return fmt.Errorf("decode cycle journal %s: %w", expectedID, err)
		}
		received, err := hex.DecodeString(entry.MAC)
		mac := f.cycleMAC(entry.Payload)
		if err != nil || !hmac.Equal(mac[:], received) {
			return fmt.Errorf("cycle journal integrity check failed at %s", expectedID)
		}
		var payload cycleJournalPayload
		if err := json.Unmarshal(entry.Payload, &payload); err != nil || payload.Version != 1 ||
			payload.Configuration != f.cycleConfiguration || (payload.Request == nil) == (payload.Ack == nil) || (payload.Ack == nil) != (payload.Effect == nil) {
			return fmt.Errorf("cycle journal format or configuration mismatch at %s", expectedID)
		}
		f.replayingCycle = true
		if payload.Request != nil {
			if err = validateCycle(*payload.Request); err == nil {
				_, err = f.BeginCycle(*payload.Request)
			}
		} else if f.cycle == nil || f.cycle.current == nil || !reflect.DeepEqual(f.cycle.current.op, *payload.Effect) {
			err = errors.New("acknowledged operation differs from replay")
		} else {
			_, err = f.AcknowledgeCycle(*payload.Ack)
		}
		f.replayingCycle = false
		if err != nil {
			return fmt.Errorf("replay cycle journal %s: %w", expectedID, err)
		}
		f.cycleTail = mac
		f.cycleJournalLen++
	}
	return nil
}

func cycleJournalID(index int) string { return fmt.Sprintf("%016d", index) }

func (f *Framework) cycleMAC(payload []byte) [sha256.Size]byte {
	h := hmac.New(sha256.New, f.cycleKey)
	h.Write(f.cycleTail[:])
	h.Write(payload)
	var result [sha256.Size]byte
	h.Sum(result[:0])
	return result
}

func (f *Framework) appendCycleEvent(req *CycleRequest, ack *CycleAck) error {
	if f.replayingCycle {
		return nil
	}
	if f.cycleJournalLen >= maxCycleJournalRecords {
		return errors.New("cycle journal is at capacity")
	}
	var effect *CycleOperation
	if ack != nil {
		effect = &f.cycle.current.op
	}
	payload, err := json.Marshal(cycleJournalPayload{Version: 1, Configuration: f.cycleConfiguration, Request: req, Ack: ack, Effect: effect})
	if err != nil {
		return err
	}
	mac := f.cycleMAC(payload)
	encoded, err := json.Marshal(cycleJournalRecord{Payload: payload, MAC: hex.EncodeToString(mac[:])})
	if err != nil {
		return err
	}
	if f.cycleJournalBytes+len(encoded) > maxCycleJournalBytes {
		return errors.New("cycle journal is at byte capacity")
	}
	if err := f.db.Store(tableCycleOperations, cycleJournalID(f.cycleJournalLen+1), encoded); err != nil {
		return fmt.Errorf("commit cycle journal: %w", err)
	}
	f.cycleTail = mac
	f.cycleJournalLen++
	f.cycleJournalBytes += len(encoded)
	return nil
}
