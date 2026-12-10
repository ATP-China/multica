package lark

import (
	"context"
	"errors"
	"net/http"
	"net/url"

	"github.com/multica-ai/multica/server/pkg/protocol"
)

type IssueGroupCreator interface {
	CreatePrivateIssueGroup(context.Context, CreateIssueGroupParams) (string, error)
}

type CreateIssueGroupParams struct {
	Credentials InstallationCredentials
	RequestID   string
	Name        string
	IssueURL    string
	OwnerID     string
	UserIDs     []string
}

func (c *httpAPIClient) CreatePrivateIssueGroup(ctx context.Context, p CreateIssueGroupParams) (string, error) {
	params := url.Values{"user_id_type": {"user_id"}, "uuid": {p.RequestID}}
	body := struct {
		Name        string   `json:"name"`
		Description string   `json:"description,omitempty"`
		ChatType    string   `json:"chat_type"`
		OwnerID     string   `json:"owner_id,omitempty"`
		UserIDs     []string `json:"user_id_list"`
	}{p.Name, p.IssueURL, "private", p.OwnerID, p.UserIDs}
	var resp struct {
		Code *int   `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			ChatID string `json:"chat_id"`
		} `json:"data"`
	}
	if err := c.doAuthedJSON(ctx, p.Credentials, http.MethodPost, "/open-apis/im/v1/chats?"+params.Encode(), body, &resp); err != nil {
		return "", err
	}
	if resp.Code != nil && *resp.Code != 0 {
		return "", &APIError{Op: "create issue group", Code: *resp.Code, Msg: resp.Msg}
	}
	if resp.Code == nil || protocol.SafeFeishuSource(&protocol.FeishuSource{ChatID: resp.Data.ChatID}) == nil {
		return "", errors.New("Feishu did not confirm the new group ID")
	}
	return resp.Data.ChatID, nil
}

func IssueGroupCreationRejected(err error) bool {
	code := larkErrorCode(err)
	if code == 0 || code == 232068 { // Feishu may still be creating the group.
		return false
	}
	var status *larkAPIStatusError
	return !errors.As(err, &status) || (status.StatusCode >= 400 && status.StatusCode < 500)
}
