// E2 Guidance (WP2): RICARCH §9.3.3.1 (E2 Guidance Request/Response) e
// §9.3.3.5 (E2 Guidance Modification).
//
// A RICAPI R005 v03.00 lista a E2 Guidance API (§6.1.2) mas deixa as
// mensagens vazias (§6.3.2.19 a .21) e sem .proto: os campos abaixo são
// proprietários, e a conformidade alegável é de procedimento (RICARCH).
//
//	POST /ric/v1/conflictmgr/e2guidance
//	  corpo: a mensagem de controle do CMF (ou o formato legado de /evaluate)
//	  resposta: {"allowed":false,"reason":"priority","winner":"MRO",
//	             "recommendation":{"targetParameter":"HOHysteresis","targetValue":"2",...},
//	             "conflicts":[...]}
//
// Pedir orientação não altera tabelas, propostas, evidências nem sinais.
//
//	POST   /ric/v1/conflictmgr/e2guidance/subscriptions {"callbackUrl":"http://...","cells":["1","2"]}
//	DELETE /ric/v1/conflictmgr/e2guidance/subscriptions?id=<subscriptionId>
//
// Depois de cada decisão admitida numa célula assinada, o CM envia ao
// callback {"subscriptionId","cell","event":"guidance_modified","timestamp"}:
// a orientação dada antes pode não valer mais, e o xApp deve pedi-la de novo.

package procedures

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"
	"time"

	"conflict-manager/security"
)

func (a *API) handleE2Guidance(w http.ResponseWriter, r *http.Request) {
	var req evaluateRequest
	if err := decode(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	msg, err := req.toControlMessage()
	if err != nil {
		a.fail(w, err)
		return
	}
	if !a.authorizeMessage(w, r, security.OpE2Guidance, msg) {
		return
	}
	g, err := a.FW.PreviewControl(msg)
	a.Metrics.observeVerdict("guidance", g.Allowed, g.Reason, err)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, g)
}

// GuidanceNotifier entrega as notificações de E2 Guidance Modification.
type GuidanceNotifier struct {
	Log    Logger
	Client *http.Client
	// AllowedHosts, se não vazio, restringe os hosts dos callbacks.
	AllowedHosts map[string]bool
	// MaxSubscriptions limita as assinaturas (padrão 256).
	MaxSubscriptions int

	mu      sync.Mutex
	subs    map[string]guidanceSub
	queue   chan string
	dropped uint64
	once    sync.Once
}

type guidanceSub struct {
	ID          string   `json:"subscriptionId"`
	Owner       string   `json:"owner"`
	CallbackURL string   `json:"callbackUrl"`
	Cells       []string `json:"cells"`
}

// GuidanceNotification é o corpo enviado ao callback.
type GuidanceNotification struct {
	SubscriptionID string `json:"subscriptionId"`
	Cell           string `json:"cell"`
	Event          string `json:"event"`
	Timestamp      string `json:"timestamp"`
}

func (n *GuidanceNotifier) init() {
	n.once.Do(func() {
		n.subs = map[string]guidanceSub{}
		n.queue = make(chan string, 1024)
		if n.Client == nil {
			n.Client = &http.Client{Timeout: 2 * time.Second}
		}
		if n.MaxSubscriptions == 0 {
			n.MaxSubscriptions = 256
		}
		go n.run()
	})
}

// CellChanged enfileira a notificação; não bloqueia (roda sob o mutex do
// framework). Com a fila cheia, a notificação é descartada e contada.
func (n *GuidanceNotifier) CellChanged(cell string) {
	n.init()
	select {
	case n.queue <- cell:
	default:
		n.mu.Lock()
		n.dropped++
		n.mu.Unlock()
	}
}

func (n *GuidanceNotifier) run() {
	for cell := range n.queue {
		n.mu.Lock()
		var targets []guidanceSub
		for _, s := range n.subs {
			for _, c := range s.Cells {
				if c == cell || c == "*" {
					targets = append(targets, s)
					break
				}
			}
		}
		n.mu.Unlock()
		for _, s := range targets {
			body, _ := json.Marshal(GuidanceNotification{SubscriptionID: s.ID, Cell: cell, Event: "guidance_modified",
				Timestamp: time.Now().UTC().Format(time.RFC3339Nano)})
			resp, err := n.Client.Post(s.CallbackURL, "application/json", bytes.NewReader(body))
			if err != nil {
				if n.Log != nil {
					n.Log.Warn("E2 guidance modification to %s failed: %v", s.CallbackURL, err)
				}
				continue
			}
			resp.Body.Close()
		}
	}
}

// Subscribe registra uma assinatura e devolve o identificador.
func (n *GuidanceNotifier) Subscribe(owner, callback string, cells []string) (string, error) {
	n.init()
	u, err := url.Parse(callback)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || len(callback) > 512 {
		return "", fmt.Errorf("%w: callbackUrl must be an absolute http(s) URL", errBadRequest)
	}
	if len(n.AllowedHosts) > 0 && !n.AllowedHosts[u.Hostname()] {
		return "", fmt.Errorf("%w: callback host not allowed", errBadRequest)
	}
	if len(cells) == 0 || len(cells) > 4096 {
		return "", fmt.Errorf("%w: 1 to 4096 cells required", errBadRequest)
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	id := hex.EncodeToString(raw[:])
	n.mu.Lock()
	defer n.mu.Unlock()
	if len(n.subs) >= n.MaxSubscriptions {
		return "", errors.New("guidance subscription capacity reached")
	}
	n.subs[id] = guidanceSub{ID: id, Owner: owner, CallbackURL: callback, Cells: append([]string(nil), cells...)}
	return id, nil
}

// Unsubscribe remove uma assinatura do mesmo dono.
func (n *GuidanceNotifier) Unsubscribe(owner, id string) bool {
	n.init()
	n.mu.Lock()
	defer n.mu.Unlock()
	s, ok := n.subs[id]
	if !ok || s.Owner != owner {
		return false
	}
	delete(n.subs, id)
	return true
}

func (a *API) handleGuidanceSubscribe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CallbackURL string   `json:"callbackUrl"`
		Cells       []string `json:"cells"`
	}
	if err := decode(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	p := principal(r)
	for _, c := range req.Cells {
		if a.Guard != nil && c != "*" {
			if d := a.Guard.AuthorizeControl(p, security.OpE2Guidance, security.Control{Cell: c}); d != nil {
				a.deny(w, d)
				return
			}
		}
	}
	id, err := a.Guidance.Subscribe(ownerOf(p), req.CallbackURL, req.Cells)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"subscriptionId": id})
}

func (a *API) handleGuidanceUnsubscribe(w http.ResponseWriter, r *http.Request) {
	if !a.Guidance.Unsubscribe(ownerOf(principal(r)), r.URL.Query().Get("id")) {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "subscription not found"})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ownerOf identifica o dono de um recurso: o xApp ID autenticado, ou
// "anonymous" nos modos off e permissive.
func ownerOf(p security.Principal) string {
	if p.Authenticated {
		return p.XAppID
	}
	return "anonymous"
}
