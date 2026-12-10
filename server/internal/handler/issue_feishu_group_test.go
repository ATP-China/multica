package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/multica-ai/multica/server/internal/integrations/lark"
	"github.com/multica-ai/multica/server/internal/testutil"
	"github.com/multica-ai/multica/server/internal/util/secretbox"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
)

type testIssueFeishuGroupClient struct {
	lark.APIClient
	create func(context.Context, lark.CreateIssueGroupParams) (string, error)
}

func (c testIssueFeishuGroupClient) CreatePrivateIssueGroup(ctx context.Context, p lark.CreateIssueGroupParams) (string, error) {
	return c.create(ctx, p)
}

func (c testIssueFeishuGroupClient) SendTextMessage(context.Context, lark.SendTextParams) (string, error) {
	return "om_test", nil
}

func TestIssueFeishuGroupInvitesOnlyVisibleBoundMembersAndCreatesOnce(t *testing.T) {
	f := newPrivateProjectFixture(t)
	ctx := context.Background()
	tenant := f.marker
	unbound := createPlainMember(t, f.marker+"-unbound@multica.test")
	addProjectMemberRow(t, f.projectID, unbound)
	unboundUser, err := testHandler.Queries.GetUser(ctx, parseUUID(unbound))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{f.insider, f.outsider, unbound} {
		dbfx.InsertNoID(t, "issue_subscriber", testutil.Cols{
			"issue_id": f.secretIssue, "user_type": "member", "user_id": id, "reason": "manual",
		}, "issue_id = $1 AND user_id = $2", f.secretIssue, id)
	}
	for id, feishuID := range map[string]string{testUserID: "group-owner", f.insider: "group-reader", f.outsider: "hidden-reader"} {
		dbfx.InsertNoID(t, "feishu_tenant_user_binding", testutil.Cols{
			"multica_user_id": id, "tenant_key": tenant, "feishu_user_id": feishuID,
		}, "multica_user_id = $1 AND tenant_key = $2", id, tenant)
	}
	dbfx.InsertNoID(t, "feishu_tenant_user_binding", testutil.Cols{
		"multica_user_id": unbound, "tenant_key": tenant + "-other", "feishu_user_id": "other-tenant-reader",
	}, "multica_user_id = $1 AND tenant_key = $2", unbound, tenant+"-other")
	box, err := secretbox.New(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	installations, err := lark.NewInstallationService(testHandler.Queries, box)
	if err != nil {
		t.Fatal(err)
	}
	agent := dbfx.Agent(t, "Feishu test agent", dbfx.Runtime(t, "Feishu test runtime"))
	inst, err := installations.Upsert(ctx, lark.InstallationParams{
		WorkspaceID: parseUUID(testWorkspaceID), AgentID: parseUUID(agent), InstallerUserID: parseUUID(testUserID),
		AppID: "cli_" + tenant, AppSecret: "test-application-secret", TenantKey: tenant, BotOpenID: "ou_group_bot",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { dbfx.Exec(t, `DELETE FROM channel_installation WHERE id = $1`, inst.ID) })
	t.Setenv("ATP_FEISHU_GROUP_INSTALLATION_ID", uuidToString(inst.ID))
	t.Setenv("OIDC_FEISHU_APP_ID", "cli_login_test")
	t.Setenv("OIDC_FEISHU_APP_SECRET", "test-login-secret")
	t.Setenv("OIDC_FEISHU_TENANT_KEY", tenant)
	t.Setenv("OIDC_FEISHU_SIGNING_KEY_FILE", "test-signing-key.pem")

	started := make(chan lark.CreateIssueGroupParams, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	client := testIssueFeishuGroupClient{create: func(ctx context.Context, p lark.CreateIssueGroupParams) (string, error) {
		started <- p
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-release:
			return "oc_issue_group", nil
		}
	}}
	h := &Handler{Queries: testHandler.Queries, Bus: testHandler.Bus, LarkInstallations: installations, LarkAPIClient: client}
	req := func(id string) *http.Request {
		return withURLParam(asUser(newRequest(http.MethodPost, "/api/issues/"+f.secretIssue+"/feishu-group", nil), id), "id", f.secretIssue)
	}
	testutil.Call(t, h.CreateIssueFeishuGroup, req(f.outsider)).Want(http.StatusNotFound)
	unboundIssue := dbfx.Issue(t, "Unbound member issue", testutil.Cols{"creator_id": unbound})
	unboundRequest := withURLParam(asUser(newRequest(http.MethodPost, "/api/issues/"+unboundIssue+"/feishu-group", nil), unbound), "id", unboundIssue)
	var unavailable struct {
		Code string `json:"code"`
	}
	testutil.Call(t, h.CreateIssueFeishuGroup, unboundRequest).Want(http.StatusConflict).JSON(&unavailable)
	if unavailable.Code != "feishu_no_bound_members" || len(started) != 0 {
		t.Fatalf("expected no Feishu call for an unbound member, got %q", unavailable.Code)
	}
	result := make(chan *httptest.ResponseRecorder, 1)
	firstRequest := req(testUserID)
	requestCtx, cancel := context.WithTimeout(firstRequest.Context(), 5*time.Second)
	defer cancel()
	go func() {
		w := httptest.NewRecorder()
		h.CreateIssueFeishuGroup(w, firstRequest.WithContext(requestCtx))
		result <- w
	}()
	select {
	case p := <-started:
		slices.Sort(p.UserIDs)
		if !slices.Equal(p.UserIDs, []string{"group-owner", "group-reader"}) || p.OwnerID != "group-owner" {
			t.Fatalf("wrong invitees: %v, owner %q", p.UserIDs, p.OwnerID)
		}
	case w := <-result:
		t.Fatalf("first request ended before reaching Feishu: %d %s", w.Code, w.Body.String())
	case <-requestCtx.Done():
		t.Fatal("first request did not reach Feishu")
	}
	testutil.Call(t, h.CreateIssueFeishuGroup, req(f.insider)).Want(http.StatusConflict)
	releaseOnce.Do(func() { close(release) })
	w := <-result
	var created issueFeishuGroupResponse
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || w.Code != http.StatusCreated ||
		created.ChatID != "oc_issue_group" || !slices.Equal(created.Skipped, []string{unboundUser.Name}) {
		t.Fatalf("unexpected creation response: %d %s", w.Code, w.Body.String())
	}
	var existing issueFeishuGroupResponse
	testutil.Call(t, h.CreateIssueFeishuGroup, req(f.insider)).Want(http.StatusOK).JSON(&existing)
	if existing.ChatID != created.ChatID || len(started) != 0 {
		t.Fatalf("reopen returned %q, additional create calls: %d", existing.ChatID, len(started))
	}

	for _, tc := range []struct {
		name      string
		failure   error
		firstCode string
		retryCode int
		calls     int
	}{
		{"unknown", context.DeadlineExceeded, "feishu_group_unconfirmed", http.StatusConflict, 1},
		{"rejected", &lark.APIError{Code: 232025}, "feishu_group_rejected", http.StatusCreated, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id := dbfx.Issue(t, "Feishu group retry issue")
			call := withURLParam(newRequest(http.MethodPost, "/api/issues/"+id+"/feishu-group", nil), "id", id)
			calls := 0
			client.create = func(context.Context, lark.CreateIssueGroupParams) (string, error) {
				calls++
				if calls == 1 {
					return "", tc.failure
				}
				return "oc_retried", nil
			}
			h.LarkAPIClient = client
			var reply struct {
				Code string `json:"code"`
			}
			testutil.Call(t, h.CreateIssueFeishuGroup, call).Want(http.StatusBadGateway).JSON(&reply)
			testutil.Call(t, h.CreateIssueFeishuGroup, call).Want(tc.retryCode)
			if reply.Code != tc.firstCode || calls != tc.calls {
				t.Fatalf("first error %q, %d create calls", reply.Code, calls)
			}
		})
	}
}

func TestFeishuTenantBindingRejectsBothKindsOfReassignment(t *testing.T) {
	ctx := context.Background()
	a := parseUUID(dbfx.User(t, "Feishu member A", "feishu-member-a@multica.test"))
	b := parseUUID(dbfx.User(t, "Feishu member B", "feishu-member-b@multica.test"))
	tenant := uuidToString(a)
	t.Cleanup(func() { dbfx.Exec(t, `DELETE FROM feishu_tenant_user_binding WHERE tenant_key = $1`, tenant) })
	q := testHandler.Queries
	binding := db.BindFeishuTenantUserParams{MulticaUserID: a, TenantKey: tenant, FeishuUserID: "member-a"}
	for range 2 {
		if id, err := q.BindFeishuTenantUser(ctx, binding); err != nil || id != binding.FeishuUserID {
			t.Fatalf("same binding: %q, %v", id, err)
		}
	}
	otherUser := binding
	otherUser.MulticaUserID = b
	otherFeishu := binding
	otherFeishu.FeishuUserID = "member-b"
	for _, conflicting := range []db.BindFeishuTenantUserParams{otherUser, otherFeishu} {
		if _, err := q.BindFeishuTenantUser(ctx, conflicting); err == nil || feishuTenantBindingErrorCode(err) != "feishu_binding_conflict" {
			t.Fatalf("binding reassignment should conflict: %v", err)
		}
	}
	if id, err := q.BindFeishuTenantUser(ctx, binding); err != nil || id != binding.FeishuUserID {
		t.Fatalf("original binding changed: %q, %v", id, err)
	}
}

func TestOIDCFeishuLoginBindsTheResolvedMulticaUser(t *testing.T) {
	ctx := context.Background()
	email := "feishu-oidc-bound@multica.test"
	id := dbfx.User(t, "Feishu login user", email)
	tenant := "feishu-oidc-test"
	t.Cleanup(func() { dbfx.Exec(t, `DELETE FROM feishu_tenant_user_binding WHERE tenant_key = $1`, tenant) })
	verified := true
	profile := oidcProfile{Email: email, Verified: &verified}
	login := func(profile oidcProfile) {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodPost, "/auth/oidc/feishu", nil)
		testHandler.finishOIDCLogin(w, r, profile, "/login")
		if w.Code != http.StatusFound || w.Header().Get("Location") != "/login" {
			t.Fatalf("sign-in did not finish: %d %s", w.Code, w.Header().Get("Location"))
		}
	}
	login(profile)
	var count int
	if err := testPool.QueryRow(ctx, `SELECT count(*) FROM feishu_tenant_user_binding WHERE multica_user_id = $1 AND tenant_key = $2`, id, tenant).Scan(&count); err != nil || count != 0 {
		t.Fatalf("ordinary login recorded a Feishu binding: %d, %v", count, err)
	}
	profile.feishuUser = &feishuVerifiedUser{TenantKey: tenant, UserID: "tenant-member"}
	login(profile)
	login(profile)
	var feishuID string
	if err := testPool.QueryRow(ctx, `SELECT feishu_user_id FROM feishu_tenant_user_binding WHERE multica_user_id = $1 AND tenant_key = $2`, id, tenant).Scan(&feishuID); err != nil || feishuID != "tenant-member" {
		t.Fatalf("Feishu login bound %q, %v", feishuID, err)
	}
}
