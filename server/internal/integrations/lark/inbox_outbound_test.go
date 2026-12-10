package lark

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/inbox"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

type inboxBindingFixture struct {
	workspace pgtype.UUID
	tenants   map[string]map[pgtype.UUID]string
}

func (f inboxBindingFixture) ListFeishuWorkspaceMembers(_ context.Context, p db.ListFeishuWorkspaceMembersParams) ([]db.ListFeishuWorkspaceMembersRow, error) {
	if p.WorkspaceID != f.workspace {
		return nil, nil
	}
	var rows []db.ListFeishuWorkspaceMembersRow
	for _, id := range p.UserIds {
		if userID, ok := f.tenants[p.TenantKey][id]; ok {
			rows = append(rows, db.ListFeishuWorkspaceMembersRow{FeishuUserID: userID})
		}
	}
	return rows, nil
}

func (f inboxBindingFixture) GetWorkspace(_ context.Context, id pgtype.UUID) (db.Workspace, error) {
	if id != f.workspace {
		return db.Workspace{}, pgx.ErrNoRows
	}
	return db.Workspace{Slug: "team"}, nil
}

func TestInboxNotificationsSendOnlyToBoundTenantMembers(t *testing.T) {
	const (
		workspaceID = "00000000-0000-4000-8000-000000000001"
		aliceID     = "00000000-0000-4000-8000-000000000002"
		bobID       = "00000000-0000-4000-8000-000000000003"
		unboundID   = "00000000-0000-4000-8000-000000000004"
		noticeA     = "00000000-0000-4000-8000-000000000005"
		noticeB     = "00000000-0000-4000-8000-000000000006"
		otherTenant = "00000000-0000-4000-8000-000000000007"
	)
	store := inboxBindingFixture{
		workspace: util.MustParseUUID(workspaceID),
		tenants: map[string]map[pgtype.UUID]string{
			"tenant_atp": {
				util.MustParseUUID(aliceID):   "feishu_alice",
				util.MustParseUUID(bobID):     "feishu_bob",
				util.MustParseUUID(unboundID): "",
			},
			"tenant_other": {util.MustParseUUID(otherTenant): "feishu_bob"},
		},
	}

	fake := newLarkFake(t)
	fake.mux.HandleFunc("/open-apis/auth/v3/tenant_access_token/internal", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		writeJSON(w, map[string]any{"code": 0, "tenant_access_token": body["app_id"], "expire": 7200})
	})
	type delivery struct{ recipient, bot, uuid, text string }
	deliveries := make(chan delivery, 8)
	fake.mux.HandleFunc("/open-apis/im/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		var content map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if err := json.Unmarshal([]byte(body["content"]), &content); err != nil {
			t.Error(err)
		}
		if r.Method != http.MethodPost || r.URL.Query().Get("receive_id_type") != "user_id" || body["msg_type"] != "text" {
			t.Errorf("expected a direct text message, got %s %s %q", r.Method, r.URL, body["msg_type"])
		}
		deliveries <- delivery{body["receive_id"], r.Header.Get("Authorization"), body["uuid"], content["text"]}
		if body["receive_id"] == "feishu_alice" {
			writeJSON(w, map[string]any{"code": 230002, "msg": "not available"})
			return
		}
		writeJSON(w, map[string]any{"code": 0, "data": map[string]string{"message_id": "om_sent"}})
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bus := events.New()
	client := newTestClient(fake, time.Now)
	installationForWorkspace := func(_ context.Context, workspace pgtype.UUID) (Installation, bool) {
		return Installation{
			AppID: "cli_atp", TenantKey: pgtype.Text{String: "tenant_atp", Valid: true},
		}, workspace == store.workspace
	}
	RegisterInboxNotifications(ctx, bus, store, installationForWorkspace, fakeCreds{secret: "fixture"}, client.SendTextMessage, "https://multica.example")

	issueID := "00000000-0000-4000-8000-000000000013"
	publish := func(eventType, workspace, recipientType, recipient, id string, issue *string) {
		bus.Publish(events.Event{
			Type: eventType, WorkspaceID: workspace,
			Payload: map[string]any{"item": map[string]any{
				"id": id, "recipient_type": recipientType, "recipient_id": recipient,
				"issue_id": issue, "type": "new_comment", "title": "Review the release",
			}},
		})
	}
	if _, inserted, err := inbox.Deliver(ctx, nil, bus, inbox.Notification{
		Params: db.CreateInboxItemParams{
			WorkspaceID: store.workspace, RecipientType: "member", RecipientID: util.MustParseUUID(aliceID),
			Type: "new_comment",
		},
		Preferences: inbox.Preferences{aliceID: {inbox.GroupComments: "muted"}},
	}); err != nil || inserted {
		t.Fatalf("muted comment produced an Inbox notification: inserted=%v err=%v", inserted, err)
	}
	publish(protocol.EventInboxSnoozed, workspaceID, "member", aliceID, "snoozed", nil)
	publish(protocol.EventInboxNew, workspaceID, "agent", aliceID, "agent", nil)
	publish(protocol.EventInboxNew, workspaceID, "member", unboundID, "unbound", nil)
	publish(protocol.EventInboxNew, workspaceID, "member", otherTenant, "other-tenant", nil)
	publish(protocol.EventInboxNew, "00000000-0000-4000-8000-000000000014", "member", aliceID, "other-workspace", nil)
	publish(protocol.EventInboxNew, workspaceID, "member", aliceID, noticeA, &issueID)
	publish(protocol.EventInboxNew, workspaceID, "member", bobID, noticeB, nil)

	for _, want := range []delivery{
		{"feishu_alice", "Bearer cli_atp", noticeA, "新评论 · Review the release\nhttps://multica.example/team/inbox?issue=" + issueID},
		{"feishu_bob", "Bearer cli_atp", noticeB, "新评论 · Review the release\nhttps://multica.example/team/inbox?issue=" + noticeB},
	} {
		select {
		case got := <-deliveries:
			if got != want {
				t.Errorf("delivery = %+v, want %+v", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("missing Feishu delivery for %s", want.recipient)
		}
	}
}
