-- Migration 023 (down): Row Level Security for tenant isolation on users

DROP POLICY IF EXISTS users_tenant_isolation ON users;
ALTER TABLE users DISABLE ROW LEVEL SECURITY;
