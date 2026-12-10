package handler

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/oauth2"

	"github.com/multica-ai/multica/server/internal/analytics"
	"github.com/multica-ai/multica/server/internal/auth"
	"github.com/multica-ai/multica/server/internal/logger"
	obsmetrics "github.com/multica-ai/multica/server/internal/metrics"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

const oidcTimeout = 15 * time.Second

type oidcConfig struct {
	issuer          string
	oauth           oauth2.Config
	name            string
	requireVerified bool
	allowedGroups   []string
	groupsClaim     string
}

func loadOIDCConfig() (oidcConfig, error) {
	cfg := oidcConfig{
		issuer: strings.TrimSpace(os.Getenv("OIDC_ISSUER_URL")),
		oauth: oauth2.Config{
			ClientID:     strings.TrimSpace(os.Getenv("OIDC_CLIENT_ID")),
			ClientSecret: os.Getenv("OIDC_CLIENT_SECRET"),
			RedirectURL:  strings.TrimSpace(os.Getenv("OIDC_REDIRECT_URI")),
			Scopes:       strings.Fields(os.Getenv("OIDC_SCOPES")),
		},
		name:            strings.TrimSpace(os.Getenv("OIDC_PROVIDER_NAME")),
		requireVerified: os.Getenv("OIDC_REQUIRE_VERIFIED_EMAIL") != "false",
		groupsClaim:     strings.TrimSpace(os.Getenv("OIDC_GROUPS_CLAIM")),
	}
	switch {
	case !validOIDCURL(cfg.issuer, true, false):
		return oidcConfig{}, errors.New("OIDC_ISSUER_URL is missing or invalid")
	case cfg.oauth.ClientID == "":
		return oidcConfig{}, errors.New("OIDC_CLIENT_ID is missing")
	case strings.TrimSpace(cfg.oauth.ClientSecret) == "":
		return oidcConfig{}, errors.New("OIDC_CLIENT_SECRET is missing")
	case !validOIDCURL(cfg.oauth.RedirectURL, true, false):
		return oidcConfig{}, errors.New("OIDC_REDIRECT_URI is missing or invalid")
	}
	if cfg.name == "" {
		cfg.name = "SSO"
	}
	if len(cfg.oauth.Scopes) == 0 {
		cfg.oauth.Scopes = []string{oidc.ScopeOpenID, "profile", "email"}
	} else if !slices.Contains(cfg.oauth.Scopes, oidc.ScopeOpenID) {
		cfg.oauth.Scopes = append([]string{oidc.ScopeOpenID}, cfg.oauth.Scopes...)
	}
	if cfg.groupsClaim == "" {
		cfg.groupsClaim = "groups"
	}
	for group := range strings.SplitSeq(os.Getenv("OIDC_ALLOWED_GROUPS"), ",") {
		if group = strings.TrimSpace(group); group != "" {
			cfg.allowedGroups = append(cfg.allowedGroups, group)
		}
	}
	return cfg, nil
}

func validOIDCURL(raw string, allowLoopbackHTTP, allowQuery bool) bool {
	if strings.ContainsAny(raw, "#\\") || strings.ContainsFunc(raw, unicode.IsControl) {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || !allowQuery && (u.ForceQuery || u.RawQuery != "") {
		return false
	}
	if u.Scheme == "https" {
		return true
	}
	host := strings.ToLower(u.Hostname())
	return allowLoopbackHTTP && u.Scheme == "http" && (host == "localhost" || host == "127.0.0.1" || host == "::1")
}

var oidcHTTPClient = &http.Client{
	Timeout: oidcTimeout,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type oidcDiscovery struct {
	issuer   string
	provider *oidc.Provider
}

var oidcProviderCache atomic.Pointer[oidcDiscovery]

func discoverOIDC(ctx context.Context, issuer string) (*oidc.Provider, error) {
	if cached := oidcProviderCache.Load(); cached != nil && cached.issuer == issuer {
		return cached.provider, nil
	}
	provider, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		var mismatch *oidc.IssuerMismatchError
		if errors.As(err, &mismatch) {
			return nil, errors.New("discovery issuer does not match OIDC_ISSUER_URL")
		}
		return nil, fmt.Errorf("discovery failed: %s", oidcUpstreamSummary(err))
	}
	var metadata oidc.ProviderConfig
	if err := provider.Claims(&metadata); err != nil {
		return nil, errors.New("invalid discovery metadata")
	}
	allowHTTP := strings.HasPrefix(issuer, "http://")
	for _, endpoint := range []struct{ name, value string }{
		{"authorization_endpoint", metadata.AuthURL},
		{"token_endpoint", metadata.TokenURL},
		{"jwks_uri", metadata.JWKSURL},
		{"userinfo_endpoint", metadata.UserInfoURL},
	} {
		if endpoint.name == "userinfo_endpoint" && endpoint.value == "" {
			continue
		}
		if !validOIDCURL(endpoint.value, allowHTTP, true) {
			return nil, fmt.Errorf("discovery returned an invalid %s", endpoint.name)
		}
	}
	oidcProviderCache.Store(&oidcDiscovery{issuer: issuer, provider: provider})
	return provider, nil
}

func oidcReturnTo(query url.Values) string {
	params := url.Values{}
	next := query.Get("next")
	if strings.HasPrefix(next, "/") && !strings.HasPrefix(next, "//") &&
		!strings.Contains(next, "\\") && !strings.ContainsFunc(next, unicode.IsControl) {
		params.Set("next", next)
	}
	if query.Get("platform") == "desktop" {
		params.Set("platform", "desktop")
	}
	for _, key := range []string{"desktop_nonce", "cli_callback", "cli_state"} {
		if query.Has(key) {
			params.Set(key, query.Get(key))
		}
	}
	return (&url.URL{Path: "/login", RawQuery: params.Encode()}).String()
}

func oidcWarn(r *http.Request, reason string, attrs ...any) {
	slog.Warn("OIDC sign-in", append(append(logger.RequestAttrs(r), "reason", reason), attrs...)...)
}

func oidcRedirectError(w http.ResponseWriter, r *http.Request, returnTo, code, reason string) {
	oidcWarn(r, reason, "sso_error", code)
	http.Redirect(w, r, oidcErrorLocation(returnTo, code), http.StatusFound)
}

func oidcErrorLocation(returnTo, code string) string {
	u, _ := url.Parse(returnTo)
	query := u.Query()
	query.Set("sso_error", code)
	u.RawQuery = query.Encode()
	return u.String()
}

func (h *Handler) OIDCStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cfg, err := loadOIDCConfig()
	feishuEnabled := feishuLoginConfigured()
	writeJSON(w, http.StatusOK, struct {
		Enabled      bool   `json:"enabled"`
		ProviderName string `json:"provider_name,omitempty"`
		FeishuLogin  bool   `json:"feishu_login_enabled,omitempty"`
	}{Enabled: err == nil, ProviderName: cfg.name, FeishuLogin: err == nil && feishuEnabled})
}

func (h *Handler) OIDCLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	query := r.URL.Query()
	returnTo := oidcReturnTo(query)
	cfg, err := loadOIDCConfig()
	if err != nil {
		oidcRedirectError(w, r, returnTo, "not_configured", err.Error())
		return
	}
	if query.Get("entry") == "feishu" && feishuBrowser.MatchString(r.UserAgent()) && feishuLoginConfigured() {
		h.beginFeishuLogin(w, r, returnTo)
		return
	}
	ctx, cancel := context.WithTimeout(oidc.ClientContext(r.Context(), oidcHTTPClient), oidcTimeout)
	defer cancel()
	provider, err := discoverOIDC(ctx, cfg.issuer)
	if err != nil {
		oidcRedirectError(w, r, returnTo, "login_failed", err.Error())
		return
	}
	flow := auth.OIDCFlow{
		State: "oidc." + oauth2.GenerateVerifier(), Nonce: oauth2.GenerateVerifier(),
		CodeVerifier: oauth2.GenerateVerifier(), ReturnTo: returnTo,
	}
	if err := auth.SetOIDCFlowCookie(w, flow); err != nil {
		oidcRedirectError(w, r, "/login", "login_failed", err.Error())
		return
	}
	cfg.oauth.Endpoint = provider.Endpoint()
	http.Redirect(w, r, cfg.oauth.AuthCodeURL(flow.State,
		oidc.Nonce(flow.Nonce), oauth2.S256ChallengeOption(flow.CodeVerifier)), http.StatusFound)
}

func (h *Handler) OIDCCallback(w http.ResponseWriter, r *http.Request) {
	auth.ClearOIDCFlowCookie(w)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	flow, flowErr := auth.ReadOIDCFlowCookie(r)
	returnTo := "/login"
	if flowErr == nil {
		returnTo = flow.ReturnTo
	}
	fail := func(code, reason string) { oidcRedirectError(w, r, returnTo, code, reason) }
	cfg, err := loadOIDCConfig()
	if err != nil {
		fail("not_configured", err.Error())
		return
	}
	query := r.URL.Query()
	if providerError := query.Get("error"); providerError != "" {
		code := "login_failed"
		if providerError == "access_denied" {
			code = "access_denied"
		}
		fail(code, "authorization rejected: "+oidcErrorCode(providerError))
		return
	}
	if flowErr != nil || flow.Feishu {
		fail("invalid_state", "callback does not match an active browser login")
		return
	}
	if subtle.ConstantTimeCompare([]byte(query.Get("state")), []byte(flow.State)) != 1 {
		fail("invalid_state", "callback state does not match flow")
		return
	}
	code := query.Get("code")
	if code == "" {
		fail("invalid_code", "callback is missing the authorization code")
		return
	}
	profile, failure := cfg.oidcIdentity(r, code, flow)
	if failure != nil {
		fail(failure.code, failure.reason)
		return
	}
	h.finishOIDCLogin(w, r, profile, returnTo)
}

func (h *Handler) finishOIDCLogin(w http.ResponseWriter, r *http.Request, profile oidcProfile, returnTo string) {
	fail := func(code, reason string) { oidcRedirectError(w, r, returnTo, code, reason) }
	user, isNew, err := h.findOrCreateUser(r.Context(), profile.Email)
	if err != nil {
		fail(oidcAccountError(err), fmt.Sprintf("user lookup or creation failed (%T)", err))
		return
	}
	if profile.feishuUser != nil {
		if _, err := h.Queries.BindFeishuTenantUser(r.Context(), db.BindFeishuTenantUserParams{
			MulticaUserID: user.ID,
			TenantKey:     profile.feishuUser.TenantKey,
			FeishuUserID:  profile.feishuUser.UserID,
		}); err != nil {
			fail(feishuTenantBindingErrorCode(err), fmt.Sprintf("Feishu tenant binding failed (%T)", err))
			return
		}
	}
	if isNew {
		evt := analytics.Signup(uuidToString(user.ID), user.Email, signupSourceFromRequest(r))
		evt.Properties["auth_method"] = "oidc"
		obsmetrics.RecordEvent(h.Analytics, h.Metrics, evt)
	}
	patch := db.UpdateUserParams{ID: user.ID, Name: user.Name}
	if profile.Name != "" && user.Name == strings.SplitN(user.Email, "@", 2)[0] {
		patch.Name = profile.Name
	}
	if profile.Picture != "" && user.AvatarUrl.String == "" {
		patch.AvatarUrl = pgtype.Text{String: profile.Picture, Valid: true}
	}
	if patch.Name != user.Name || patch.AvatarUrl.Valid {
		updated, err := h.Queries.UpdateUser(r.Context(), patch)
		if err != nil {
			oidcWarn(r, fmt.Sprintf("profile update failed (%T)", err))
		} else {
			user = updated
		}
	}
	token, err := h.issueJWT(user)
	if err != nil {
		fail(oidcAccountError(err), fmt.Sprintf("session signing failed (%T)", err))
		return
	}
	if err := auth.SetAuthCookies(w, token); err != nil {
		auth.ClearAuthCookies(w)
		fail("login_failed", "failed to set session cookies")
		return
	}
	if h.CFSigner != nil {
		for _, cookie := range h.CFSigner.SignedCookies(time.Now().Add(auth.AuthTokenTTL())) {
			http.SetCookie(w, cookie)
		}
	}
	http.Redirect(w, r, returnTo, http.StatusFound)
}

func oidcAccountError(err error) string {
	switch {
	case errors.Is(err, auth.ErrTemporarilyDisabledUser):
		return "account_disabled"
	case errors.Is(err, ErrSignupProhibited):
		return "signup_prohibited"
	case errors.Is(err, ErrEmailNotAllowed):
		return "email_not_allowed"
	default:
		return "login_failed"
	}
}

type oidcProfile struct {
	Email      string `json:"email"`
	Verified   *bool  `json:"email_verified"`
	Name       string `json:"name"`
	Picture    string `json:"picture"`
	groups     []string
	feishuUser *feishuVerifiedUser
}

type oidcFailure struct{ code, reason string }

func (cfg oidcConfig) oidcIdentity(r *http.Request, code string, flow auth.OIDCFlow) (oidcProfile, *oidcFailure) {
	ctx, cancel := context.WithTimeout(oidc.ClientContext(r.Context(), oidcHTTPClient), oidcTimeout)
	defer cancel()
	provider, err := discoverOIDC(ctx, cfg.issuer)
	if err != nil {
		return oidcProfile{}, &oidcFailure{"login_failed", err.Error()}
	}
	cfg.oauth.Endpoint = provider.Endpoint()
	cfg.oauth.Endpoint.AuthStyle = oauth2.AuthStyleInHeader
	token, err := cfg.oauth.Exchange(ctx, code, oauth2.VerifierOption(flow.CodeVerifier))
	if err != nil {
		code := "login_failed"
		var retrieveErr *oauth2.RetrieveError
		if errors.As(err, &retrieveErr) && retrieveErr.ErrorCode == "invalid_grant" {
			code = "invalid_code"
		}
		return oidcProfile{}, &oidcFailure{code, "token exchange failed: " + oidcUpstreamSummary(err)}
	}
	return cfg.oidcTokenIdentity(ctx, provider, token, flow.Nonce, r)
}

func (cfg oidcConfig) oidcTokenIdentity(ctx context.Context, provider *oidc.Provider, token *oauth2.Token, nonce string, r *http.Request) (oidcProfile, *oidcFailure) {
	rawIDToken, _ := token.Extra("id_token").(string)
	if rawIDToken == "" {
		return oidcProfile{}, &oidcFailure{"login_failed", "token response has no ID token"}
	}
	idToken, err := provider.Verifier(&oidc.Config{ClientID: cfg.oauth.ClientID}).Verify(ctx, rawIDToken)
	if err != nil {
		return oidcProfile{}, &oidcFailure{"login_failed", "ID token verification failed: " + oidcUpstreamSummary(err)}
	}
	if len(idToken.Audience) != 1 || idToken.Subject == "" {
		return oidcProfile{}, &oidcFailure{"identity_mismatch", "ID token has an unexpected audience or missing subject"}
	}
	if subtle.ConstantTimeCompare([]byte(idToken.Nonce), []byte(nonce)) != 1 {
		return oidcProfile{}, &oidcFailure{"invalid_state", "ID token nonce does not match flow"}
	}
	profile, err := cfg.oidcProfile(idToken.Claims)
	if err != nil {
		return oidcProfile{}, &oidcFailure{"login_failed", "invalid ID token profile claims"}
	}

	if provider.UserInfoEndpoint() != "" {
		info, err := provider.UserInfo(ctx, oauth2.StaticTokenSource(token))
		switch {
		case err != nil:
			oidcWarn(r, "UserInfo request failed: "+oidcUpstreamSummary(err))
		case info.Subject != idToken.Subject:
			return oidcProfile{}, &oidcFailure{"identity_mismatch", "UserInfo subject does not match ID token"}
		default:
			supplement, err := cfg.oidcProfile(info.Claims)
			if err != nil {
				return oidcProfile{}, &oidcFailure{"login_failed", "invalid UserInfo profile claims"}
			}
			if !profile.merge(supplement) {
				return oidcProfile{}, &oidcFailure{"identity_mismatch", "UserInfo email does not match ID token"}
			}
		}
	}
	switch {
	case profile.Email == "":
		return oidcProfile{}, &oidcFailure{"no_email", "provider supplied no email"}
	case cfg.requireVerified && (profile.Verified == nil || !*profile.Verified):
		return oidcProfile{}, &oidcFailure{"email_unverified", "provider did not verify the email"}
	case len(cfg.allowedGroups) > 0 && !slices.ContainsFunc(profile.groups, func(group string) bool {
		return slices.Contains(cfg.allowedGroups, group)
	}):
		return oidcProfile{}, &oidcFailure{"group_not_allowed", "identity has no matching allowed group"}
	}
	return profile, nil
}

func (cfg oidcConfig) oidcProfile(claims func(any) error) (oidcProfile, error) {
	var profile oidcProfile
	if err := claims(&profile); err != nil {
		return profile, err
	}
	profile.Email = strings.ToLower(strings.TrimSpace(profile.Email))
	if profile.Email == "" {
		profile.Verified = nil
	}
	profile.Name = strings.TrimSpace(profile.Name)
	profile.Picture = strings.TrimSpace(profile.Picture)
	if len(cfg.allowedGroups) > 0 {
		var fields map[string]json.RawMessage
		if err := claims(&fields); err != nil {
			return profile, err
		}
		if raw, ok := fields[cfg.groupsClaim]; ok {
			if err := json.Unmarshal(raw, &profile.groups); err != nil {
				return profile, err
			}
		}
	}
	return profile, nil
}

func (p *oidcProfile) merge(other oidcProfile) bool {
	if p.Email != "" && other.Email != "" && p.Email != other.Email {
		return false
	}
	if p.Email == "" {
		p.Email = other.Email
	}
	// An explicit denial wins when both sources describe the same email.
	if p.Verified == nil || other.Verified != nil && !*other.Verified {
		p.Verified = other.Verified
	}
	if p.Name == "" {
		p.Name = other.Name
	}
	if p.Picture == "" {
		p.Picture = other.Picture
	}
	// Preserve only shared group grants when both sources provide memberships.
	if p.groups == nil {
		p.groups = other.groups
	} else if other.groups != nil {
		p.groups = slices.DeleteFunc(p.groups, func(group string) bool {
			return !slices.Contains(other.groups, group)
		})
	}
	return true
}

// OAuth/OIDC errors may include credentials or response bodies. Log only known codes and error classes.
func oidcUpstreamSummary(err error) string {
	var retrieveErr *oauth2.RetrieveError
	var expired *oidc.TokenExpiredError
	var dnsErr *net.DNSError
	var netErr net.Error
	switch {
	case errors.As(err, &retrieveErr) && retrieveErr.Response != nil:
		return fmt.Sprintf("HTTP %d, %s", retrieveErr.Response.StatusCode, oidcErrorCode(retrieveErr.ErrorCode))
	case errors.As(err, &expired):
		return "ID token expired"
	case errors.Is(err, context.Canceled):
		return "request canceled"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "request timed out"
	case errors.As(err, &dnsErr):
		return "provider DNS lookup failed"
	default:
		return fmt.Sprintf("provider response or request failed (%T)", err)
	}
}

func oidcErrorCode(code string) string {
	switch code {
	case "access_denied", "invalid_request", "invalid_client", "invalid_grant", "unauthorized_client",
		"unsupported_grant_type", "unsupported_response_type", "invalid_scope", "server_error",
		"temporarily_unavailable", "interaction_required", "login_required", "consent_required",
		"account_selection_required":
		return code
	default:
		return "unrecognized provider error"
	}
}
