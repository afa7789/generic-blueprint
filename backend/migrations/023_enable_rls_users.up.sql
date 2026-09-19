-- Migration 023: Row Level Security for tenant isolation on users
--
-- RLS is enabled but NOT forced: the table owner (the role that runs the
-- migrations and, normally, the application) keeps full access, so a
-- single-tenant deployment and the "old binary against a newer schema" rollback
-- path keep working. Every non-owner role sees only the rows of the tenant
-- carried by app.current_tenant, which database.RunInTenantTx sets as a
-- transaction-local setting.
--
-- DORMANT: tenant isolation is not active in production and this migration alone
-- does not turn it on. The application connects as `blueprint`, the table owner,
-- which bypasses these policies (ENABLE is not FORCE). Activating it requires,
-- together: (1) a non-owner database role for the DSN, with GRANTs on the
-- tables; (2) FORCE ROW LEVEL SECURITY on users (and every other tenant-scoped
-- table), so even the owner is subject to the policy; (3) mounting
-- middleware.RequireTenant on the tenant-scoped route group, and reading through
-- database.RunInTenantTx. See docs/DEFERRED.md DEF-010 for the reopening trigger.

ALTER TABLE users ENABLE ROW LEVEL SECURITY;

DROP POLICY IF EXISTS users_tenant_isolation ON users;
CREATE POLICY users_tenant_isolation ON users
    USING (
        tenant_id IS NOT NULL
        AND tenant_id = current_setting('app.current_tenant', true)::uuid
    )
    WITH CHECK (
        tenant_id IS NOT NULL
        AND tenant_id = current_setting('app.current_tenant', true)::uuid
    );
