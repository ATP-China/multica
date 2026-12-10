-- name: BindFeishuTenantUser :one
INSERT INTO feishu_tenant_user_binding (multica_user_id, tenant_key, feishu_user_id)
SELECT id, sqlc.arg(tenant_key), sqlc.arg(feishu_user_id)
FROM "user"
WHERE id = sqlc.arg(multica_user_id) AND deleted_at IS NULL
FOR SHARE
ON CONFLICT (multica_user_id, tenant_key) DO UPDATE
SET feishu_user_id = EXCLUDED.feishu_user_id
WHERE feishu_tenant_user_binding.feishu_user_id = EXCLUDED.feishu_user_id
RETURNING feishu_user_id;

-- name: ListFeishuIssueGroupCandidates :many
SELECT sqlc.embed(m), u.name, COALESCE(b.feishu_user_id, '')::text AS feishu_user_id
FROM member m
JOIN "user" u ON u.id = m.user_id AND u.deleted_at IS NULL
LEFT JOIN feishu_tenant_user_binding b ON b.multica_user_id = m.user_id AND b.tenant_key = sqlc.arg(tenant_key)
WHERE m.workspace_id = sqlc.arg(workspace_id) AND m.user_id = ANY(sqlc.arg(user_ids)::uuid[])
  AND m.role IN ('owner', 'admin', 'member', 'guest');

-- name: SwapIssueFeishuGroup :one
UPDATE issue SET
    metadata = CASE WHEN sqlc.narg(next_state)::text IS NULL THEN metadata - 'atp.feishu_group'
        ELSE jsonb_set(metadata, '{atp.feishu_group}', to_jsonb(sqlc.narg(next_state)::text)) END,
    revision = revision + 1
WHERE id = sqlc.arg(id) AND workspace_id = sqlc.arg(workspace_id)
  AND (metadata ->> 'atp.feishu_group') IS NOT DISTINCT FROM sqlc.narg(previous_state)::text
RETURNING metadata, revision;
