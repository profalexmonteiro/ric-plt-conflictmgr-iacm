package procedures

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"conflict-manager/cmf"
)

const (
	CycleStartPath = "/ric/v1/cmf/intent/cycles"
	CycleAckPath   = "/ric/v1/cmf/intent/cycles/ack"
)

// NewCycleHandler exposes cycle operations to one verified gateway identity.
func NewCycleHandler(api *API, identity string) (http.Handler, error) {
	u, err := url.ParseRequestURI(identity)
	if err != nil || !u.IsAbs() || u.Host == "" || u.User != nil || u.RawQuery != "" ||
		u.Fragment != "" || len(identity) > 256 || api == nil || api.FW == nil || !api.FW.CycleOnly() || api.Log == nil {
		return nil, errors.New("cycle handler requires a cycle-enabled framework and an authorized certificate URI")
	}
	mux := http.NewServeMux()
	mux.HandleFunc(CycleStartPath, func(w http.ResponseWriter, r *http.Request) {
		if !cycleAuthorized(w, r, identity) {
			return
		}
		var request struct {
			cmf.CycleRequest
			Arbitration *bool  `json:"allowArbitration"`
			LogicalTime *int64 `json:"timeMs"`
		}
		if err := decodeCycleJSON(w, r, &request); err != nil {
			api.writeCycleResult(w, cmf.CycleStatus{}, err)
			return
		}
		if request.Arbitration == nil || request.LogicalTime == nil {
			api.fail(w, badRequest(errors.New("allowArbitration and timeMs are required")))
			return
		}
		request.AllowArbitration = *request.Arbitration
		request.TimeMS = *request.LogicalTime
		status, err := api.FW.BeginCycle(request.CycleRequest)
		api.writeCycleResult(w, status, err)
	})
	mux.HandleFunc(CycleAckPath, func(w http.ResponseWriter, r *http.Request) {
		if !cycleAuthorized(w, r, identity) {
			return
		}
		var ack cmf.CycleAck
		if err := decodeCycleJSON(w, r, &ack); err != nil {
			api.writeCycleResult(w, cmf.CycleStatus{}, err)
			return
		}
		status, err := api.FW.AcknowledgeCycle(ack)
		api.writeCycleResult(w, status, err)
	})
	return mux, nil
}

func cycleAuthorized(w http.ResponseWriter, r *http.Request, identity string) bool {
	w.Header().Set("Cache-Control", "no-store")
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.VerifiedChains[0]) == 0 {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "verified client certificate required"})
		return false
	}
	cert := r.TLS.VerifiedChains[0][0]
	if len(cert.URIs) != 1 || cert.URIs[0].String() != identity {
		writeJSON(w, http.StatusForbidden, errorBody{Error: "gateway identity not authorized"})
		return false
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSON(w, http.StatusMethodNotAllowed, errorBody{Error: "POST required"})
		return false
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || r.Header.Get("Content-Encoding") != "" {
		writeJSON(w, http.StatusUnsupportedMediaType, errorBody{Error: "uncompressed application/json required"})
		return false
	}
	return true
}

func decodeCycleJSON(w http.ResponseWriter, r *http.Request, out any) error {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 256<<10))
	if err != nil {
		return err
	}
	if !utf8.Valid(data) {
		return badRequest(errors.New("invalid UTF-8"))
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := scanCycleJSON(d, 0); err != nil {
		return badRequest(err)
	}
	if _, err := d.Token(); err != io.EOF {
		return badRequest(errors.New("trailing JSON content"))
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return badRequest(err)
	}
	return nil
}

func scanCycleJSON(d *json.Decoder, depth int) error {
	if depth > 12 {
		return errors.New("JSON nesting exceeds the limit")
	}
	token, err := d.Token()
	if err != nil {
		return err
	}
	if token == nil {
		return errors.New("omit optional properties instead of sending null")
	}
	delimiter, ok := token.(json.Delim)
	if !ok {
		return nil
	}
	if delimiter != '{' && delimiter != '[' {
		return errors.New("invalid JSON delimiter")
	}
	keys := make(map[string]bool)
	for d.More() {
		if delimiter == '{' {
			key, err := d.Token()
			if err != nil {
				return err
			}
			name, ok := key.(string)
			if !ok {
				return errors.New("invalid object key")
			}
			fold := strings.ToLower(name)
			if keys[fold] {
				return errors.New("duplicate object key")
			}
			keys[fold] = true
		}
		if err := scanCycleJSON(d, depth+1); err != nil {
			return err
		}
	}
	_, err = d.Token()
	return err
}

func (a *API) writeCycleResult(w http.ResponseWriter, status cmf.CycleStatus, err error) {
	var limit *http.MaxBytesError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, status)
	case errors.Is(err, cmf.ErrCycleConflict):
		writeJSON(w, http.StatusConflict, errorBody{Error: err.Error()})
	case errors.As(err, &limit):
		writeJSON(w, http.StatusRequestEntityTooLarge, errorBody{Error: "cycle body too large"})
	default:
		a.fail(w, err)
	}
}

// CycleTLSFiles configures the dedicated mutually authenticated listener.
type CycleTLSFiles struct {
	Address    string
	ServerCert string
	ServerKey  string
	ClientCA   string
	GatewayURI string
}

// NewCycleServer loads the TLS configuration before opening the listener.
func NewCycleServer(api *API, files CycleTLSFiles) (*http.Server, error) {
	if files.Address == "" {
		return nil, errors.New("cycle TLS listener address is required")
	}
	h, err := NewCycleHandler(api, files.GatewayURI)
	if err != nil {
		return nil, err
	}
	cert, err := tls.LoadX509KeyPair(files.ServerCert, files.ServerKey)
	if err != nil {
		return nil, fmt.Errorf("load cycle server key pair: %w", err)
	}
	pem, err := os.ReadFile(files.ClientCA)
	if err != nil {
		return nil, fmt.Errorf("load cycle client CA: %w", err)
	}
	ca := x509.NewCertPool()
	if !ca.AppendCertsFromPEM(pem) {
		return nil, errors.New("invalid cycle client CA")
	}
	return &http.Server{
		Addr: files.Address, Handler: h,
		TLSConfig: &tls.Config{
			MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{cert},
			ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: ca,
		},
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second,
		WriteTimeout: 10 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16 << 10,
	}, nil
}
