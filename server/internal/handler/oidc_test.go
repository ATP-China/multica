package handler

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/multica-ai/multica/server/internal/auth"
	obsmetrics "github.com/multica-ai/multica/server/internal/metrics"
	"github.com/multica-ai/multica/server/internal/middleware"
	"github.com/multica-ai/multica/server/internal/testutil"
)

func configureOIDCTest(t *testing.T, issuer string) {
	t.Helper()
	t.Setenv("OIDC_ISSUER_URL", issuer)
	t.Setenv("OIDC_CLIENT_ID", "multica-test")
	t.Setenv("OIDC_CLIENT_SECRET", "test-client-secret")
	t.Setenv("OIDC_REDIRECT_URI", "https://app.example.test/auth/oidc/callback")
	t.Setenv("OIDC_PROVIDER_NAME", "")
	t.Setenv("OIDC_SCOPES", "")
	t.Setenv("OIDC_REQUIRE_VERIFIED_EMAIL", "")
	t.Setenv("OIDC_ALLOWED_GROUPS", "")
	t.Setenv("OIDC_GROUPS_CLAIM", "")
}

func TestOIDCStatus(t *testing.T) {
	h := &Handler{}
	configureOIDCTest(t, "https://idp.example.test/realms/team")
	requestStatus := func(want string) {
		t.Helper()
		w := httptest.NewRecorder()
		h.OIDCStatus(w, httptest.NewRequest(http.MethodGet, "/auth/oidc/status", nil))
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" ||
			strings.TrimSpace(w.Body.String()) != want {
			t.Fatalf("unexpected status response %d %s", w.Code, w.Body.String())
		}
	}
	requestStatus(`{"enabled":true,"provider_name":"SSO"}`)
	t.Setenv("OIDC_PROVIDER_NAME", "Keycloak")
	requestStatus(`{"enabled":true,"provider_name":"Keycloak"}`)

	for _, key := range []string{"OIDC_ISSUER_URL", "OIDC_CLIENT_ID", "OIDC_CLIENT_SECRET", "OIDC_REDIRECT_URI"} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, "")
			requestStatus(`{"enabled":false}`)
		})
	}
	for _, raw := range []string{
		"http://idp.example.test", "//localhost", "https://user:password@idp.example.test",
		"https://idp.example.test?", "https://idp.example.test#fragment", "https://",
		"http://127.0.0.2", "http://localhost.example.test",
	} {
		t.Run(raw, func(t *testing.T) {
			t.Setenv("OIDC_ISSUER_URL", raw)
			requestStatus(`{"enabled":false}`)
		})
	}
	for _, loopback := range []string{"http://localhost:8000", "http://127.0.0.1:8000", "http://[::1]:8000"} {
		t.Run(loopback, func(t *testing.T) {
			t.Setenv("OIDC_ISSUER_URL", loopback)
			requestStatus(`{"enabled":true,"provider_name":"Keycloak"}`)
		})
	}
	t.Setenv("OIDC_REDIRECT_URI", "https://app.example.test/auth/oidc/callback?another=1")
	requestStatus(`{"enabled":false}`)
}

type oidcTestProvider struct {
	discovery atomic.Int32
	flow      atomic.Pointer[auth.OIDCFlow]
}

type oidcTestClaims struct {
	email, userInfoEmail, tokenNonce, userInfoSubject, audience string
	verified, userInfoVerified                                  bool
	groups, userInfoGroups                                      []string
	tokenError, userInfoError, badSignature                     bool
}

func startOIDCTestProvider(t *testing.T, key *rsa.PrivateKey, claims oidcTestClaims) *oidcTestProvider {
	t.Helper()
	fixture := &oidcTestProvider{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		issuer := "http://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		var response any
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			fixture.discovery.Add(1)
			response = map[string]any{
				"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
				"token_endpoint": issuer + "/token", "userinfo_endpoint": issuer + "/userinfo",
				"jwks_uri": issuer + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"},
			}
		case "/token":
			flow := fixture.flow.Load()
			id, secret, ok := r.BasicAuth()
			if err := r.ParseForm(); err != nil || flow == nil || !ok ||
				id != "multica-test" || secret != "test-client-secret" ||
				r.Form.Get("grant_type") != "authorization_code" ||
				r.Form.Get("redirect_uri") != "https://app.example.test/auth/oidc/callback" ||
				r.Form.Get("code") != "test-authorization-code" ||
				r.Form.Get("code_verifier") != flow.CodeVerifier {
				t.Error("token endpoint did not receive the expected authorization and PKCE parameters")
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if claims.tokenError {
				w.WriteHeader(http.StatusBadRequest)
				response = map[string]string{"error": "invalid_grant", "error_description": "do-not-log test-client-secret test-authorization-code"}
				break
			}
			nonce := flow.Nonce
			if claims.tokenNonce != "" {
				nonce = claims.tokenNonce
			}
			audience := id
			if claims.audience != "" {
				audience = claims.audience
			}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
				"iss": issuer, "aud": audience, "sub": "oidc-user-1", "nonce": nonce,
				"iat": time.Now().Unix(), "exp": time.Now().Add(time.Minute).Unix(),
				"email": claims.email, "email_verified": claims.verified, "teams": claims.groups,
			})
			raw, err := token.SignedString(key)
			if err != nil {
				t.Errorf("sign test ID token: %v", err)
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if claims.badSignature {
				raw = raw[:strings.LastIndexByte(raw, '.')+1] + base64.RawURLEncoding.EncodeToString(make([]byte, key.Size()))
			}
			response = map[string]string{"access_token": "test-access-token", "token_type": "Bearer", "id_token": raw}
		case "/keys":
			response = map[string]any{"keys": []map[string]string{{
				"kty": "RSA", "alg": "RS256",
				"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
				"e": "AQAB",
			}}}
		case "/userinfo":
			if r.Header.Get("Authorization") != "Bearer test-access-token" {
				t.Error("UserInfo did not receive the exchanged access token")
			}
			if claims.userInfoError {
				w.WriteHeader(http.StatusBadGateway)
				response = map[string]string{"error": "do-not-log test-access-token"}
				break
			}
			subject := claims.userInfoSubject
			if subject == "" {
				subject = "oidc-user-1"
			}
			response = map[string]any{
				"sub": subject, "email": claims.userInfoEmail, "email_verified": claims.userInfoVerified,
				"name": "OIDC User", "picture": "https://idp.example.test/avatar.png", "teams": claims.userInfoGroups,
			}
		default:
			t.Errorf("unexpected provider route: %s", r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if err := json.NewEncoder(w).Encode(response); err != nil {
			t.Errorf("encode provider response: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	configureOIDCTest(t, server.URL)
	return fixture
}

func beginOIDCTestLogin(t *testing.T, h *Handler, provider *oidcTestProvider, params url.Values) (*http.Cookie, *url.URL) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/auth/oidc/login?"+params.Encode(), nil)
	w := httptest.NewRecorder()
	h.OIDCLogin(w, r)
	if w.Code != http.StatusFound || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected login response: %d", w.Code)
	}
	location, err := w.Result().Location()
	if err != nil || location.Path != "/authorize" {
		t.Fatalf("expected redirect to authorization endpoint: %s (%v)", w.Header().Get("Location"), err)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "multica_oidc_flow" {
		t.Fatal("expected one flow cookie")
	}
	r.AddCookie(cookies[0])
	flow, err := auth.ReadOIDCFlowCookie(r)
	if err != nil {
		t.Fatal(err)
	}
	provider.flow.Store(&flow)
	query := location.Query()
	challenge := sha256.Sum256([]byte(flow.CodeVerifier))
	if query.Get("state") != flow.State || !strings.HasPrefix(flow.State, "oidc.") ||
		query.Get("nonce") != flow.Nonce || query.Get("code_challenge_method") != "S256" ||
		query.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(challenge[:]) ||
		query.Get("redirect_uri") != "https://app.example.test/auth/oidc/callback" ||
		query.Get("client_id") != "multica-test" || query.Get("response_type") != "code" ||
		query.Has("code_verifier") || query.Has("client_secret") {
		t.Fatal("invalid authorization parameters")
	}
	return cookies[0], location
}

func getOIDCTestCallback(t *testing.T, h *Handler, cookie *http.Cookie, params url.Values) (*http.Response, *url.URL) {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, "/auth/oidc/callback?"+params.Encode(), nil)
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	h.OIDCCallback(w, r)
	response := w.Result()
	location, err := response.Location()
	if err != nil || response.StatusCode != http.StatusFound || response.Header.Get("Cache-Control") != "no-store" ||
		response.Header.Get("Referrer-Policy") != "no-referrer" || location.Path != "/login" || location.Host != "" {
		t.Fatalf("unexpected callback redirect: %d %s (%v)", response.StatusCode, response.Header.Get("Location"), err)
	}
	cookies := response.Cookies()
	if len(cookies) == 0 || cookies[0].Name != "multica_oidc_flow" || cookies[0].MaxAge >= 0 {
		t.Fatal("callback did not clear the flow cookie")
	}
	if location.Query().Has("sso_error") && len(cookies) != 1 {
		t.Fatal("failed callback issued a session")
	}
	return response, location
}

func TestOIDCCallback(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*oidcTestClaims)
		want   string
	}{
		{"invalid code", func(c *oidcTestClaims) { c.tokenError = true }, "invalid_code"},
		{"invalid nonce", func(c *oidcTestClaims) { c.tokenNonce = "another-nonce" }, "invalid_state"},
		{"wrong audience", func(c *oidcTestClaims) { c.audience = "another-client" }, "login_failed"},
		{"invalid signature", func(c *oidcTestClaims) { c.badSignature = true }, "login_failed"},
		{"different subject", func(c *oidcTestClaims) { c.userInfoSubject = "other-user" }, "identity_mismatch"},
		{"different email", func(c *oidcTestClaims) { c.userInfoEmail = "other@example.test" }, "identity_mismatch"},
		{"missing email", func(c *oidcTestClaims) { c.email = ""; c.userInfoEmail = "" }, "no_email"},
		{"unverified email", func(c *oidcTestClaims) { c.userInfoVerified = false }, "email_unverified"},
		{"different group", func(c *oidcTestClaims) { c.userInfoGroups = []string{"engineering"} }, "group_not_allowed"},
		{"closed signup", func(c *oidcTestClaims) { c.email = "new-oidc-user@example.test"; c.userInfoEmail = c.email }, "signup_prohibited"},
		{"userinfo unavailable", func(c *oidcTestClaims) { c.userInfoError = true }, ""},
		{"successful sign-in", func(c *oidcTestClaims) { c.email = "" }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const email = "existing-oidc-user@example.test"
			userID := dbfx.User(t, "Existing User", email)
			claims := oidcTestClaims{
				email: email, userInfoEmail: email, verified: true, userInfoVerified: true,
				groups: []string{"Engineering"}, userInfoGroups: []string{"Engineering"},
			}
			tc.change(&claims)
			provider := startOIDCTestProvider(t, key, claims)
			t.Setenv("OIDC_SCOPES", "profile email")
			t.Setenv("OIDC_ALLOWED_GROUPS", " Engineering, Operations ")
			t.Setenv("OIDC_GROUPS_CLAIM", "teams")
			h := newTestHandler(Config{AllowSignup: false})
			h.Queries = testHandler.Queries
			cookie, authorize := beginOIDCTestLogin(t, h, provider, url.Values{
				"next": {"/team/issues"}, "platform": {"desktop"}, "desktop_nonce": {"desktop-attempt"},
				"cli_callback": {"http://127.0.0.1:4331/return"}, "cli_state": {"cli-attempt"}, "untrusted": {"ignored"},
			})
			if got := authorize.Query().Get("scope"); got != "openid profile email" {
				t.Fatalf("unexpected scopes: %q", got)
			}
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			defer slog.SetDefault(previous)
			response, location := getOIDCTestCallback(t, h, cookie, url.Values{
				"state": {authorize.Query().Get("state")}, "code": {"test-authorization-code"},
			})
			query := location.Query()
			if query.Get("sso_error") != tc.want || query.Get("next") != "/team/issues" ||
				query.Get("platform") != "desktop" || query.Get("desktop_nonce") != "desktop-attempt" ||
				query.Get("cli_callback") != "http://127.0.0.1:4331/return" || query.Get("cli_state") != "cli-attempt" ||
				query.Has("untrusted") || provider.discovery.Load() != 1 {
				t.Fatalf("unexpected callback location or repeated discovery: %s, discoveries=%d", location, provider.discovery.Load())
			}
			for _, secret := range []string{"test-client-secret", "test-authorization-code", "test-access-token", "do-not-log"} {
				if strings.Contains(logs.String(), secret) {
					t.Fatal("provider credentials or raw error details were logged")
				}
			}
			if tc.want != "" {
				if !strings.Contains(logs.String(), "reason=") || !strings.Contains(logs.String(), "sso_error="+tc.want) {
					t.Fatal("failed callback did not log a diagnostic")
				}
				return
			}
			meReq := httptest.NewRequest(http.MethodGet, "/api/me", nil)
			for _, cookie := range response.Cookies() {
				meReq.AddCookie(cookie)
			}
			protected := middleware.Auth(h.Queries, nil, nil)(http.HandlerFunc(h.GetMe))
			var me UserResponse
			testutil.Call(t, protected.ServeHTTP, meReq).Want(http.StatusOK).JSON(&me)
			if me.ID != userID || me.Email != email || me.Name != "Existing User" {
				t.Fatalf("session did not authenticate the expected account: %v", me)
			}
		})
	}
}

func TestOIDCSignupHonorsAllowlistAndCompletesProfile(t *testing.T) {
	const email = "new-oidc-signup@example.test"
	dbfx.Cleanup(t, `DELETE FROM "user" WHERE email = $1`, email)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	provider := startOIDCTestProvider(t, key, oidcTestClaims{email: email, userInfoEmail: email})
	t.Setenv("OIDC_REQUIRE_VERIFIED_EMAIL", "false")
	h := newTestHandler(Config{AllowSignup: true})
	h.Queries, h.Metrics = testHandler.Queries, obsmetrics.NewBusinessMetrics()
	signupCount := func() float64 {
		var count float64
		for _, m := range obsmetrics.GatherForTest(t, h.Metrics)["multica_signup_total"].GetMetric() {
			count += m.GetCounter().GetValue()
		}
		return count
	}
	allowlist, err := auth.ParseAccessAllowlist("*@another.example.test", nil)
	if err != nil {
		t.Fatal(err)
	}
	auth.SetAccessAllowlist(allowlist)
	t.Cleanup(func() { auth.SetAccessAllowlist(nil) })
	login := func() (*http.Response, *url.URL) {
		cookie, authorize := beginOIDCTestLogin(t, h, provider, nil)
		return getOIDCTestCallback(t, h, cookie, url.Values{
			"state": {authorize.Query().Get("state")}, "code": {"test-authorization-code"},
		})
	}
	if _, location := login(); location.Query().Get("sso_error") != "email_not_allowed" || signupCount() != 0 {
		t.Fatalf("access allowlist did not block signup: %s", location)
	}
	auth.SetAccessAllowlist(nil)
	response, location := login()
	if location.String() != "/login" || signupCount() != 1 {
		t.Fatalf("expected one successful signup: %s, count %g", location, signupCount())
	}
	meReq := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	for _, cookie := range response.Cookies() {
		meReq.AddCookie(cookie)
	}
	protected := middleware.Auth(h.Queries, nil, nil)(http.HandlerFunc(h.GetMe))
	var me UserResponse
	testutil.Call(t, protected.ServeHTTP, meReq).Want(http.StatusOK).JSON(&me)
	if me.Email != email || me.Name != "OIDC User" ||
		me.AvatarURL == nil || *me.AvatarURL != "https://idp.example.test/avatar.png" {
		t.Fatal("first sign-in did not create the expected account and profile")
	}
}

func TestOIDCLoginAndCallbackRejectInvalidRequests(t *testing.T) {
	h := &Handler{}
	configureOIDCTest(t, "https://idp.example.test")
	t.Setenv("OIDC_CLIENT_SECRET", "")
	w := httptest.NewRecorder()
	h.OIDCLogin(w, httptest.NewRequest(http.MethodGet, "/auth/oidc/login?next=%2F%5Cexternal.test&platform=web", nil))
	if w.Code != http.StatusFound || w.Header().Get("Location") != "/login?sso_error=not_configured" {
		t.Fatalf("invalid login redirect: %d %s", w.Code, w.Header().Get("Location"))
	}

	t.Setenv("OIDC_CLIENT_SECRET", "test-client-secret")
	_, location := getOIDCTestCallback(t, h, nil, url.Values{"state": {"some-state"}, "code": {"test-authorization-code"}})
	if location.String() != "/login?sso_error=invalid_state" {
		t.Fatalf("missing flow returned %s", location)
	}
	w = httptest.NewRecorder()
	err := auth.SetOIDCFlowCookie(w, auth.OIDCFlow{
		State: "oidc.some-state", Nonce: "nonce", CodeVerifier: "verifier", ReturnTo: "/login?platform=desktop&desktop_nonce=attempt",
	})
	if err != nil {
		t.Fatal(err)
	}
	cookie := w.Result().Cookies()[0]
	for _, tc := range []struct {
		params url.Values
		code   string
	}{
		{url.Values{"state": {"wrong"}, "code": {"code"}}, "invalid_state"},
		{url.Values{"state": {"oidc.some-state"}}, "invalid_code"},
		{url.Values{"state": {"oidc.some-state"}, "error": {"access_denied"}}, "access_denied"},
	} {
		_, location := getOIDCTestCallback(t, h, cookie, tc.params)
		if location.Query().Get("sso_error") != tc.code || location.Query().Get("desktop_nonce") != "attempt" {
			t.Fatalf("unexpected callback error location: %s", location)
		}
	}
}

func TestOIDCDiscoveryRejectsRedirectsAndUnsafeEndpoint(t *testing.T) {
	for _, mode := range []string{"redirect", "unsafe endpoint"} {
		t.Run(mode, func(t *testing.T) {
			var redirected atomic.Bool
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/redirected" {
					redirected.Store(true)
					return
				}
				if mode == "redirect" {
					http.Redirect(w, r, "/redirected", http.StatusFound)
					return
				}
				issuer := "http://" + r.Host
				writeJSON(w, http.StatusOK, map[string]string{
					"issuer": issuer, "authorization_endpoint": issuer + "/authorize",
					"token_endpoint": "http://insecure.example.test/token", "jwks_uri": issuer + "/keys",
				})
			}))
			t.Cleanup(server.Close)
			configureOIDCTest(t, server.URL)
			w := httptest.NewRecorder()
			(&Handler{}).OIDCLogin(w, httptest.NewRequest(http.MethodGet, "/auth/oidc/login", nil))
			if w.Code != http.StatusFound || w.Header().Get("Location") != "/login?sso_error=login_failed" ||
				len(w.Result().Cookies()) != 0 || redirected.Load() {
				t.Fatal("unsafe discovery was accepted or followed")
			}
		})
	}
}
