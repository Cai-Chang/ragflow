package handler

import (
	"context"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"ragflow/internal/common"
	ws "ragflow/internal/workspace"
)

type workspaceOIDC struct {
	issuer, clientID, audience, backchannel string
	http                                    *http.Client
	mu                                      sync.Mutex
	keys                                    map[string]*rsa.PublicKey
	expires, refreshed                      time.Time
	allowHTTP                               bool
}

func newWorkspaceOIDC() (*workspaceOIDC, error) {
	issuer := strings.TrimRight(os.Getenv("EKA_WORKSPACE_OIDC_ISSUER"), "/")
	if issuer == "" {
		return nil, nil
	}
	v := &workspaceOIDC{issuer: issuer, clientID: os.Getenv("EKA_WORKSPACE_OIDC_CLIENT_ID"), audience: os.Getenv("EKA_WORKSPACE_OIDC_AUDIENCE"),
		backchannel: strings.TrimRight(os.Getenv("EKA_WORKSPACE_OIDC_BACKCHANNEL"), "/"),
		allowHTTP:   os.Getenv("EKA_WORKSPACE_OIDC_ALLOW_HTTP") == "1", http: &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: nil}}}
	if !v.validURL(issuer) || v.clientID == "" || v.audience == "" {
		return nil, errors.New("OIDC requires a trusted HTTPS issuer, client ID and audience")
	}
	if v.backchannel != "" && !v.validURL(v.backchannel) {
		return nil, errors.New("invalid OIDC backchannel")
	}
	v.http.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		return errors.New("OIDC redirects are not permitted")
	}
	return v, nil
}

func (v *workspaceOIDC) validURL(value string) bool {
	u, err := url.Parse(value)
	return err == nil && u.Host != "" && u.User == nil && u.Fragment == "" && (u.Scheme == "https" || (u.Scheme == "http" && v.allowHTTP))
}

func (v *workspaceOIDC) get(ctx context.Context, address string, target any) error {
	if !v.validURL(address) {
		return errors.New("invalid OIDC endpoint")
	}
	origin, _ := url.Parse(v.issuer)
	endpoint, _ := url.Parse(address)
	if origin.Scheme != endpoint.Scheme || origin.Host != endpoint.Host {
		return errors.New("OIDC endpoint origin mismatch")
	}
	if v.backchannel != "" {
		internal, _ := url.Parse(v.backchannel)
		endpoint.Scheme = internal.Scheme
		endpoint.Host = internal.Host
		address = endpoint.String()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return err
	}
	response, err := v.http.Do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return errors.New("OIDC discovery unavailable")
	}
	return json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(target)
}

func (v *workspaceOIDC) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if key := v.keys[kid]; key != nil && time.Now().Before(v.expires) {
		return key, nil
	}
	// Unknown kids must not turn unauthenticated traffic into an unbounded IdP load.
	if time.Since(v.refreshed) < 10*time.Second {
		return nil, errors.New("unknown signing key")
	}
	v.refreshed = time.Now()
	var discovery struct {
		Issuer string `json:"issuer"`
		JWKS   string `json:"jwks_uri"`
	}
	if err := v.get(ctx, v.issuer+"/.well-known/openid-configuration", &discovery); err != nil {
		return nil, err
	}
	if discovery.Issuer != v.issuer {
		return nil, errors.New("OIDC issuer mismatch")
	}
	var document struct {
		Keys []struct{ Kty, Kid, N, E, Use, Alg string } `json:"keys"`
	}
	if err := v.get(ctx, discovery.JWKS, &document); err != nil {
		return nil, err
	}
	keys := map[string]*rsa.PublicKey{}
	for _, j := range document.Keys {
		if j.Kty != "RSA" || (j.Use != "" && j.Use != "sig") || (j.Alg != "" && j.Alg != "RS256") {
			continue
		}
		n, err := base64.RawURLEncoding.DecodeString(j.N)
		if err != nil || len(n) < 256 {
			continue
		}
		e, err := base64.RawURLEncoding.DecodeString(j.E)
		if err != nil || len(e) > 4 {
			continue
		}
		exponent := 0
		for _, b := range e {
			exponent = exponent*256 + int(b)
		}
		if exponent < 3 || exponent%2 == 0 {
			continue
		}
		keys[j.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: exponent}
	}
	v.keys = keys
	v.expires = time.Now().Add(5 * time.Minute)
	if key := keys[kid]; key != nil {
		return key, nil
	}
	return nil, errors.New("unknown signing key")
}

type workspaceAccessClaims struct {
	jwt.RegisteredClaims
	Type            string `json:"typ"`
	AuthorizedParty string `json:"azp"`
}

func (v *workspaceOIDC) subject(ctx context.Context, raw string) (string, error) {
	if len(raw) > 16384 {
		return "", errors.New("token too long")
	}
	claims := &workspaceAccessClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		kid, _ := t.Header["kid"].(string)
		if kid == "" {
			return nil, errors.New("missing signing key")
		}
		return v.key(ctx, kid)
	}, jwt.WithValidMethods([]string{"RS256"}), jwt.WithIssuer(v.issuer), jwt.WithAudience(v.audience), jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithLeeway(10*time.Second))
	if err != nil || !token.Valid || claims.Subject == "" || claims.IssuedAt == nil || claims.Type != "Bearer" || claims.AuthorizedParty != v.clientID {
		return "", errors.New("invalid enterprise access token")
	}
	return claims.Subject, nil
}

func (h *workspaceHandler) authConfig(c *gin.Context) {
	if h.oidc == nil {
		c.JSON(200, gin.H{"mode": "local", "backend": "ragflow"})
		return
	}
	c.JSON(200, gin.H{"mode": "oidc", "backend": "ragflow", "issuer": h.oidc.issuer, "client_id": h.oidc.clientID})
}

func (h *workspaceHandler) bindOIDC(c *gin.Context) {
	var req struct {
		Issuer  string `json:"issuer"`
		Subject string `json:"subject"`
	}
	if !bindWorkspace(c, &req) {
		return
	}
	req.Issuer = strings.TrimRight(req.Issuer, "/")
	parsed, err := url.Parse(req.Issuer)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") || len(req.Issuer) > 255 || len(req.Subject) > 255 || req.Subject == "" {
		workspaceError(c, 400, "企业身份参数不正确")
		return
	}
	var user ws.User
	if workspaceFail(c, h.db(c).Where("org_id = ? AND id = ?", h.org, c.Param("user")).First(&user).Error) {
		return
	}
	row := ws.OIDCIdentity{ID: common.GenerateToken(), OrgID: h.org, Issuer: req.Issuer, Subject: req.Subject, UserID: user.ID}
	if workspaceFail(c, h.db(c).Create(&row).Error) {
		return
	}
	h.audit(c, h.actor(c), "user.oidc.bind", user.ID)
	c.JSON(201, row)
}
