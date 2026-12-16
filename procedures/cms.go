// E2 Conflict Mitigation Support (WP3): RICARCH §9.3.3.6.1 (Processing e
// Information) e §9.3.3.6.2 (Conflict Avoidance Negotiation, opção 2:
// negociação indireta com a plataforma como relay).
//
// Aqui a plataforma é a consumidora e os xApps respondem. O serviço está na
// RICARCH mas não na RICAPI R005 v03.00, então as mensagens são
// proprietárias (JSON sobre HTTP). Só são consultados xApps que declararam
// suporte (§9.3.3.6.1: "if and only if the xApp supports it").
//
//	POST /ric/v1/conflictmgr/cms/xapps         {"actor","endpoint","supports":["information","processing","negotiation"]}
//	GET  /ric/v1/conflictmgr/cms/xapps
//	POST /ric/v1/conflictmgr/cms/information   {"kind":"information"|"processing","cell","actors":[...],"context":{...}}
//	POST /ric/v1/conflictmgr/cms/negotiations  {"cell","actors":[...],"overlaps":{...},"maxOffers":M}
//	GET  /ric/v1/conflictmgr/cms/negotiations?key=<negotiationKey>
//
// Endpoints chamados no xApp (relativos ao endpoint registrado):
//
//	POST <endpoint>/cms/information | /cms/processing   -> {"data":{...}}
//	POST <endpoint>/cms/negotiation/request              -> {"accept":true}
//	POST <endpoint>/cms/negotiation/indication           {"round","offer","from"} -> {"accept":bool,"offer":{...}}
//	POST <endpoint>/cms/negotiation/response             {"agreement"} -> {"result":"success"|"failure","agreement":{...}}

package procedures

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"sync"
	"time"

	"conflict-manager/constants"
	"conflict-manager/security"
)

// Tipos de suporte declaráveis.
const (
	SupportInformation = "information"
	SupportProcessing  = "processing"
	SupportNegotiation = "negotiation"
)

// CMSXApp é um xApp que declarou suporte ao CMS.
type CMSXApp struct {
	Actor    string   `json:"actor"`
	Endpoint string   `json:"endpoint"`
	Supports []string `json:"supports"`
	owner    string
}

// Agreement é o resultado registrado de uma negociação (passo 5B).
type Agreement struct {
	Key       string          `json:"negotiationKey"`
	Cell      string          `json:"cell"`
	Actors    []string        `json:"actors"`
	Outcome   string          `json:"outcome"` // agreed, no_agreement, failed
	Offers    int             `json:"offers"`
	MaxOffers int             `json:"maxOffers"`
	Agreement json.RawMessage `json:"agreement,omitempty"`
	Detail    string          `json:"detail,omitempty"`
	Time      string          `json:"time"`
}

// CMSService guarda o registro de xApps e os acordos.
type CMSService struct {
	Client *http.Client
	Log    Logger
	// DefaultMaxOffers é o M padrão (padrão 6); MaxOffersLimit o teto (32).
	DefaultMaxOffers, MaxOffersLimit int

	mu         sync.Mutex
	xapps      map[string]CMSXApp
	agreements map[string]Agreement
}

func (s *CMSService) init() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.xapps == nil {
		s.xapps, s.agreements = map[string]CMSXApp{}, map[string]Agreement{}
	}
	if s.Client == nil {
		s.Client = &http.Client{Timeout: 2 * time.Second}
	}
	if s.DefaultMaxOffers == 0 {
		s.DefaultMaxOffers = 6
	}
	if s.MaxOffersLimit == 0 {
		s.MaxOffersLimit = 32
	}
}

// Declare registra (ou substitui) o suporte de um xApp.
func (s *CMSService) Declare(owner string, x CMSXApp) error {
	s.init()
	u, err := url.Parse(x.Endpoint)
	if x.Actor == "" || len(x.Actor) > 128 || err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return fmt.Errorf("%w: actor and absolute http(s) endpoint required", errBadRequest)
	}
	for _, k := range x.Supports {
		if k != SupportInformation && k != SupportProcessing && k != SupportNegotiation {
			return fmt.Errorf("%w: unknown support %q", errBadRequest, k)
		}
	}
	x.owner = owner
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok := s.xapps[x.Actor]; ok && old.owner != owner {
		return fmt.Errorf("%w: actor %s declared by another identity", errBadRequest, x.Actor)
	}
	if len(s.xapps) >= 1024 {
		return errors.New("CMS registry full")
	}
	s.xapps[x.Actor] = x
	return nil
}

func (s *CMSService) supporting(actors []string, kind string) ([]CMSXApp, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]CMSXApp, 0, len(actors))
	seen := map[string]bool{}
	for _, a := range actors {
		x, ok := s.xapps[a]
		if !ok || !contains(x.Supports, kind) {
			return nil, fmt.Errorf("%w: xApp %s did not declare %s support", errBadRequest, a, kind)
		}
		if seen[a] {
			return nil, fmt.Errorf("%w: repeated xApp %s", errBadRequest, a)
		}
		seen[a] = true
		out = append(out, x)
	}
	return out, nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// call envia JSON ao xApp e decodifica a resposta (até 64 KiB).
func (s *CMSService) call(ctx context.Context, x CMSXApp, path string, in, out interface{}) error {
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, x.Endpoint+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.Client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s%s: HTTP %d", x.Actor, path, resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(out)
}

// InformationResult é a resposta de um xApp a um pedido de suporte.
type InformationResult struct {
	Actor string          `json:"actor"`
	Data  json.RawMessage `json:"data,omitempty"`
	Error string          `json:"error,omitempty"`
}

// Request pede Information (aos xApps em conflito) ou Processing (a um helper
// xApp) e devolve as respostas (§9.3.3.6.1, passos 3 a 8).
func (s *CMSService) Request(ctx context.Context, kind, cell string, actors []string, reqCtx json.RawMessage) ([]InformationResult, error) {
	s.init()
	if kind != SupportInformation && kind != SupportProcessing {
		return nil, fmt.Errorf("%w: kind must be information or processing", errBadRequest)
	}
	if len(actors) == 0 || (kind == SupportProcessing && len(actors) != 1) {
		return nil, fmt.Errorf("%w: information needs xApps; processing needs one helper xApp", errBadRequest)
	}
	xs, err := s.supporting(actors, kind)
	if err != nil {
		return nil, err
	}
	id := newKey()
	out := make([]InformationResult, len(xs))
	var wg sync.WaitGroup
	for i, x := range xs {
		wg.Add(1)
		go func(i int, x CMSXApp) {
			defer wg.Done()
			var resp struct {
				Data json.RawMessage `json:"data"`
			}
			out[i].Actor = x.Actor
			if err := s.call(ctx, x, "/cms/"+kind, map[string]interface{}{"requestId": id, "cell": cell, "context": reqCtx}, &resp); err != nil {
				out[i].Error = err.Error()
				return
			}
			out[i].Data = resp.Data
		}(i, x)
	}
	wg.Wait()
	return out, nil
}

// Negotiate conduz a negociação indireta (§9.3.3.6.2, opção 2) e registra o
// resultado. O CM repassa cada oferta aos demais; há acordo quando todos
// aceitam a mesma oferta; sem acordo após maxOffers ofertas, o resultado é
// no_agreement.
func (s *CMSService) Negotiate(ctx context.Context, cell string, actors []string, overlaps json.RawMessage, maxOffers int) (Agreement, error) {
	s.init()
	if len(actors) < 2 || len(actors) > 8 {
		return Agreement{}, fmt.Errorf("%w: 2 to 8 xApps required", errBadRequest)
	}
	if maxOffers <= 0 {
		maxOffers = s.DefaultMaxOffers
	}
	if maxOffers > s.MaxOffersLimit {
		return Agreement{}, fmt.Errorf("%w: maxOffers above %d", errBadRequest, s.MaxOffersLimit)
	}
	xs, err := s.supporting(actors, SupportNegotiation)
	if err != nil {
		return Agreement{}, err
	}
	ag := Agreement{Key: newKey(), Cell: cell, Actors: append([]string(nil), actors...), MaxOffers: maxOffers}
	finish := func(outcome, detail string) (Agreement, error) {
		ag.Outcome, ag.Detail, ag.Time = outcome, detail, time.Now().UTC().Format(time.RFC3339Nano)
		s.mu.Lock()
		if len(s.agreements) >= 4096 {
			s.agreements = map[string]Agreement{}
		}
		s.agreements[ag.Key] = ag
		s.mu.Unlock()
		return ag, nil
	}
	// Passos 2A-2B: pedido de negociação, com os pares e as sobreposições.
	for _, x := range xs {
		var ack struct {
			Accept bool `json:"accept"`
		}
		if err := s.call(ctx, x, "/cms/negotiation/request", map[string]interface{}{
			"negotiationKey": ag.Key, "cell": cell, "overlaps": overlaps, "peers": actors, "maxOffers": maxOffers}, &ack); err != nil || !ack.Accept {
			return finish("failed", fmt.Sprintf("%s declined or failed the request: %v", x.Actor, err))
		}
	}
	// Passo 3 (laço): relay das ofertas. Cada xApp, na sua vez, recebe a
	// oferta em vigor e aceita, contrapropõe ou passa. Uma contraproposta
	// conta como oferta; o laço tem também um teto de turnos.
	var offer json.RawMessage
	from, proposer, accepted := "", -1, 0
	agreed := false
	for turn := 0; turn < 2*len(xs)*(maxOffers+1) && !agreed; turn++ {
		i := turn % len(xs)
		if i == proposer {
			continue
		}
		var reply struct {
			Accept bool            `json:"accept"`
			Offer  json.RawMessage `json:"offer"`
		}
		if err := s.call(ctx, xs[i], "/cms/negotiation/indication", map[string]interface{}{
			"negotiationKey": ag.Key, "round": ag.Offers, "offer": offer, "from": from}, &reply); err != nil {
			return finish("failed", err.Error())
		}
		switch {
		case reply.Accept && offer != nil:
			accepted++
			agreed = accepted == len(xs)-1
		case len(reply.Offer) == 0 || string(reply.Offer) == "null":
			// passou a vez sem oferta
		case ag.Offers >= maxOffers:
			turn = 2 * len(xs) * (maxOffers + 1) // M ofertas esgotadas
		default:
			offer, from, proposer, accepted = reply.Offer, xs[i].Actor, i, 0
			ag.Offers++
		}
	}
	if !agreed {
		s.conclude(ctx, xs, ag.Key, nil)
		return finish("no_agreement", fmt.Sprintf("no agreement after %d offers", ag.Offers))
	}
	// Passos 4-5A: respostas e compilação do acordo.
	if !s.conclude(ctx, xs, ag.Key, offer) {
		return finish("failed", "an xApp did not confirm the agreement")
	}
	ag.Agreement = offer
	return finish("agreed", "")
}

// conclude envia a resposta final e confirma que todos registraram o mesmo
// acordo.
func (s *CMSService) conclude(ctx context.Context, xs []CMSXApp, key string, offer json.RawMessage) bool {
	ok := true
	for _, x := range xs {
		var resp struct {
			Result    string          `json:"result"`
			Agreement json.RawMessage `json:"agreement"`
		}
		err := s.call(ctx, x, "/cms/negotiation/response", map[string]interface{}{"negotiationKey": key, "agreement": offer}, &resp)
		if offer != nil && (err != nil || resp.Result != "success" || !jsonEqual(resp.Agreement, offer)) {
			ok = false
		}
	}
	return ok
}

func jsonEqual(a, b json.RawMessage) bool {
	var x, y interface{}
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	ja, _ := json.Marshal(x)
	jb, _ := json.Marshal(y)
	return bytes.Equal(ja, jb)
}

// Agreement devolve um acordo registrado.
func (s *CMSService) Agreement(key string) (Agreement, bool) {
	s.init()
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.agreements[key]
	return a, ok
}

func newKey() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func (a *API) registerCMS(p protectedRegistrar) {
	p(constants.URLCMSXApps, security.OpCMS, a.handleCMSDeclare, http.MethodPost)
	p(constants.URLCMSXApps, security.OpRead, a.handleCMSList, http.MethodGet)
	p(constants.URLCMSInformation, security.OpConfigure, a.handleCMSInformation, http.MethodPost)
	p(constants.URLCMSNegotiations, security.OpConfigure, a.handleCMSNegotiate, http.MethodPost)
	p(constants.URLCMSNegotiations, security.OpRead, a.handleCMSAgreement, http.MethodGet)
}

func (a *API) handleCMSDeclare(w http.ResponseWriter, r *http.Request) {
	var x CMSXApp
	if err := decode(w, r, &x); err != nil {
		a.fail(w, err)
		return
	}
	p := principal(r)
	if p.Authenticated && x.Actor != p.Actor {
		a.deny(w, &security.Denial{Status: http.StatusForbidden, Reason: "actor does not match the certificate identity"})
		return
	}
	if err := a.CMS.Declare(ownerOf(p), x); err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, x)
}

func (a *API) handleCMSList(w http.ResponseWriter, _ *http.Request) {
	a.CMS.init()
	a.CMS.mu.Lock()
	list := make([]CMSXApp, 0, len(a.CMS.xapps))
	for _, x := range a.CMS.xapps {
		list = append(list, x)
	}
	a.CMS.mu.Unlock()
	sort.Slice(list, func(i, j int) bool { return list[i].Actor < list[j].Actor })
	writeJSON(w, http.StatusOK, list)
}

func (a *API) handleCMSInformation(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Kind    string          `json:"kind"`
		Cell    string          `json:"cell"`
		Actors  []string        `json:"actors"`
		Context json.RawMessage `json:"context"`
	}
	if err := decode(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	if req.Kind == "" {
		req.Kind = SupportInformation
	}
	out, err := a.CMS.Request(r.Context(), req.Kind, req.Cell, req.Actors, req.Context)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"responses": out})
}

func (a *API) handleCMSNegotiate(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Cell      string          `json:"cell"`
		Actors    []string        `json:"actors"`
		Overlaps  json.RawMessage `json:"overlaps"`
		MaxOffers int             `json:"maxOffers"`
	}
	if err := decode(w, r, &req); err != nil {
		a.fail(w, err)
		return
	}
	ag, err := a.CMS.Negotiate(r.Context(), req.Cell, req.Actors, req.Overlaps, req.MaxOffers)
	if err != nil {
		a.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, ag)
}

func (a *API) handleCMSAgreement(w http.ResponseWriter, r *http.Request) {
	ag, ok := a.CMS.Agreement(r.URL.Query().Get("key"))
	if !ok {
		writeJSON(w, http.StatusNotFound, errorBody{Error: "negotiation not found"})
		return
	}
	writeJSON(w, http.StatusOK, ag)
}
