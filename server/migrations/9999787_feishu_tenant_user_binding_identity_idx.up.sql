-- Keep the valid index from 787_feishu_tenant_user_binding_identity_idx.
CREATE UNIQUE INDEX CONCURRENTLY IF NOT EXISTS uq_feishu_tenant_user_binding_identity ON feishu_tenant_user_binding (tenant_key, feishu_user_id);
