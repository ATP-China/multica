package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
)

const (
	oidcFlowCookieName = "multica_oidc_flow"
	oidcFlowTTL        = 10 * time.Minute
	oidcFlowMaxSize    = 4096
)

type OIDCFlow struct {
	State        string `json:"state"`
	Nonce        string `json:"nonce"`
	CodeVerifier string `json:"code_verifier"`
	ReturnTo     string `json:"return_to"`
	Feishu       bool   `json:"feishu,omitempty"`
	ExpiresAt    int64  `json:"exp"`
}

func (f OIDCFlow) valid() bool {
	state, hasPrefix := strings.CutPrefix(f.State, "oidc.")
	if !hasPrefix || state == "" || f.Nonce == "" || f.CodeVerifier == "" {
		return false
	}
	if strings.ContainsAny(f.ReturnTo, "\\#") || strings.ContainsFunc(f.ReturnTo, unicode.IsControl) {
		return false
	}
	u, err := url.Parse(f.ReturnTo)
	return err == nil && !u.IsAbs() && u.Host == "" && u.EscapedPath() == "/login"
}

func oidcFlowSignature(payload string) []byte {
	mac := hmac.New(sha256.New, JWTSecret())
	mac.Write([]byte("multica:oidc-flow:v1\x00"))
	mac.Write([]byte(payload))
	return mac.Sum(nil)
}

func oidcFlowCookie() *http.Cookie {
	return &http.Cookie{
		Name:     oidcFlowCookieName,
		Path:     "/auth/oidc",
		Domain:   cookieDomain(),
		HttpOnly: true,
		Secure:   isSecureCookie(),
		SameSite: http.SameSiteLaxMode,
	}
}

func SetOIDCFlowCookie(w http.ResponseWriter, flow OIDCFlow) error {
	if !flow.valid() {
		return errors.New("invalid OIDC flow")
	}
	deadline := time.Now().Add(oidcFlowTTL)
	flow.ExpiresAt = deadline.Unix()
	data, err := json.Marshal(flow)
	if err != nil {
		return err
	}
	payload := base64.RawURLEncoding.EncodeToString(data)
	cookie := oidcFlowCookie()
	cookie.Value = payload + "." + base64.RawURLEncoding.EncodeToString(oidcFlowSignature(payload))
	cookie.Expires = deadline
	cookie.MaxAge = int(oidcFlowTTL.Seconds())
	if err := cookie.Valid(); err != nil {
		return err
	}
	if len(cookie.String()) > oidcFlowMaxSize {
		return errors.New("OIDC flow cookie exceeds 4096 bytes")
	}
	http.SetCookie(w, cookie)
	return nil
}

func ReadOIDCFlowCookie(r *http.Request) (OIDCFlow, error) {
	var flow OIDCFlow
	cookie, err := r.Cookie(oidcFlowCookieName)
	if err != nil {
		return flow, err
	}
	if len(cookie.Value) > oidcFlowMaxSize {
		return flow, errors.New("OIDC flow cookie exceeds 4096 bytes")
	}
	payload, signature, ok := strings.Cut(cookie.Value, ".")
	sig, err := base64.RawURLEncoding.Strict().DecodeString(signature)
	if !ok || err != nil || !hmac.Equal(oidcFlowSignature(payload), sig) {
		return flow, errors.New("invalid OIDC flow signature")
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(payload)
	if err != nil || json.Unmarshal(data, &flow) != nil || !flow.valid() {
		return OIDCFlow{}, errors.New("invalid OIDC flow payload")
	}
	if time.Now().Unix() >= flow.ExpiresAt {
		return OIDCFlow{}, errors.New("expired OIDC flow")
	}
	return flow, nil
}

func ClearOIDCFlowCookie(w http.ResponseWriter) {
	cookie := oidcFlowCookie()
	cookie.Expires = time.Unix(1, 0)
	cookie.MaxAge = -1
	http.SetCookie(w, cookie)
}
