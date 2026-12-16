// Aplicação dos controles de segurança do WG11 às rotas REST (WP1) e listener
// mTLS da API principal.

package procedures

import (
	"context"
	"errors"
	"net"
	"net/http"
	"time"

	"conflict-manager/cmf"
	"conflict-manager/constants"
	"conflict-manager/csvresults"
	"conflict-manager/security"
)

// protectedRegistrar registra uma rota com a operação autorizável.
type protectedRegistrar func(path, op string, h http.HandlerFunc, method string)

type principalKey struct{}

// principal devolve o principal autenticado pela rota (anônimo se nenhum).
func principal(r *http.Request) security.Principal {
	p, _ := r.Context().Value(principalKey{}).(security.Principal)
	return p
}

// protect autentica e autoriza a requisição antes do handler. Sem Guard (ou
// em modo off), chama o handler direto: o comportamento anterior.
func (a *API) protect(op string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if a.Guard == nil || a.Guard.Mode() == security.ModeOff {
			h(w, r)
			return
		}
		p, d := a.Guard.AuthenticateHTTP(r, op)
		if d == nil {
			d = a.Guard.Authorize(p, op)
		}
		if d != nil {
			if op == security.OpEvaluate {
				a.recordDeniedRequest(w, r, p, d)
			}
			a.deny(w, d)
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), principalKey{}, p)))
	}
}

// deny responde a uma recusa do Guard. O corpo tem allowed=false: um xApp que
// só lê "allowed" nunca toma a recusa como permissão.
func (a *API) deny(w http.ResponseWriter, d *security.Denial) {
	a.Metrics.observeDenial(d.Status)
	if d.Status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Bearer realm="conflictmgr"`)
	}
	writeJSON(w, d.Status, errorBody{Allowed: false, Error: d.Reason})
}

// unverifiedPrefix marca, na trilha de auditoria, quem usou sem certificado o
// nome de um xApp registrado: a recusa não pode contar contra o verdadeiro.
const unverifiedPrefix = "unverified:"

// recordDeniedRequest grava a decisão de uma requisição recusada antes do
// handler. Um corpo que não é uma mensagem de controle não gera linha (a
// recusa já está no log de eventos de segurança).
func (a *API) recordDeniedRequest(w http.ResponseWriter, r *http.Request, p security.Principal, d *security.Denial) {
	if a.Results == nil {
		return
	}
	var req evaluateRequest
	if decode(w, r, &req) != nil {
		return
	}
	if msg, err := req.toControlMessage(); err == nil && msg.Source != "" {
		a.recordDenied(p, msg, d)
	}
}

// recordDenied grava na trilha de auditoria (verdict_*.csv) uma decisão
// recusada pelo Guard, com o tipo da recusa como razão: ela foi bloqueada como
// uma decisão recusada pelo CR Agent. O ator é o do certificado; sem ele, o
// nome declarado.
func (a *API) recordDenied(p security.Principal, m cmf.ControlMessage, d *security.Denial) {
	if a.Results == nil {
		return
	}
	source := p.Actor
	if source == "" {
		source = m.Source
		if a.Guard.Registered(source) {
			source = unverifiedPrefix + source
		}
	}
	cell := m.TargetCell
	if cell == "" {
		cell = m.TargetKey()
	}
	if err := a.Results.ObserveVerdict(csvresults.Verdict{Source: source, Cell: cell,
		Parameter: m.TargetParameter, Value: m.TargetValue, Reason: d.Kind}); err != nil {
		a.Log.Warn("CSV results: verdict not recorded: %v", err)
	}
}

// authorizeMessage confere o conteúdo de uma mensagem de controle: vínculo
// entre source e certificado, escopo e faixa do valor (SEC-CTL-NEAR-RT-3C, -18).
func (a *API) authorizeMessage(w http.ResponseWriter, r *http.Request, op string, m cmf.ControlMessage) bool {
	if a.Guard == nil {
		return true
	}
	value, hasValue := parseValue(m.TargetValue)
	if d := a.Guard.AuthorizeControl(principal(r), op, security.Control{Source: m.Source, Cell: m.TargetCell,
		Parameter: m.TargetParameter, Value: value, HasValue: hasValue}); d != nil {
		a.recordDenied(principal(r), m, d)
		a.deny(w, d)
		return false
	}
	return true
}

// handleToken é o endpoint OAuth 2.0 de Client Credentials (RFC 6749 §4.4),
// com o cliente autenticado por mTLS (RFC 8705 §2).
func (a *API) handleToken(w http.ResponseWriter, r *http.Request) {
	p, d := a.Guard.AuthenticateHTTP(r, security.OpToken)
	if d == nil && !p.Authenticated {
		d = &security.Denial{Status: http.StatusUnauthorized, Reason: "mutual TLS client certificate required"}
	}
	if d != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid_client", "error_description": d.Reason})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	if err := r.ParseForm(); err != nil || r.PostForm.Get("grant_type") != "client_credentials" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
		return
	}
	tok, err := a.Guard.Tokens().Issue(p, r.PostForm.Get("scope"))
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, tok)
}

// NewAPIServer monta o listener mTLS (TLS 1.3) com todas as rotas REST e, se
// houver serviço de tokens, o endpoint OAuth.
func NewAPIServer(api *API, address string, files security.TLSFiles) (*http.Server, error) {
	if address == "" {
		return nil, errors.New("API TLS listener address is required")
	}
	if api == nil || api.Guard == nil {
		return nil, errors.New("API TLS listener requires a security guard")
	}
	tlsCfg, err := security.ServerTLSConfig(files)
	if err != nil {
		return nil, err
	}
	mux := NewRouteMux()
	api.Register(mux.Handle)
	if api.Guard.Tokens() != nil {
		mux.Handle(constants.URLOAuthToken, api.handleToken, http.MethodPost)
	}
	return &http.Server{Addr: address, Handler: mux, TLSConfig: tlsCfg,
		ReadHeaderTimeout: 2 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 10 * time.Second,
		IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16 << 10,
		BaseContext: func(net.Listener) context.Context { return context.Background() }}, nil
}

// RouteMux despacha por método e caminho exatos, como as rotas do xapp-frame.
type RouteMux struct {
	routes map[string]map[string]http.HandlerFunc
}

// NewRouteMux cria um RouteMux vazio.
func NewRouteMux() *RouteMux { return &RouteMux{routes: map[string]map[string]http.HandlerFunc{}} }

// Handle registra uma rota (assinatura de RouteRegistrar).
func (m *RouteMux) Handle(path string, h http.HandlerFunc, method string) {
	if m.routes[path] == nil {
		m.routes[path] = map[string]http.HandlerFunc{}
	}
	m.routes[path][method] = h
}

func (m *RouteMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	byMethod, ok := m.routes[r.URL.Path]
	if !ok {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "not found"})
		return
	}
	h, ok := byMethod[r.Method]
	if !ok {
		writeJSON(w, http.StatusMethodNotAllowed, errorBody{Error: "method not allowed"})
		return
	}
	h(w, r)
}
