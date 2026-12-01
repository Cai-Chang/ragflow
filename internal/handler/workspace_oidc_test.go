package handler

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"math/big"
	"net/http"
	"net/http/httptest"
	"ragflow/internal/dao"
	ws "ragflow/internal/workspace"
	"testing"
	"time"
)

func TestWorkspaceOIDCOnlyRejectsPreviouslyIssuedLocalSessions(t *testing.T) {
	h := setupWorkspaceHandler(t)
	h.oidc = &workspaceOIDC{issuer: "https://identity.example", clientID: "workbench", audience: "workbench"}
	u := ws.User{ID: "oidc-user", OrgID: h.org, Username: "oidc-only", Active: true, Role: "employee"}
	if err := dao.DB.Create(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err := dao.DB.Create(&ws.Session{Hash: hashToken("old-local-session"), UserID: u.ID, ExpiresAt: time.Now().Add(time.Hour)}).Error; err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.GET("/me", h.authenticate, func(c *gin.Context) { c.Status(200) })
	for _, tc := range []struct {
		allow  string
		status int
	}{{"", 401}, {"1", 200}} {
		t.Setenv("EKA_WORKSPACE_OIDC_LOCAL_LOGIN", tc.allow)
		req := httptest.NewRequest("GET", "/me", nil)
		req.Header.Set("Authorization", "Bearer old-local-session")
		out := httptest.NewRecorder()
		router.ServeHTTP(out, req)
		if out.Code != tc.status {
			t.Fatalf("allow=%q got=%d expected=%d", tc.allow, out.Code, tc.status)
		}
	}
}

func TestWorkspaceOIDCVerifiesSignatureAudienceIssuerAndTokenType(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	var issuer string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" {
			json.NewEncoder(w).Encode(map[string]string{"issuer": issuer, "jwks_uri": issuer + "/keys"})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"keys": []any{map[string]string{"kty": "RSA", "kid": "key1", "use": "sig", "alg": "RS256", "n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes())}}})
	}))
	defer provider.Close()
	issuer = provider.URL
	v := &workspaceOIDC{issuer: issuer, clientID: "workbench", audience: "workbench", allowHTTP: true, http: provider.Client()}
	for _, tc := range []struct {
		name, iss, aud, typ, party string
		expired, valid             bool
	}{
		{"valid", issuer, "workbench", "Bearer", "workbench", false, true},
		{"wrong issuer", "https://other.example", "workbench", "Bearer", "workbench", false, false},
		{"wrong audience", issuer, "other", "Bearer", "workbench", false, false},
		{"id token", issuer, "workbench", "ID", "workbench", false, false},
		{"wrong client", issuer, "workbench", "Bearer", "other", false, false},
		{"expired", issuer, "workbench", "Bearer", "workbench", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expiry := time.Now().Add(time.Minute)
			if tc.expired {
				expiry = time.Now().Add(-time.Minute)
			}
			claims := workspaceAccessClaims{RegisteredClaims: jwt.RegisteredClaims{Issuer: tc.iss, Subject: "employee", Audience: jwt.ClaimStrings{tc.aud}, IssuedAt: jwt.NewNumericDate(time.Now()), ExpiresAt: jwt.NewNumericDate(expiry)}, Type: tc.typ, AuthorizedParty: tc.party}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			token.Header["kid"] = "key1"
			raw, err := token.SignedString(key)
			if err != nil {
				t.Fatal(err)
			}
			sub, err := v.subject(context.Background(), raw)
			if (err == nil) != tc.valid || (tc.valid && sub != "employee") {
				t.Fatalf("subject=%q err=%v", sub, err)
			}
		})
	}
	if _, err := v.subject(context.Background(), "invalid"); err == nil {
		t.Fatal("malformed token accepted")
	}
}
