package main

import (
	"context"
	"fmt"
	"math/rand/v2"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestFeishuTenantBindingRenumberPreservesData(t *testing.T) {
	t.Parallel()
	const (
		oldTableVersion = "786_feishu_tenant_user_binding"
		oldIndexVersion = "787_feishu_tenant_user_binding_identity_idx"
		tableVersion    = "9999786_feishu_tenant_user_binding"
		indexVersion    = "9999787_feishu_tenant_user_binding_identity_idx"
	)
	admin := openTestPool(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	schema := fmt.Sprintf("migrate_feishu_binding_%d_%d", time.Now().UnixNano(), rand.Uint32())
	ident := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+ident); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := admin.Exec(cleanupCtx, "DROP SCHEMA "+ident+" CASCADE"); err != nil {
			t.Errorf("drop test schema: %v", err)
		}
	})
	pool := openTestPoolWithSearchPath(t, schema)
	options := runOptions{
		Direction: "up", Files: realMigrationFiles(t, []string{tableVersion, indexVersion}, "up"),
		SchemaMigrationsTable: schema + ".schema_migrations",
		AdvisoryLockKey:       int64(rand.Uint64()&0x7fffffffffffffff) | 1,
		Hooks:                 hooksForDirection("up"),
	}
	if err := runMigrations(ctx, pool, options); err != nil {
		t.Fatalf("apply to a fresh schema: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE schema_migrations
		SET version = CASE version WHEN $1 THEN $2 WHEN $3 THEN $4 END
		WHERE version IN ($1, $3)`, tableVersion, oldTableVersion, indexVersion, oldIndexVersion); err != nil {
		t.Fatal(err)
	}
	const memberID = "c26fc7e7-d543-4c89-82c5-35b83cca6dd2"
	if _, err := pool.Exec(ctx, `INSERT INTO feishu_tenant_user_binding (multica_user_id, tenant_key, feishu_user_id)
		VALUES ($1, 'test-tenant', 'test-user')`, memberID); err != nil {
		t.Fatal(err)
	}
	const indexOID = `SELECT 'uq_feishu_tenant_user_binding_identity'::regclass::oid`
	var originalOID uint32
	if err := pool.QueryRow(ctx, indexOID).Scan(&originalOID); err != nil {
		t.Fatal(err)
	}
	if err := runMigrations(ctx, pool, options); err != nil {
		t.Fatalf("upgrade a schema with both old versions applied: %v", err)
	}
	var userID string
	if err := pool.QueryRow(ctx, `SELECT feishu_user_id FROM feishu_tenant_user_binding
		WHERE multica_user_id = $1 AND tenant_key = 'test-tenant'`, memberID).Scan(&userID); err != nil || userID != "test-user" {
		t.Fatalf("existing binding changed: user ID = %q, error = %v", userID, err)
	}
	var updatedOID uint32
	if err := pool.QueryRow(ctx, indexOID).Scan(&updatedOID); err != nil || updatedOID != originalOID {
		t.Fatalf("existing index was replaced: original OID = %d, current OID = %d, error = %v", originalOID, updatedOID, err)
	}
	assertIndexValidity(t, pool, schema, "uq_feishu_tenant_user_binding_identity", true)
	for _, version := range []string{oldTableVersion, oldIndexVersion, tableVersion, indexVersion} {
		assertMigrationVersionRecorded(t, ctx, pool, schema, version, true)
	}
}
