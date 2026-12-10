package lark

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"
)

func TestCreatePrivateIssueGroupUsesTenantUserIDs(t *testing.T) {
	fake := newLarkFake(t)
	fake.stubToken("tok", 7200)
	fake.mux.HandleFunc("/open-apis/im/v1/chats", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			ChatType string   `json:"chat_type"`
			OwnerID  string   `json:"owner_id"`
			UserIDs  []string `json:"user_id_list"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer tok" ||
			r.URL.Query().Get("user_id_type") != "user_id" || r.URL.Query().Get("uuid") != "issue-key" ||
			body.ChatType != "private" || body.OwnerID != "alice" || !slices.Equal(body.UserIDs, []string{"alice", "bob"}) {
			t.Errorf("unexpected group request: %s %s %+v", r.Method, r.URL, body)
		}
		writeJSON(w, map[string]any{"code": 0, "data": map[string]string{"chat_id": "oc_created"}})
	})
	id, err := newTestClient(fake, time.Now).CreatePrivateIssueGroup(context.Background(), CreateIssueGroupParams{
		Credentials: testCreds(), RequestID: "issue-key", Name: "TEST-1", OwnerID: "alice", UserIDs: []string{"alice", "bob"},
	})
	if err != nil || id != "oc_created" {
		t.Fatalf("create returned %q, %v", id, err)
	}
}
