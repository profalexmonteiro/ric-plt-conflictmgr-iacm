package security

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// OpToken é a operação do endpoint de token (não exige token).
const OpToken = "oauth.token"

// TokenService emite e valida tokens de acesso OAuth 2.0 (JWT HS256).
//
// No testbed não há o servidor de autorização da plataforma: o CM faz o papel
// de servidor de autorização mínimo para os próprios recursos. O cliente se
// autentica por mTLS (tls_client_auth, RFC 8705 §2) e recebe um token ligado
// ao certificado (claim cnf.x5t#S256, RFC 8705 §3), com o xApp ID em sub e as
// operações concedidas em scope. Um token roubado não serve sem a chave
// privada do certificado.
type TokenService struct {
	key      []byte
	issuer   string
	audience string
	ttl      time.Duration
	now      func() time.Time
}

// Claims são as reivindicações do token.
type Claims struct {
	Issuer   string            `json:"iss"`
	Subject  string            `json:"sub"`
	Audience string            `json:"aud"`
	IssuedAt int64             `json:"iat"`
	Expires  int64             `json:"exp"`
	Scope    string            `json:"scope"`
	Confirm  map[string]string `json:"cnf"`
}

// TokenResponse é a resposta do endpoint de token (RFC 6749 §5.1).
type TokenResponse struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int    `json:"expires_in"`
	Scope       string `json:"scope"`
}

var jwtHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))

// Issue emite um token para o principal autenticado por mTLS. requested
// limita o escopo (vazio: todas as operações concedidas); pedir operação não
// concedida é erro invalid_scope.
func (t *TokenService) Issue(p Principal, requested string) (TokenResponse, error) {
	if !p.Authenticated || p.grant == nil {
		return TokenResponse{}, errors.New("invalid_client")
	}
	scope := p.grant.Operations
	if requested != "" {
		scope = strings.Fields(requested)
		for _, op := range scope {
			if !allows(p.grant.Operations, op) {
				return TokenResponse{}, errors.New("invalid_scope")
			}
		}
	}
	now := t.now()
	c := Claims{Issuer: t.issuer, Subject: p.XAppID, Audience: t.audience, IssuedAt: now.Unix(),
		Expires: now.Add(t.ttl).Unix(), Scope: strings.Join(scope, " "), Confirm: map[string]string{"x5t#S256": p.Thumbprint}}
	payload, _ := json.Marshal(c)
	signing := jwtHeader + "." + base64.RawURLEncoding.EncodeToString(payload)
	token := signing + "." + t.sign(signing)
	return TokenResponse{AccessToken: token, TokenType: "Bearer", ExpiresIn: int(t.ttl.Seconds()), Scope: c.Scope}, nil
}

func (t *TokenService) sign(s string) string {
	m := hmac.New(sha256.New, t.key)
	m.Write([]byte(s))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

func (t *TokenService) parse(token string) (Claims, error) {
	var c Claims
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != jwtHeader {
		return c, errors.New("malformed token")
	}
	if !hmac.Equal([]byte(t.sign(parts[0]+"."+parts[1])), []byte(parts[2])) {
		return c, errors.New("bad signature")
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(raw, &c) != nil {
		return c, errors.New("malformed claims")
	}
	return c, nil
}

// Verify valida assinatura, emissor, audiência, validade, sujeito e o vínculo
// com o certificado apresentado na conexão.
func (t *TokenService) Verify(token string, p Principal) error {
	c, err := t.parse(token)
	if err != nil {
		return err
	}
	now := t.now().Unix()
	switch {
	case c.Issuer != t.issuer || c.Audience != t.audience:
		return errors.New("wrong issuer or audience")
	case now >= c.Expires || c.IssuedAt > now+60:
		return errors.New("expired")
	case c.Subject != p.XAppID:
		return errors.New("subject does not match the client certificate")
	case c.Confirm["x5t#S256"] != p.Thumbprint:
		return errors.New("token not bound to the client certificate")
	}
	return nil
}

// HasScope informa se o token (já verificado) cobre a operação.
func (t *TokenService) HasScope(token, op string) bool {
	c, err := t.parse(token)
	if err != nil {
		return false
	}
	return allows(strings.Fields(c.Scope), op)
}
