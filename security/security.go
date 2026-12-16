// Package security implementa os controles de segurança do WG11 (SRCS
// R005 v16.00, §5.1.3) sobre as APIs do Conflict Manager (WP1 do plano):
//
//   - autenticação do xApp por mTLS e identidade pelo xApp ID (UUID v4) na
//     URI SAN do certificado (SEC-CTL-NEAR-RT-1, -6, -12 a -14);
//   - autorização por xApp, operação, célula, parâmetro e E2 Node
//     (SEC-CTL-NEAR-RT-3A, -3B, -3C);
//   - OAuth 2.0 com Client Credentials Grant sobre mTLS e token ligado ao
//     certificado (SEC-CTL-NEAR-RT-3; RFC 6749 §4.4, RFC 8705);
//   - validação de faixa e de taxa dos dados recebidos dos xApps, com registro
//     de evento de segurança (SEC-CTL-NEAR-RT-18).
//
// O modo "off" (padrão) desliga tudo e reproduz o comportamento anterior; o
// "permissive" aceita clientes sem certificado, registrando cada acesso; o
// "enforce" exige mTLS (e o token, se configurado) em todas as rotas.
package security

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Mode é o modo de imposição.
type Mode string

// Modos de imposição.
const (
	ModeOff        Mode = "off"
	ModePermissive Mode = "permissive"
	ModeEnforce    Mode = "enforce"
)

// Operações autorizáveis (SEC-CTL-NEAR-RT-3A: os serviços da plataforma como
// recursos). "*" concede todas.
const (
	OpEvaluate     = "e2.control.evaluate" // /control e /evaluate (consultivo)
	OpE2Control    = "e2.control"          // E2_Control_API (gRPC, WP7)
	OpE2Guidance   = "e2.guidance"         // E2 Guidance (WP2)
	OpCMS          = "e2.cms"              // E2 Conflict Mitigation Support (WP3)
	OpPMReport     = "pm.report"           // /pmdata
	OpRead         = "cm.read"             // conflitos, tabelas, ParameterGroups
	OpConfigure    = "cm.configure"        // PUT ParameterGroups
	OpResultsRead  = "results.read"
	OpResultsWrite = "results.write"
)

// Grant são as permissões de um xApp (SEC-CTL-NEAR-RT-3B: só o necessário).
// Listas vazias de células, parâmetros ou E2 Nodes não concedem nada; "*"
// concede todos.
type Grant struct {
	// XAppID é o xApp ID (UUID v4) do certificado.
	XAppID string `json:"xappId"`
	// Actor é o nome usado no campo source e nas tabelas do CM (MRO, MLB...).
	Actor      string   `json:"actor"`
	Operations []string `json:"operations"`
	Cells      []string `json:"cells"`
	Parameters []string `json:"parameters"`
	E2Nodes    []string `json:"e2Nodes"`
}

// Range é a faixa válida de um parâmetro (valores inclusivos).
type Range struct {
	Parameter string  `json:"parameter"`
	Min       float64 `json:"min"`
	Max       float64 `json:"max"`
}

// RateConfig é a taxa máxima de requisições por xApp (balde de fichas).
type RateConfig struct {
	PerSecond float64 `json:"perSecond"`
	Burst     int     `json:"burst"`
}

// OAuthConfig configura o servidor de autorização mínimo do testbed e a
// validação dos tokens.
type OAuthConfig struct {
	// Required exige o token em modo enforce (em permissive, só registra).
	Required bool   `json:"required"`
	Issuer   string `json:"issuer"`
	Audience string `json:"audience"`
	// TokenTTLSeconds é a validade dos tokens emitidos (padrão 300).
	TokenTTLSeconds int `json:"tokenTtlSeconds"`
}

// Config é a seção controls.cmf.security.
type Config struct {
	Mode   Mode        `json:"mode"`
	Authz  []Grant     `json:"authz"`
	Ranges []Range     `json:"ranges"`
	Rate   RateConfig  `json:"rate"`
	OAuth  OAuthConfig `json:"oauth"`
	// AuditFile, se definido, recebe os eventos de segurança em JSON Lines
	// (WP4: persistência e rotação; REQ-SEC-SLM-*).
	AuditFile string `json:"auditFile"`
	// AuditMaxBytes é o tamanho que dispara a rotação (padrão 10 MiB).
	AuditMaxBytes int64 `json:"auditMaxBytes"`
	// AuditRotateSeconds roda o arquivo em intervalos regulares contados desde
	// 00:00 UTC (86400 = toda meia-noite UTC); 0 (padrão) desliga
	// (REQ-SEC-SLM-TESS-11).
	AuditRotateSeconds int64 `json:"auditRotateSeconds"`
	// AuditKeep é o número de arquivos anteriores mantidos (padrão 1).
	AuditKeep int `json:"auditKeep"`
}

// AuditRotation devolve a rotação configurada para NewAudit.
func (c Config) AuditRotation() AuditRotation {
	return AuditRotation{MaxBytes: c.AuditMaxBytes, Every: time.Duration(c.AuditRotateSeconds) * time.Second, Keep: c.AuditKeep}
}

var uuidV4 = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// ValidXAppID informa se s é um xApp ID válido: UUID v4 em minúsculas
// (SEC-CTL-NEAR-RT-13; RICAPI §10.1.2).
func ValidXAppID(s string) bool { return uuidV4.MatchString(s) }

// Validate confere a configuração e preenche os padrões.
func (c *Config) Validate() error {
	switch c.Mode {
	case "":
		c.Mode = ModeOff
	case ModeOff, ModePermissive, ModeEnforce:
	default:
		return fmt.Errorf("security.mode must be off, permissive or enforce, got %q", c.Mode)
	}
	ids, actors := map[string]bool{}, map[string]bool{}
	for _, g := range c.Authz {
		if !ValidXAppID(g.XAppID) {
			return fmt.Errorf("security.authz: xappId %q is not a lowercase UUID v4", g.XAppID)
		}
		if g.Actor == "" || ids[g.XAppID] || actors[g.Actor] {
			return fmt.Errorf("security.authz: empty or repeated identity %q/%q", g.XAppID, g.Actor)
		}
		ids[g.XAppID], actors[g.Actor] = true, true
	}
	for _, r := range c.Ranges {
		if r.Parameter == "" || math.IsNaN(r.Min) || math.IsNaN(r.Max) || r.Min > r.Max {
			return fmt.Errorf("security.ranges: invalid range for %q", r.Parameter)
		}
	}
	if c.Rate.PerSecond < 0 || c.Rate.Burst < 0 {
		return errors.New("security.rate must be nonnegative")
	}
	if c.Rate.PerSecond > 0 && c.Rate.Burst == 0 {
		c.Rate.Burst = int(math.Ceil(c.Rate.PerSecond))
	}
	if c.OAuth.TokenTTLSeconds == 0 {
		c.OAuth.TokenTTLSeconds = 300
	}
	if c.OAuth.Issuer == "" {
		c.OAuth.Issuer = "iacm-conflictmgr"
	}
	if c.OAuth.Audience == "" {
		c.OAuth.Audience = "ricplt-conflictmgr"
	}
	if c.AuditMaxBytes == 0 {
		c.AuditMaxBytes = 10 << 20
	}
	if c.AuditMaxBytes < 0 || c.AuditRotateSeconds < 0 || c.AuditKeep < 0 || c.AuditKeep > 1000 {
		return errors.New("security: auditMaxBytes and auditRotateSeconds must be nonnegative, auditKeep 0..1000")
	}
	if c.AuditRotateSeconds > 0 && c.AuditRotateSeconds < 60 {
		return errors.New("security.auditRotateSeconds must be 0 (off) or at least 60")
	}
	if c.AuditKeep == 0 {
		c.AuditKeep = 1
	}
	return nil
}

// Principal é quem fez a requisição.
type Principal struct {
	Authenticated bool   `json:"authenticated"`
	XAppID        string `json:"xappId,omitempty"`
	Actor         string `json:"actor,omitempty"`
	// Thumbprint é o x5t#S256 do certificado do cliente (RFC 8705).
	Thumbprint string `json:"-"`
	Remote     string `json:"remote,omitempty"`
	grant      *Grant
}

// Denial é uma recusa: código HTTP, motivo para o cliente e evento.
type Denial struct {
	Status int
	Reason string
	// Kind é o tipo do evento de segurança (authentication_failure,
	// authorization_failure, identity_mismatch, ...).
	Kind string
}

func (d *Denial) Error() string { return d.Reason }

// Guard aplica os controles. É seguro para uso concorrente.
type Guard struct {
	cfg    Config
	byID   map[string]*Grant
	ranges map[string]Range
	audit  *Audit
	tokens *TokenService
	now    func() time.Time

	mu      sync.Mutex
	buckets map[string]*bucket
}

// New cria o Guard. key é a chave HMAC dos tokens OAuth (nil desliga a
// emissão e a validação de tokens).
func New(cfg Config, audit *Audit, key []byte) (*Guard, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if cfg.OAuth.Required && len(key) < 32 {
		return nil, errors.New("security.oauth.required needs a signing key of at least 32 bytes")
	}
	g := &Guard{cfg: cfg, byID: map[string]*Grant{}, ranges: map[string]Range{}, audit: audit,
		now: time.Now, buckets: map[string]*bucket{}}
	for i := range cfg.Authz {
		g.byID[cfg.Authz[i].XAppID] = &g.cfg.Authz[i]
	}
	for _, r := range cfg.Ranges {
		g.ranges[r.Parameter] = r
	}
	if len(key) > 0 {
		g.tokens = &TokenService{key: key, issuer: cfg.OAuth.Issuer, audience: cfg.OAuth.Audience,
			ttl: time.Duration(cfg.OAuth.TokenTTLSeconds) * time.Second, now: func() time.Time { return g.now() }}
	}
	return g, nil
}

// WithClock troca o relógio (testes).
func (g *Guard) WithClock(now func() time.Time) *Guard { g.now = now; return g }

// Mode devolve o modo configurado.
func (g *Guard) Mode() Mode { return g.cfg.Mode }

// Tokens devolve o serviço de tokens (nil se desligado).
func (g *Guard) Tokens() *TokenService { return g.tokens }

// Registered informa se actor é o nome de um xApp da lista de autorização.
func (g *Guard) Registered(actor string) bool {
	for _, grant := range g.byID {
		if grant.Actor == actor {
			return true
		}
	}
	return false
}

// Event registra um evento de segurança.
func (g *Guard) Event(e Event) {
	if g.audit != nil {
		e.Mode = string(g.cfg.Mode)
		g.audit.Record(e)
	}
}

// IdentityFromCert extrai o xApp ID da URI SAN urn:uuid: (SEC-CTL-NEAR-RT-14).
// Exige exatamente uma URI desse tipo.
func IdentityFromCert(cert *x509.Certificate) (string, error) {
	var found []string
	for _, u := range cert.URIs {
		if strings.EqualFold(u.Scheme, "urn") && strings.HasPrefix(strings.ToLower(u.Opaque), "uuid:") {
			found = append(found, strings.ToLower(u.Opaque[len("uuid:"):]))
		}
	}
	if len(found) != 1 || !ValidXAppID(found[0]) {
		return "", errors.New("certificate must carry exactly one urn:uuid URI-ID with a UUID v4 xApp ID")
	}
	return found[0], nil
}

// Thumbprint devolve o x5t#S256 do certificado (base64url sem padding).
func Thumbprint(cert *x509.Certificate) string {
	sum := sha256.Sum256(cert.Raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// PeerCertificate é o certificado verificado do cliente (nil se ausente).
type PeerCertificate = *x509.Certificate

// Authenticate identifica o cliente. cert é o certificado verificado (nil
// sem mTLS) e bearer o token OAuth (vazio se ausente). Em modo off devolve
// sempre um principal anônimo, sem verificar nada.
func (g *Guard) Authenticate(cert PeerCertificate, bearer, remote, op string) (Principal, *Denial) {
	p := Principal{Remote: remote}
	if g.cfg.Mode == ModeOff {
		return p, nil
	}
	if cert == nil {
		if g.cfg.Mode == ModeEnforce {
			return p, g.deny(p, op, http.StatusUnauthorized, "mutual TLS client certificate required", "authentication_failure")
		}
		g.Event(Event{Kind: "unauthenticated_access", Remote: remote, Operation: op, Outcome: "allowed"})
		return p, nil
	}
	id, err := IdentityFromCert(cert)
	if err != nil {
		return p, g.deny(p, op, http.StatusForbidden, err.Error(), "authentication_failure")
	}
	p.XAppID, p.Thumbprint = id, Thumbprint(cert)
	grant := g.byID[id]
	if grant == nil {
		return p, g.deny(p, op, http.StatusForbidden, "xApp ID not registered", "authorization_failure")
	}
	p.Actor, p.grant, p.Authenticated = grant.Actor, grant, true
	if g.tokens != nil && op != OpToken {
		if bearer == "" {
			if g.cfg.OAuth.Required && g.cfg.Mode == ModeEnforce {
				return p, g.deny(p, op, http.StatusUnauthorized, "OAuth 2.0 access token required", "authentication_failure")
			}
			if g.cfg.OAuth.Required {
				g.Event(Event{Kind: "missing_access_token", XAppID: id, Actor: p.Actor, Remote: remote, Operation: op, Outcome: "allowed"})
			}
		} else if err := g.tokens.Verify(bearer, p); err != nil {
			return p, g.deny(p, op, http.StatusUnauthorized, "invalid access token: "+err.Error(), "authentication_failure")
		} else if !g.tokens.HasScope(bearer, op) {
			return p, g.deny(p, op, http.StatusForbidden, "access token scope does not cover "+op, "authorization_failure")
		}
	}
	return p, nil
}

// Authorize confere a operação para o principal (SEC-CTL-NEAR-RT-3C).
// Principais anônimos só chegam aqui em modo off ou permissive.
func (g *Guard) Authorize(p Principal, op string) *Denial {
	if g.cfg.Mode == ModeOff {
		return nil
	}
	if !p.Authenticated {
		return g.checkRate(p, op)
	}
	if !allows(p.grant.Operations, op) {
		return g.deny(p, op, http.StatusForbidden, "operation "+op+" not granted", "authorization_failure")
	}
	return g.checkRate(p, op)
}

// Control descreve um pedido de controle para AuthorizeControl.
type Control struct {
	Source, Cell, Parameter, E2Node string
	Value                           float64
	HasValue                        bool
}

// AuthorizeControl confere o vínculo source/certificado, o escopo
// (célula, parâmetro, E2 Node) e a faixa do valor (SEC-CTL-NEAR-RT-3C, -18).
func (g *Guard) AuthorizeControl(p Principal, op string, c Control) *Denial {
	if g.cfg.Mode == ModeOff {
		return nil
	}
	if c.HasValue {
		if r, ok := g.ranges[c.Parameter]; ok && (math.IsNaN(c.Value) || c.Value < r.Min || c.Value > r.Max) {
			return g.deny(p, op, http.StatusBadRequest,
				fmt.Sprintf("%s=%v outside the valid range [%v, %v]", c.Parameter, c.Value, r.Min, r.Max), "input_validation_failure")
		}
	}
	if !p.Authenticated {
		return nil
	}
	if c.Source != "" && c.Source != p.Actor {
		return g.deny(p, op, http.StatusForbidden, "source "+c.Source+" does not match the certificate identity", "identity_mismatch")
	}
	if c.Cell != "" && !allows(p.grant.Cells, c.Cell) {
		return g.deny(p, op, http.StatusForbidden, "cell "+c.Cell+" outside the xApp scope", "authorization_failure")
	}
	if c.Parameter != "" && !allows(p.grant.Parameters, c.Parameter) {
		return g.deny(p, op, http.StatusForbidden, "parameter "+c.Parameter+" outside the xApp scope", "authorization_failure")
	}
	if c.E2Node != "" && !allows(p.grant.E2Nodes, c.E2Node) {
		return g.deny(p, op, http.StatusForbidden, "E2 node "+c.E2Node+" outside the xApp scope", "authorization_failure")
	}
	return nil
}

// RecordInvalidInput registra uma falha de validação de entrada detectada
// fora do Guard (por exemplo, JSON ou PDU malformados).
func (g *Guard) RecordInvalidInput(p Principal, op, detail string) {
	if g.cfg.Mode == ModeOff {
		return
	}
	g.Event(Event{Kind: "input_validation_failure", XAppID: p.XAppID, Actor: p.Actor, Remote: p.Remote,
		Operation: op, Detail: detail, Outcome: "denied"})
}

func (g *Guard) deny(p Principal, op string, status int, reason, kind string) *Denial {
	g.Event(Event{Kind: kind, XAppID: p.XAppID, Actor: p.Actor, Remote: p.Remote, Operation: op, Detail: reason, Outcome: "denied"})
	return &Denial{Status: status, Reason: reason, Kind: kind}
}

func allows(list []string, v string) bool {
	for _, x := range list {
		if x == "*" || x == v {
			return true
		}
	}
	return false
}

// bucket é um balde de fichas por principal.
type bucket struct {
	tokens float64
	last   time.Time
}

func (g *Guard) checkRate(p Principal, op string) *Denial {
	if g.cfg.Rate.PerSecond <= 0 {
		return nil
	}
	key := p.XAppID
	if key == "" {
		key = "remote:" + hostOf(p.Remote)
	}
	now := g.now()
	g.mu.Lock()
	b := g.buckets[key]
	if b == nil {
		b = &bucket{tokens: float64(g.cfg.Rate.Burst), last: now}
		g.buckets[key] = b
	}
	b.tokens = math.Min(float64(g.cfg.Rate.Burst), b.tokens+now.Sub(b.last).Seconds()*g.cfg.Rate.PerSecond)
	b.last = now
	ok := b.tokens >= 1
	if ok {
		b.tokens--
	}
	g.mu.Unlock()
	if !ok {
		return g.deny(p, op, http.StatusTooManyRequests, "request rate above the configured limit", "rate_limit_exceeded")
	}
	return nil
}

// hostOf tira a porta de um endereço host:porta.
func hostOf(addr string) string {
	if i := strings.LastIndexByte(addr, ':'); i > 0 && !strings.HasSuffix(addr, "]") {
		return addr[:i]
	}
	return addr
}
