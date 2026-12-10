package handler

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"

	"github.com/multica-ai/multica/server/internal/auth"
)

type feishuExchangeTransport func(*http.Request) (*http.Response, error)

func (f feishuExchangeTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestOIDCFeishuLoginFallsBackAndRequiresMatchingBrowserState(t *testing.T) {
	configureOIDCTest(t, "https://sso.example.test/realms/example")
	t.Setenv("OIDC_FEISHU_APP_ID", "cli_test")
	t.Setenv("OIDC_FEISHU_APP_SECRET", "test-feishu-secret")
	t.Setenv("OIDC_FEISHU_TENANT_KEY", "test-tenant")
	t.Setenv("OIDC_FEISHU_SIGNING_KEY_FILE", "test-key-unavailable.pem")

	h := &Handler{}
	r := httptest.NewRequest(http.MethodGet, "/auth/oidc/login?entry=feishu&next=%2Fteam%2Fissues", nil)
	r.Header.Set("User-Agent", "Lark/8.9.13")
	w := httptest.NewRecorder()
	h.OIDCLogin(w, r)
	if w.Code != http.StatusFound || w.Header().Get("Location") != feishuLoginPath || len(w.Result().Cookies()) != 1 {
		t.Fatal("Feishu entry did not start a browser flow")
	}
	cookie := w.Result().Cookies()[0]
	r = httptest.NewRequest(http.MethodGet, feishuLoginPath, nil)
	r.Header.Set("User-Agent", "Lark/8.9.13")
	r.AddCookie(cookie)
	w = httptest.NewRecorder()
	h.OIDCFeishuPage(w, r)
	page := w.Body.String()
	if w.Code != http.StatusOK || w.Header().Get("Referrer-Policy") != "no-referrer" ||
		!strings.Contains(page, "requestAccess") || !strings.Contains(page, "/auth/oidc/feishu") ||
		!strings.Contains(page, "sso_error=login_failed") || strings.Contains(page, "test-feishu-secret") {
		t.Fatal("Feishu login did not produce a safe in-app authorization page")
	}
	flow, err := auth.ReadOIDCFlowCookie(r)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, userAgent, state, errorCode string
	}{
		{"other browser", "Chrome/147.0", flow.State, "invalid_state"},
		{"other flow", "Lark/8.9.13", "another-state", "invalid_state"},
		{"key unavailable", "Lark/8.9.13", flow.State, "not_configured"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			form := url.Values{"state": {tc.state}, "code": {"test-code"}}
			r := httptest.NewRequest(http.MethodPost, "/auth/oidc/feishu", strings.NewReader(form.Encode()))
			r.AddCookie(cookie)
			r.Header.Set("User-Agent", tc.userAgent)
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			h.OIDCFeishuCallback(w, r)
			if w.Code != http.StatusFound || w.Header().Get("Location") != "/login?next=%2Fteam%2Fissues&sso_error="+tc.errorCode {
				t.Fatalf("unexpected callback status or location: %d %q", w.Code, w.Header().Get("Location"))
			}
			if cookies := w.Result().Cookies(); len(cookies) != 1 || cookies[0].MaxAge >= 0 {
				t.Fatal("failed Feishu login did not clear its flow cookie")
			}
		})
	}
}

func TestOIDCFeishuVerifiesTenantWithTheProvider(t *testing.T) {
	cfg := feishuLoginConfig{appID: "cli_test", appSecret: "test-feishu-secret", tenantKey: "test-tenant"}
	for _, tc := range []struct {
		name, identity string
		want           bool
	}{
		{"verified", `{"code":0,"data":{"open_id":"pilot-open-id","tenant_key":"test-tenant","user_id":"tenant-user"}}`, true},
		{"different tenant", `{"code":0,"data":{"open_id":"pilot-open-id","tenant_key":"other-tenant"}}`, false},
		{"missing identifier", `{"code":0,"data":{"tenant_key":"test-tenant"}}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: feishuExchangeTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case feishuTokenURL:
					var payload map[string]string
					if r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" ||
						json.NewDecoder(r.Body).Decode(&payload) != nil || payload["client_id"] != cfg.appID ||
						payload["client_secret"] != cfg.appSecret || payload["code"] != "test-code" ||
						payload["grant_type"] != "authorization_code" {
						t.Fatal("invalid Feishu authorization code exchange")
					}
					return feishuTestJSON(`{"code":0,"access_token":"test-user-token","token_type":"Bearer"}`), nil
				case feishuUserInfoURL:
					if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer test-user-token" {
						t.Fatal("userinfo must use the issued Feishu user token")
					}
					return feishuTestJSON(tc.identity), nil
				default:
					t.Fatal("unexpected Feishu API endpoint")
					return nil, nil
				}
			})}
			id, ok := cfg.verifiedUser(context.Background(), client, "test-code")
			if ok != tc.want || (ok && (id.OpenID != "pilot-open-id" || id.UserID != "tenant-user" || id.TenantKey != "test-tenant")) {
				t.Fatalf("unexpected Feishu identity result: %+v %v", id, ok)
			}
		})
	}
}

func TestOIDCFeishuPresentsAShortAssertionToKeycloak(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "multica-test" || pass != "test-client-secret" ||
			r.ParseForm() != nil || r.Form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" ||
			r.Form.Get("scope") != "openid profile email" {
			t.Error("expected confidential Keycloak JWT grant with OIDC scopes")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var claims jwt.RegisteredClaims
		audience := "http://" + r.Host + r.URL.Path
		_, err := jwt.ParseWithClaims(r.Form.Get("assertion"), &claims, func(*jwt.Token) (any, error) {
			return &key.PublicKey, nil
		}, jwt.WithAudience(audience), jwt.WithIssuer("https://app.example.test/auth/oidc/feishu"),
			jwt.WithValidMethods([]string{"ES256"}), jwt.WithExpirationRequired(), jwt.WithSubject("pilot-open-id"))
		if err != nil || claims.ID == "" || claims.IssuedAt == nil ||
			claims.ExpiresAt.Sub(claims.IssuedAt.Time).Seconds() != 60 {
			t.Errorf("unexpected identity assertion: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"access_token":"test-access","id_token":"test-id","token_type":"Bearer"}`)
	}))
	t.Cleanup(receiver.Close)
	configureOIDCTest(t, receiver.URL)
	cfg, err := loadOIDCConfig()
	if err != nil {
		t.Fatal(err)
	}
	token, err := cfg.feishuKeycloakToken(context.Background(), receiver.URL+"/token", key, "pilot-open-id")
	if err != nil || token.AccessToken != "test-access" || token.Extra("id_token") != "test-id" {
		t.Fatalf("expected Keycloak token response: %v", err)
	}
}

func feishuTestJSON(body string) *http.Response {
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}
}
