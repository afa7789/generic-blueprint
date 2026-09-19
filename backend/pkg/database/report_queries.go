package database

// ReportQuery is raw SQL that is assembled outside the typed query path and
// therefore never checked against the schema by the compiler.
type ReportQuery struct {
	Name string
	SQL  string
}

// ReportQueries are the aggregate queries behind the admin reporting surface.
// The migrations test suite EXPLAINs every entry against the migrated schema, so
// a query that stopped matching the schema fails the suite instead of the
// dashboard.
var ReportQueries = []ReportQuery{
	{
		Name: "users_by_role",
		SQL:  `SELECT role, COUNT(*) AS total FROM users GROUP BY role ORDER BY role`,
	},
	{
		Name: "users_by_tenant",
		SQL:  `SELECT tenant_id, COUNT(*) AS total FROM users GROUP BY tenant_id ORDER BY tenant_id`,
	},
	{
		Name: "active_products",
		SQL:  `SELECT COUNT(*) AS total, COALESCE(SUM(stock), 0) AS stock FROM products WHERE is_active = true`,
	},
	{
		Name: "orders_by_status",
		SQL:  `SELECT status, COUNT(*) AS total, COALESCE(SUM(total), 0) AS revenue FROM orders GROUP BY status ORDER BY status`,
	},
	{
		Name: "revenue_by_day",
		SQL:  `SELECT date_trunc('day', created_at) AS day, COALESCE(SUM(total), 0) AS revenue FROM orders WHERE status IN ('paid', 'completed') GROUP BY 1 ORDER BY 1`,
	},
	{
		Name: "blog_posts_by_status",
		SQL:  `SELECT status, COUNT(*) AS total FROM blog_posts GROUP BY status ORDER BY status`,
	},
	{
		Name: "job_executions_by_status",
		SQL:  `SELECT status, COUNT(*) AS total, COALESCE(AVG(duration_ms), 0) AS avg_duration_ms FROM job_executions GROUP BY status ORDER BY status`,
	},
	{
		Name: "audit_logs_by_action",
		SQL:  `SELECT action, COUNT(*) AS total FROM audit_logs GROUP BY action ORDER BY total DESC`,
	},
	{
		Name: "app_logs_by_level",
		SQL:  `SELECT level, COUNT(*) AS total FROM app_logs GROUP BY level ORDER BY level`,
	},
	{
		Name: "waitlist_by_source",
		SQL:  `SELECT COALESCE(source, 'unknown') AS source, COUNT(*) AS total FROM waitlist GROUP BY 1 ORDER BY total DESC`,
	},
}
