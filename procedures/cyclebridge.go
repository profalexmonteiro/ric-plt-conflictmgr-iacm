package procedures

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"conflict-manager/cmf"
)

// CycleActuator executes gateway effects idempotently by operation ID.
// Apply groups are atomic. Rollback compares the installed revision and value.
// Uncertain effects remain pending until the actuator reconciles the outcome.
type CycleActuator interface {
	Execute(context.Context, cmf.CycleOperation) (outcome string, previous []cmf.ControlValue, err error)
}

// CycleBridge drives the HTTP protocol using the caller's mTLS client.
type CycleBridge struct {
	client   *http.Client
	endpoint string
	actuator CycleActuator
}

// NewCycleBridge creates a gateway driver for the authenticated CMF origin.
func NewCycleBridge(endpoint string, client *http.Client, actuator CycleActuator) (*CycleBridge, error) {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		(u.Path != "" && u.Path != "/") || client == nil || actuator == nil {
		return nil, errors.New("cycle bridge requires an HTTPS origin, mTLS client and actuator")
	}
	safeClient := *client
	safeClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &CycleBridge{client: &safeClient, endpoint: strings.TrimRight(endpoint, "/"), actuator: actuator}, nil
}

// Run executes a sealed cycle. Resending the exact input after an error
// resumes at the pending operation or returns the completed status.
func (b *CycleBridge) Run(ctx context.Context, request cmf.CycleRequest) (cmf.CycleStatus, error) {
	status, err := b.exchange(ctx, CycleStartPath, request)
	for err == nil {
		if status.Sequence != request.Sequence {
			return status, errors.New("invalid cycle sequence in response")
		}
		if status.Done {
			return status, nil
		}
		if status.Pending == nil {
			return status, errors.New("cycle response has no pending effect")
		}
		if err := ctx.Err(); err != nil {
			return status, err
		}
		op := *status.Pending
		outcome, old, actErr := b.actuator.Execute(ctx, op)
		if actErr != nil {
			return status, fmt.Errorf("perform cycle operation %s: %w", op.ID, actErr)
		}
		ack := cmf.CycleAck{Sequence: status.Sequence, OperationID: op.ID, Outcome: outcome, Previous: old}
		next, exchangeErr := b.exchange(ctx, CycleAckPath, ack)
		if exchangeErr != nil {
			return status, exchangeErr
		}
		if next.Pending != nil && next.Pending.ID == op.ID {
			return status, errors.New("cycle acknowledgement did not advance")
		}
		status = next
	}
	return status, err
}

func (b *CycleBridge) exchange(ctx context.Context, path string, payload any) (cmf.CycleStatus, error) {
	var status cmf.CycleStatus
	raw, err := json.Marshal(payload)
	if err != nil {
		return status, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, b.endpoint+path, bytes.NewReader(raw))
	if err != nil {
		return status, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return status, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return status, fmt.Errorf("cycle endpoint returned HTTP %d", resp.StatusCode)
	}
	const maximum = 8 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, maximum+1))
	if err != nil {
		return status, err
	}
	if len(body) > maximum {
		return status, errors.New("cycle response is too large")
	}
	if err := json.Unmarshal(body, &status); err != nil {
		return status, err
	}
	return status, nil
}
