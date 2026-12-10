package handler

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/multica-ai/multica/server/internal/integrations/channel"
	"github.com/multica-ai/multica/server/internal/integrations/lark"
	"github.com/multica-ai/multica/server/internal/projectaccess"
	"github.com/multica-ai/multica/server/internal/service"
	"github.com/multica-ai/multica/server/internal/util"
	db "github.com/multica-ai/multica/server/pkg/db/generated"
	"github.com/multica-ai/multica/server/pkg/protocol"
)

const issueFeishuGroupKey = "atp.feishu_group"

var issueFeishuGroupPending = pgtype.Text{String: "pending", Valid: true}

func issueFeishuGroupInstallationID() pgtype.UUID {
	id, _ := util.ParseUUID(os.Getenv("ATP_FEISHU_GROUP_INSTALLATION_ID"))
	return id
}

func feishuTenantBindingErrorCode(err error) string {
	var conflict *pgconn.PgError
	if errors.Is(err, pgx.ErrNoRows) || (errors.As(err, &conflict) && conflict.Code == "23505") {
		return "feishu_binding_conflict"
	}
	return "feishu_binding_unavailable"
}

func (h *Handler) ATPFeishuConfigured() bool {
	return issueFeishuGroupInstallationID().Valid && h.LarkInstallations != nil &&
		h.LarkAPIClient != nil && feishuLoginConfigured()
}

// ATPFeishuInstallation only resolves the configured app for its own workspace and login tenant.
func (h *Handler) ATPFeishuInstallation(ctx context.Context, workspaceID pgtype.UUID) (lark.Installation, bool) {
	if !h.ATPFeishuConfigured() {
		return lark.Installation{}, false
	}
	inst, err := lark.NewChannelStore(h.Queries).GetLarkInstallationInWorkspace(ctx, lark.GetInstallationInWorkspaceParams{
		ID: issueFeishuGroupInstallationID(), WorkspaceID: workspaceID,
	})
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.Warn("Could not load the ATP Feishu installation", "workspace_id", uuidToString(workspaceID), "err", err)
	}
	return inst, err == nil && inst.Status == string(lark.InstallationActive) &&
		inst.TenantKey.Valid && inst.TenantKey.String == os.Getenv("OIDC_FEISHU_TENANT_KEY") && lark.RegionOrDefault(inst.Region) == lark.RegionFeishu
}

type issueFeishuGroupResponse struct {
	ChatID  string   `json:"chat_id"`
	Skipped []string `json:"skipped"`
}

func respondExistingFeishuIssueGroup(w http.ResponseWriter, metadata []byte) bool {
	state := parseIssueMetadata(metadata)[issueFeishuGroupKey]
	if state == nil {
		return false
	}
	chatID, _ := state.(string)
	if protocol.SafeFeishuSource(&protocol.FeishuSource{ChatID: chatID}) != nil {
		writeJSON(w, http.StatusOK, issueFeishuGroupResponse{ChatID: chatID, Skipped: []string{}})
	} else {
		writeErrorCode(w, http.StatusConflict, "feishu_group_unconfirmed", "A Feishu group is being created or its result needs to be checked")
	}
	return true
}

func (h *Handler) CreateIssueFeishuGroup(w http.ResponseWriter, r *http.Request) {
	issue, ok := h.loadIssueForUser(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	userID := requestUserID(r)
	workspaceID := uuidToString(issue.WorkspaceID)
	if h.isGuest(r, workspaceID, userID) {
		writeError(w, http.StatusForbidden, "Guests cannot create issue groups")
		return
	}
	ctx := r.Context()
	inst, enabled := h.ATPFeishuInstallation(ctx, issue.WorkspaceID)
	creator, supportsGroups := h.LarkAPIClient.(lark.IssueGroupCreator)
	if !enabled || !supportsGroups {
		writeFeatureDisabled(w, "feishu_group_not_configured", "Feishu issue groups are not configured in this workspace")
		return
	}
	if respondExistingFeishuIssueGroup(w, issue.Metadata) {
		return
	}
	secret, err := h.LarkInstallations.DecryptAppSecret(inst)
	if err != nil {
		slog.Warn("Could not access the Feishu issue group credentials", "installation_id", uuidToString(inst.ID), "err", err)
		writeFeatureDisabled(w, "feishu_group_not_configured", "Feishu issue group credentials are unavailable")
		return
	}
	actorID := parseUUID(userID)
	group, skipped, err := h.feishuIssueGroupInvitees(ctx, issue, actorID, inst.TenantKey.String)
	if err != nil {
		slog.Warn("Could not resolve Feishu issue group invitees", "issue_id", uuidToString(issue.ID), "err", err)
		writeError(w, http.StatusInternalServerError, "Could not load the Feishu group invitees")
		return
	}
	if len(group.UserIDs) == 0 {
		writeErrorCode(w, http.StatusConflict, "feishu_no_bound_members", "No eligible members have signed in through Feishu")
		return
	}
	if len(group.UserIDs) > 50 {
		writeErrorCode(w, http.StatusBadRequest, "feishu_too_many_members", "Feishu supports at most 50 initial invitees")
		return
	}
	workspace, err := h.Queries.GetWorkspace(ctx, issue.WorkspaceID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not load the issue workspace")
		return
	}
	issueID := uuidToString(issue.ID)
	identifier := service.IssueIdentifier(workspace.IssuePrefix, issue.Number)
	name := []rune(identifier + " " + issue.Title)
	group.Name = string(name[:min(len(name), 60)])
	group.IssueURL = channel.IssueWebLink(h.cfg.AppURL, workspace.Slug, identifier)
	group.Credentials = lark.InstallationCredentials{AppID: inst.AppID, AppSecret: secret, TenantKey: inst.TenantKey.String, Region: lark.RegionFeishu}
	group.RequestID = issueID

	change := db.SwapIssueFeishuGroupParams{ID: issue.ID, WorkspaceID: issue.WorkspaceID, NextState: issueFeishuGroupPending}
	if _, err = h.Queries.SwapIssueFeishuGroup(ctx, change); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			current, readErr := h.Queries.GetIssueMetadataInWorkspace(ctx, db.GetIssueMetadataInWorkspaceParams{ID: issue.ID, WorkspaceID: issue.WorkspaceID})
			if readErr == nil && respondExistingFeishuIssueGroup(w, current.Metadata) {
				return
			}
		}
		slog.Warn("Could not reserve the Feishu issue group", "issue_id", issueID, "err", err)
		writeError(w, http.StatusConflict, "Could not reserve the Feishu group. Refresh the issue and try again.")
		return
	}

	chatID, createErr := creator.CreatePrivateIssueGroup(ctx, group)
	// A browser disconnect must not prevent recording a group Feishu already created.
	settleCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	change.PreviousState = issueFeishuGroupPending
	if createErr != nil {
		slog.Warn("Feishu issue group creation did not complete", "issue_id", issueID, "rejected", lark.IssueGroupCreationRejected(createErr))
		if lark.IssueGroupCreationRejected(createErr) {
			change.NextState = pgtype.Text{}
			if _, releaseErr := h.Queries.SwapIssueFeishuGroup(settleCtx, change); releaseErr == nil {
				writeErrorCode(w, http.StatusBadGateway, "feishu_group_rejected", "Feishu rejected the group. Check the app and its invite permissions before retrying.")
				return
			}
		}
		writeErrorCode(w, http.StatusBadGateway, "feishu_group_unconfirmed", "Check Feishu for the group before trying again")
		return
	}
	change.NextState = pgtype.Text{String: chatID, Valid: true}
	updated, err := h.Queries.SwapIssueFeishuGroup(settleCtx, change)
	if err != nil {
		slog.Error("Feishu issue group could not be linked", "issue_id", issueID, "chat_id", chatID, "err", err)
		writeErrorCode(w, http.StatusInternalServerError, "feishu_group_unconfirmed", "Check Feishu for the group before trying again")
		return
	}
	h.publish(protocol.EventIssueMetadataChanged, workspaceID, "member", userID, map[string]any{
		"issue_id": issueID, "metadata": parseIssueMetadata(updated.Metadata), "issue_revision": updated.Revision,
	})
	if group.IssueURL != "" {
		if _, err := h.LarkAPIClient.SendTextMessage(settleCtx, lark.SendTextParams{
			InstallationID: group.Credentials, ChatID: lark.ChatID(chatID), Text: group.IssueURL,
		}); err != nil {
			slog.Warn("Could not post the issue link to the Feishu group", "issue_id", issueID, "chat_id", chatID)
		}
	}
	writeJSON(w, http.StatusCreated, issueFeishuGroupResponse{ChatID: chatID, Skipped: skipped})
}

func (h *Handler) feishuIssueGroupInvitees(ctx context.Context, issue db.Issue, actorID pgtype.UUID, tenant string) (lark.CreateIssueGroupParams, []string, error) {
	ids := []pgtype.UUID{actorID}
	if issue.CreatorType == "member" && issue.CreatorID.Valid {
		ids = append(ids, issue.CreatorID)
	}
	if issue.AssigneeType.String == "member" && issue.AssigneeID.Valid {
		ids = append(ids, issue.AssigneeID)
	}
	subscribers, err := h.Queries.ListIssueSubscribers(ctx, issue.ID)
	if err != nil {
		return lark.CreateIssueGroupParams{}, nil, err
	}
	for _, sub := range subscribers {
		if sub.UserType == "member" && sub.Reason == "manual" {
			ids = append(ids, sub.UserID)
		}
	}
	candidates, err := h.Queries.ListFeishuWorkspaceMembers(ctx, db.ListFeishuWorkspaceMembersParams{
		WorkspaceID: issue.WorkspaceID, TenantKey: tenant, UserIds: ids,
	})
	if err != nil {
		return lark.CreateIssueGroupParams{}, nil, err
	}
	var group lark.CreateIssueGroupParams
	skipped := []string{}
	for _, candidate := range candidates {
		access, err := projectaccess.ForMember(ctx, h.Queries, candidate.Member)
		if err != nil {
			return lark.CreateIssueGroupParams{}, nil, err
		}
		if !access.CanSeeProject(issue.ProjectID) {
			continue
		}
		if candidate.FeishuUserID == "" {
			skipped = append(skipped, candidate.Name)
			continue
		}
		if candidate.Member.UserID == actorID {
			group.OwnerID = candidate.FeishuUserID
		}
		group.UserIDs = append(group.UserIDs, candidate.FeishuUserID)
	}
	slices.Sort(skipped)
	return group, skipped, nil
}
