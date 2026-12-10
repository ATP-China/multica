package lark

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/multica-ai/multica/server/internal/events"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

type inboxNotificationStore interface {
	ListFeishuWorkspaceMembers(context.Context, db.ListFeishuWorkspaceMembersParams) ([]db.ListFeishuWorkspaceMembersRow, error)
	GetWorkspace(context.Context, pgtype.UUID) (db.Workspace, error)
}

type inboxNotification struct {
	id, issueKey, title, kind string
	workspaceID, recipientID  pgtype.UUID
}

// RegisterInboxNotifications forwards committed Inbox events without blocking their publisher.
// The in-memory queue is best effort and stops when the server cancels ctx.
func RegisterInboxNotifications(
	ctx context.Context,
	bus *events.Bus,
	store inboxNotificationStore,
	installationForWorkspace func(context.Context, pgtype.UUID) (Installation, bool),
	credentials CredentialsResolver,
	send func(context.Context, SendTextParams) (string, error),
	appURL string,
) {
	if appURL == "" {
		slog.Warn("feishu inbox notifications disabled: app URL missing")
		return
	}
	queue := make(chan inboxNotification, 128)
	bus.Subscribe(protocol.EventInboxNew, func(event events.Event) {
		payload, _ := event.Payload.(map[string]any)
		item, _ := payload["item"].(map[string]any)
		if item["recipient_type"] != "member" || ctx.Err() != nil {
			return
		}
		id, _ := item["id"].(string)
		recipient, _ := item["recipient_id"].(string)
		recipientID, recipientErr := util.ParseUUID(recipient)
		workspaceID, workspaceErr := util.ParseUUID(event.WorkspaceID)
		if id == "" || recipientErr != nil || workspaceErr != nil {
			slog.Warn("feishu inbox notification has invalid identifiers", "inbox_id", id)
			return
		}
		issueKey := id
		if issueID, _ := item["issue_id"].(*string); issueID != nil {
			issueKey = *issueID
		}
		title, _ := item["title"].(string)
		kind, _ := item["type"].(string)
		select {
		case queue <- inboxNotification{id: id, issueKey: issueKey, title: title, kind: kind, workspaceID: workspaceID, recipientID: recipientID}:
		default:
			slog.Warn("feishu inbox notification queue full", "inbox_id", id)
		}
	})
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case notice := <-queue:
				sendCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
				installation, enabled := installationForWorkspace(sendCtx, notice.workspaceID)
				var err error
				if enabled {
					err = sendInboxNotification(sendCtx, store, installation, credentials, send, appURL, notice)
				}
				cancel()
				if err != nil && ctx.Err() == nil {
					slog.Warn("feishu inbox notification failed", "inbox_id", notice.id, "error", err)
				}
			}
		}
	}()
}

func sendInboxNotification(
	ctx context.Context,
	store inboxNotificationStore,
	installation Installation,
	credentials CredentialsResolver,
	send func(context.Context, SendTextParams) (string, error),
	appURL string,
	notice inboxNotification,
) error {
	members, err := store.ListFeishuWorkspaceMembers(ctx, db.ListFeishuWorkspaceMembersParams{
		WorkspaceID: notice.workspaceID,
		TenantKey:   installation.TenantKey.String,
		UserIds:     []pgtype.UUID{notice.recipientID},
	})
	if err != nil {
		return fmt.Errorf("find Feishu tenant user: %w", err)
	}
	if len(members) == 0 || members[0].FeishuUserID == "" {
		return nil
	}
	creds, err := installationCredentialsFor(installation, credentials)
	if err != nil {
		return err
	}
	workspace, err := store.GetWorkspace(ctx, notice.workspaceID)
	if err != nil {
		return fmt.Errorf("load workspace link: %w", err)
	}
	label := inboxNotificationLabels[notice.kind]
	if label == "" {
		label = "收件箱通知"
	}
	link := appURL + "/" + url.PathEscape(workspace.Slug) + "/inbox?issue=" + url.QueryEscape(notice.issueKey)
	_, err = send(ctx, SendTextParams{
		InstallationID: creds,
		UserID:         members[0].FeishuUserID,
		MessageUUID:    notice.id,
		Text:           label + " · " + notice.title + "\n" + link,
	})
	return err
}

var inboxNotificationLabels = map[string]string{
	"issue_assigned":                "任务已分配给你",
	"unassigned":                    "任务已从你名下移走",
	"assignee_changed":              "负责人变更",
	"status_changed":                "状态变更",
	"new_comment":                   "新评论",
	"mentioned":                     "有人提及你",
	"doc_comment":                   "文档有新评论",
	"doc_mentioned":                 "有人在文档中提及你",
	"reaction_added":                "收到表情回应",
	"priority_changed":              "优先级变更",
	"start_date_changed":            "开始日期变更",
	"due_date_changed":              "截止日期变更",
	"task_failed":                   "智能体运行失败",
	"app_action_result":             "应用操作结果",
	"issue_created":                 "新任务",
	"issue_subscribed":              "已订阅任务",
	"quick_create_done":             "任务已创建",
	"quick_create_failed":           "创建任务失败",
	"quick_create_unconfirmed":      "创建任务待确认",
	"autopilot_paused":              "自动化已暂停",
	"autopilot_quota_exceeded":      "自动化额度已用完",
	"app_tool_calls_quota_exceeded": "应用调用额度已用完",
	"children_done":                 "子任务已完成",
	"blockers_done":                 "前置任务已结束",
	"project_owner_joined":          "项目负责人已加入",
	"app_action_requested":          "应用操作待处理",
	"app_action_reminder":           "应用操作提醒",
	"app_connect_requested":         "应用连接待处理",
}
