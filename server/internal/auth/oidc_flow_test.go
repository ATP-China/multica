package auth

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestOIDCFlowCookieRoundTrip(t *testing.T) {
	t.Setenv("FRONTEND_ORIGIN", "https://app.example.test")
	t.Setenv("COOKIE_DOMAIN", "app.example.test")
	flow := OIDCFlow{
		State: "oidc.state", Nonce: "nonce", CodeVerifier: "verifier",
		ReturnTo: "/login?next=%2Fteam%2Fissues&platform=desktop&desktop_nonce=desktop",
	}
	w := httptest.NewRecorder()
	if err := SetOIDCFlowCookie(w, flow); err != nil {
		t.Fatal(err)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected one flow cookie, got %d", len(cookies))
	}
	cookie := cookies[0]
	if cookie.Name != "multica_oidc_flow" || !cookie.HttpOnly || !cookie.Secure ||
		cookie.Domain != "app.example.test" || cookie.Path != "/auth/oidc" ||
		cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge != 600 {
		t.Fatal("flow cookie missing scope, security attributes, or TTL")
	}
	r := httptest.NewRequest(http.MethodGet, "https://app.example.test/auth/oidc/callback", nil)
	r.AddCookie(cookie)
	got, err := ReadOIDCFlowCookie(r)
	flow.ExpiresAt = cookie.Expires.Unix()
	if err != nil || got != flow || time.Until(cookie.Expires) < 9*time.Minute {
		t.Fatalf("flow did not round trip: %v", err)
	}
	w = httptest.NewRecorder()
	ClearOIDCFlowCookie(w)
	cleared := w.Result().Cookies()[0]
	if cleared.Name != cookie.Name || cleared.Path != cookie.Path ||
		cleared.Domain != cookie.Domain || cleared.Secure != cookie.Secure ||
		cleared.SameSite != cookie.SameSite || !cleared.HttpOnly ||
		cleared.Value != "" || cleared.MaxAge >= 0 || cleared.Expires.After(time.Now()) {
		t.Fatal("clear cookie does not expire the original cookie")
	}
}

func TestOIDCFlowCookieRejectsInvalidDestinationsAndOversize(t *testing.T) {
	for _, dest := range []string{
		"https://elsewhere.test/login", "//elsewhere.test/login", "/login-other",
		"/login/../elsewhere", "/log%69n", "/login#external", "/login\r\n",
		"/login?next=" + strings.Repeat("a", 4096),
	} {
		w := httptest.NewRecorder()
		err := SetOIDCFlowCookie(w, OIDCFlow{
			State: "oidc.state", Nonce: "nonce", CodeVerifier: "verifier", ReturnTo: dest,
		})
		if err == nil || len(w.Header().Values("Set-Cookie")) != 0 {
			t.Errorf("unsafe or oversized flow was accepted (destination length %d)", len(dest))
		}
	}
}

func TestOIDCFlowCookieRejectsUntrustedState(t *testing.T) {
	flow := OIDCFlow{State: "oidc.state", Nonce: "nonce", CodeVerifier: "verifier", ReturnTo: "/login"}
	w := httptest.NewRecorder()
	if err := SetOIDCFlowCookie(w, flow); err != nil {
		t.Fatal(err)
	}
	valid := w.Result().Cookies()[0].Value
	flow.ExpiresAt = time.Now().Add(-time.Minute).Unix()
	data, err := json.Marshal(flow)
	if err != nil {
		t.Fatal(err)
	}
	payload := base64.RawURLEncoding.EncodeToString(data)
	expired := payload + "." + base64.RawURLEncoding.EncodeToString(oidcFlowSignature(payload))
	badSignature := strings.Replace(valid, ".", ".x", 1)
	wrongDomain := payload + "." + base64.RawURLEncoding.EncodeToString(make([]byte, 32))

	for label, value := range map[string]string{
		"missing": "", "malformed": "not-signed", "tampered": badSignature,
		"expired": expired, "wrong signing context": wrongDomain, "oversized": strings.Repeat("x", 4097),
	} {
		t.Run(label, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/auth/oidc/callback", nil)
			if value != "" {
				r.AddCookie(&http.Cookie{Name: "multica_oidc_flow", Value: value})
			}
			if got, err := ReadOIDCFlowCookie(r); err == nil || got != (OIDCFlow{}) {
				t.Fatal("untrusted flow was accepted")
			}
		})
	}
}
