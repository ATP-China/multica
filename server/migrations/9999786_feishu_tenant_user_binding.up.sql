-- Reuse the table from 786_feishu_tenant_user_binding on upgrades.
CREATE TABLE IF NOT EXISTS feishu_tenant_user_binding (
    multica_user_id UUID NOT NULL,
    tenant_key TEXT NOT NULL,
    feishu_user_id TEXT NOT NULL,
    PRIMARY KEY (multica_user_id, tenant_key)
);
