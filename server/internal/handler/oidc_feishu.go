package handler

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/oauth2"

	"github.com/multica-ai/multica/server/internal/auth"
)

const (
	feishuSDKURL      = "https://lf-scm-cn.feishucdn.com/lark/op/h5-js-sdk-1.5.44.js"
	feishuSDKDigest   = "sha384-LshLiNJQmIA2YxKDTjIjiXxpv5wB8e2sqFSyBMwKB/QvpuYFM0RD6jxwHVSJRqui"
	feishuTokenURL    = "https://open.feishu.cn/open-apis/authen/v2/oauth/token"
	feishuUserInfoURL = "https://open.feishu.cn/open-apis/authen/v1/user_info"
	feishuLoginPath   = "/auth/oidc/feishu"
)

var feishuBrowser = regexp.MustCompile(`\bLark/\d`)

type feishuLoginConfig struct {
	appID, appSecret, tenantKey string
	key                         *ecdsa.PrivateKey
	bindTenant                  bool
}

type feishuVerifiedUser struct {
	OpenID    string `json:"open_id"`
	TenantKey string `json:"tenant_key"`
	UserID    string `json:"user_id"`
}

func feishuLoginConfigured() bool {
	return strings.HasPrefix(os.Getenv("OIDC_FEISHU_APP_ID"), "cli_") &&
		os.Getenv("OIDC_FEISHU_APP_SECRET") != "" && os.Getenv("OIDC_FEISHU_TENANT_KEY") != "" &&
		os.Getenv("OIDC_FEISHU_SIGNING_KEY_FILE") != ""
}

func loadFeishuLoginConfig() (feishuLoginConfig, error) {
	if !feishuLoginConfigured() {
		return feishuLoginConfig{}, errors.New("Feishu sign-in is not configured")
	}
	data, err := os.ReadFile(os.Getenv("OIDC_FEISHU_SIGNING_KEY_FILE"))
	if err != nil {
		return feishuLoginConfig{}, errors.New("Feishu signing key is unavailable")
	}
	key, err := jwt.ParseECPrivateKeyFromPEM(data)
	if err != nil || key.Curve.Params().BitSize != 256 {
		return feishuLoginConfig{}, errors.New("Feishu signing key must use the P-256 curve")
	}
	return feishuLoginConfig{
		appID: os.Getenv("OIDC_FEISHU_APP_ID"), appSecret: os.Getenv("OIDC_FEISHU_APP_SECRET"),
		tenantKey: os.Getenv("OIDC_FEISHU_TENANT_KEY"), key: key, bindTenant: issueFeishuGroupInstallationID().Valid,
	}, nil
}

func (h *Handler) beginFeishuLogin(w http.ResponseWriter, r *http.Request, returnTo string) {
	flow := auth.OIDCFlow{
		State: "oidc." + oauth2.GenerateVerifier(), Nonce: oauth2.GenerateVerifier(),
		CodeVerifier: oauth2.GenerateVerifier(), ReturnTo: returnTo, Feishu: true,
	}
	if err := auth.SetOIDCFlowCookie(w, flow); err != nil {
		oidcRedirectError(w, r, returnTo, "login_failed", "Feishu flow cookie could not be set")
		return
	}
	http.Redirect(w, r, feishuLoginPath, http.StatusFound)
}

func (h *Handler) OIDCFeishuPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	flow, err := auth.ReadOIDCFlowCookie(r)
	if err != nil || !flow.Feishu || !feishuBrowser.MatchString(r.UserAgent()) {
		oidcRedirectError(w, r, "/login", "invalid_state", "invalid Feishu login state")
		return
	}
	data := struct {
		Nonce, AppID, State, Callback, Fallback, SDK, SDKDigest string
		BindTenant                                              bool
	}{
		Nonce: oauth2.GenerateVerifier(), AppID: os.Getenv("OIDC_FEISHU_APP_ID"), State: flow.State,
		Callback: feishuLoginPath, Fallback: oidcErrorLocation(flow.ReturnTo, "login_failed"),
		SDK: feishuSDKURL, SDKDigest: feishuSDKDigest, BindTenant: issueFeishuGroupInstallationID().Valid,
	}
	var page bytes.Buffer
	if err := feishuAuthorizePage.Execute(&page, data); err != nil {
		oidcRedirectError(w, r, flow.ReturnTo, "login_failed", "Feishu authorization page unavailable")
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'; script-src 'nonce-"+data.Nonce+"' 'unsafe-eval'")
	_, _ = page.WriteTo(w)
}

var feishuAuthorizePage = template.Must(template.New("feishu-authorize").Parse(`<!doctype html>
<meta charset="utf-8">
<title>Multica</title>
<form id="feishu-login" method="post" action="{{.Callback}}">
  <input type="hidden" name="state" value="{{.State}}">
  <input type="hidden" name="code">
</form>
<script nonce="{{.Nonce}}">
const form = document.getElementById("feishu-login");
const state = form.elements.state.value;
let finished = false;
const fallback = () => {
  if (finished) return;
  finished = true;
  location.replace({{.Fallback}});
};
setTimeout(fallback, 8000);
const sdk = document.createElement("script");
sdk.nonce = document.currentScript.nonce;
sdk.integrity = {{.SDKDigest}};
sdk.crossOrigin = "anonymous";
sdk.src = {{.SDK}};
sdk.onerror = fallback;
sdk.onload = () => {
  if (!window.h5sdk?.ready) return fallback();
  window.h5sdk.ready(() => {
    if (finished || !window.tt?.requestAccess) return fallback();
    window.tt.requestAccess({
      appID: {{.AppID}}, scopeList: [{{if .BindTenant}}"contact:user.employee_id:readonly"{{end}}], state,
      success(response) {
        if (finished) return;
        if (response?.state !== state || typeof response.code !== "string" || !response.code) return fallback();
        finished = true;
        form.elements.code.value = response.code;
        form.submit();
      },
      fail: fallback,
    });
  });
};
document.head.append(sdk);
</script>
<noscript><a href="{{.Fallback}}">Continue to Multica / 返回 Multica</a></noscript>
`))

func (h *Handler) OIDCFeishuCallback(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	flow, err := auth.ReadOIDCFlowCookie(r)
	returnTo := "/login"
	if err == nil && flow.Feishu {
		auth.ClearOIDCFlowCookie(w)
		returnTo = flow.ReturnTo
	}
	fail := func(code, reason string) { oidcRedirectError(w, r, returnTo, code, reason) }
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	if err != nil || !flow.Feishu || !feishuBrowser.MatchString(r.UserAgent()) ||
		r.ParseForm() != nil || subtle.ConstantTimeCompare([]byte(r.PostForm.Get("state")), []byte(flow.State)) != 1 {
		fail("invalid_state", "invalid Feishu login state")
		return
	}
	code := r.PostForm.Get("code")
	if code == "" {
		fail("invalid_code", "Feishu authorization code is missing")
		return
	}
	cfg, err := loadOIDCConfig()
	if err != nil {
		fail("not_configured", err.Error())
		return
	}
	feishu, err := loadFeishuLoginConfig()
	if err != nil {
		fail("not_configured", err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(oidc.ClientContext(r.Context(), oidcHTTPClient), oidcTimeout)
	defer cancel()
	profile, failure := cfg.feishuIdentity(ctx, feishu, code, r)
	if failure != nil {
		fail(failure.code, failure.reason)
		return
	}
	h.finishOIDCLogin(w, r, profile, returnTo)
}

func (cfg oidcConfig) feishuIdentity(ctx context.Context, feishu feishuLoginConfig, code string, r *http.Request) (oidcProfile, *oidcFailure) {
	user, ok := feishu.verifiedUser(ctx, oidcHTTPClient, code)
	if !ok {
		return oidcProfile{}, &oidcFailure{"login_failed", "Feishu did not verify the user in the configured tenant"}
	}
	if feishu.bindTenant && user.UserID == "" {
		return oidcProfile{}, &oidcFailure{"feishu_binding_unavailable", "Feishu did not supply the tenant user ID"}
	}
	provider, err := discoverOIDC(ctx, cfg.issuer)
	if err != nil {
		return oidcProfile{}, &oidcFailure{"login_failed", err.Error()}
	}
	token, err := cfg.feishuKeycloakToken(ctx, provider.Endpoint().TokenURL, feishu.key, user.OpenID)
	if err != nil {
		return oidcProfile{}, &oidcFailure{"login_failed", err.Error()}
	}
	profile, failure := cfg.oidcTokenIdentity(ctx, provider, token, "", r)
	if failure == nil && feishu.bindTenant {
		if profile.Verified == nil || !*profile.Verified {
			return oidcProfile{}, &oidcFailure{"email_unverified", "provider did not verify the email for the Feishu binding"}
		}
		profile.feishuUser = &user
	}
	return profile, failure
}

func (cfg feishuLoginConfig) verifiedUser(ctx context.Context, client *http.Client, code string) (feishuVerifiedUser, bool) {
	payload, err := json.Marshal(map[string]string{
		"grant_type": "authorization_code", "code": code,
		"client_id": cfg.appID, "client_secret": cfg.appSecret,
	})
	if err != nil {
		return feishuVerifiedUser{}, false
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, feishuTokenURL, bytes.NewReader(payload))
	if err != nil {
		return feishuVerifiedUser{}, false
	}
	request.Header.Set("Content-Type", "application/json")
	var token struct {
		Code        *int   `json:"code"`
		AccessToken string `json:"access_token"`
		TokenType   string `json:"token_type"`
	}
	if !readIdentityResponse(client, request, &token) || token.Code == nil || *token.Code != 0 ||
		token.AccessToken == "" || !strings.EqualFold(token.TokenType, "Bearer") {
		return feishuVerifiedUser{}, false
	}
	request, err = http.NewRequestWithContext(ctx, http.MethodGet, feishuUserInfoURL, nil)
	if err != nil {
		return feishuVerifiedUser{}, false
	}
	request.Header.Set("Authorization", "Bearer "+token.AccessToken)
	var user struct {
		Code *int               `json:"code"`
		Data feishuVerifiedUser `json:"data"`
	}
	ok := readIdentityResponse(client, request, &user) && user.Code != nil && *user.Code == 0 &&
		user.Data.OpenID != "" && user.Data.TenantKey == cfg.tenantKey
	return user.Data, ok
}

func (cfg oidcConfig) feishuKeycloakToken(ctx context.Context, tokenURL string, key *ecdsa.PrivateKey, openID string) (*oauth2.Token, error) {
	issuerURL, err := url.Parse(cfg.oauth.RedirectURL)
	if err != nil {
		return nil, errors.New("invalid Feishu assertion issuer")
	}
	issuerURL.Path = feishuLoginPath
	now := time.Now()
	assertion, err := jwt.NewWithClaims(jwt.SigningMethodES256, jwt.RegisteredClaims{
		Issuer: issuerURL.String(), Subject: openID, Audience: jwt.ClaimStrings{tokenURL},
		ID: oauth2.GenerateVerifier(), IssuedAt: jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(time.Minute)),
	}).SignedString(key)
	if err != nil {
		return nil, errors.New("failed to sign Feishu assertion")
	}
	body := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
		"scope":      {strings.Join(cfg.oauth.Scopes, " ")},
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, tokenURL, strings.NewReader(body.Encode()))
	if err != nil {
		return nil, errors.New("invalid Keycloak token endpoint")
	}
	request.SetBasicAuth(cfg.oauth.ClientID, cfg.oauth.ClientSecret)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var result struct {
		oauth2.Token
		IDToken string `json:"id_token"`
	}
	if !readIdentityResponse(oidcHTTPClient, request, &result) || result.AccessToken == "" || result.IDToken == "" {
		return nil, errors.New("Keycloak did not authorize the linked Feishu identity")
	}
	return result.Token.WithExtra(map[string]any{"id_token": result.IDToken}), nil
}

func readIdentityResponse(client *http.Client, request *http.Request, out any) bool {
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode == http.StatusOK &&
		json.NewDecoder(io.LimitReader(response.Body, 65536)).Decode(out) == nil
}
