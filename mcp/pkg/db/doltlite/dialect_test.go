package doltlite

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
)

func TestDoltLiteDialectCallProcedure(t *testing.T) {
	d := NewDialect()

	require.Equal(t,
		"SELECT dolt_commit('-m', 'my message');",
		d.CallProcedure(db.DoltCommit, "-m", "my message"))

	require.Equal(t,
		"SELECT dolt_branch('feature');",
		d.CallProcedure(db.DoltBranch, "feature"))

	require.Equal(t,
		"SELECT CASE WHEN active_branch() = 'feature' THEN 0 ELSE dolt_checkout('feature') END;",
		d.CallProcedure(db.DoltCheckout, "feature"))

	require.Equal(t,
		"SELECT dolt_commit('-m', 'it''s a message');",
		d.CallProcedure(db.DoltCommit, "-m", "it's a message"))

	require.Equal(t, "SELECT dolt_reset();", d.CallProcedure(db.DoltReset, "."))
	require.Equal(t,
		"SELECT CASE WHEN active_branch() = 'main' THEN 0 ELSE dolt_branch('-f', 'main') END;",
		d.CallProcedure(db.DoltBranch, "-f", "main"))
	require.Equal(t,
		"SELECT dolt_push('origin', 'main', '--force');",
		d.CallProcedure(db.DoltPush, "--force", "origin", "main"))
}

func TestDoltLiteDialectSQLGeneration(t *testing.T) {
	d := NewDialect()

	require.Equal(t, `"my""table"`, d.QuoteIdentifier(`my"table`))
	require.Equal(t, "", d.UseDatabase("anything"))
	require.Contains(t, d.ShowTablesQuery(), "sqlite_schema")
	require.Contains(t, d.ShowCreateTableQuery("people"), "name = 'people'")
	require.Contains(t, d.DescribeTableQuery("people"), "pragma_table_info('people')")
	require.Contains(t, d.ShowCreateTableQuery("it's"), "name = 'it''s'")
}

func TestDoltLiteDiffTableIdentifiersAndRefsAreEscaped(t *testing.T) {
	lite := NewDialect()
	require.Equal(t,
		`SELECT * FROM "dolt_diff_odd""name"('from', 'to');`,
		lite.ListTableDiffChangesQuery(`odd"name`, "'from'", "'to'"))
	require.Equal(t, "dolt_hashof('a''b')", lite.HashOfFunction("a'b"))
}

func TestDoltLiteDialectSupportsTool(t *testing.T) {
	d := NewDialect()

	unsupported := []string{
		"list_databases",
		"create_database",
		"drop_database",
		"clone_database",
		"show_processlist",
		"kill_process",
	}
	for _, name := range unsupported {
		require.False(t, d.SupportsTool(name), "expected %s to be unsupported", name)
	}

	supported := []string{
		"query",
		"exec",
		"show_tables",
		"create_dolt_commit",
		"list_dolt_branches",
		"merge_dolt_branch",
		"dolt_push_branch",
		"dolt_pull_branch",
		"add_dolt_remote",
		"run_dolt_tests",
		"add_dolt_test",
		"remove_dolt_test",
		"get_dolt_merge_status",
	}
	for _, name := range supported {
		require.True(t, d.SupportsTool(name), "expected %s to be supported", name)
	}
}

func TestDoltLiteDialectValidateReadQuery(t *testing.T) {
	d := NewDialect()

	valid := []string{
		"SELECT * FROM people;",
		"  select 1",
		"WITH t AS (SELECT 1) SELECT * FROM t;",
		"EXPLAIN SELECT 1;",
		"-- comment\nSELECT 1;",
		"/* comment */ SELECT 1;",
		"SELECT * FROM dolt_log;",
		"SELECT * FROM dolt_branches;",
		"SELECT active_branch();",
		"SELECT dolt_merge_base('main', 'feature');",
		"SELECT dolt_hashof('HEAD');",
	}
	for _, q := range valid {
		require.NoError(t, d.ValidateReadQuery(q), "expected valid read query: %s", q)
	}

	invalid := []string{
		"INSERT INTO people VALUES (1);",
		"UPDATE people SET name = 'x';",
		"DELETE FROM people;",
		"DROP TABLE people;",
		"",
		"SELECT dolt_commit('-m', 'sneaky');",
		"SELECT dolt_commit/*comment*/('-m', 'sneaky');",
		"SELECT dolt_commit\f('-m', 'sneaky');",
		`SELECT "dolt_commit"('-m', 'sneaky');`,
		"SELECT `dolt_commit`('-m', 'sneaky');",
		"SELECT [dolt_commit]('-m', 'sneaky');",
		"SELECT dolt_clean();",
		"SELECT dolt_checkout('main');",
		"SELECT dolt_reset('--hard');",
		"select DOLT_MERGE('feature');",
		"WITH cte AS (SELECT 1) INSERT INTO people VALUES (1);",
		"EXPLAIN DELETE FROM people;",
		"SELECT 1; DELETE FROM people;",
		"SELECT 1; SELECT 2;",
	}
	for _, q := range invalid {
		require.Error(t, d.ValidateReadQuery(q), "expected invalid read query: %s", q)
	}
}

func TestDoltLiteDialectReadQueryAllowsSemicolonsInTrivia(t *testing.T) {
	d := NewDialect()

	require.NoError(t, d.ValidateReadQuery("SELECT ';' AS value;"))
	require.NoError(t, d.ValidateReadQuery("SELECT 1; -- trailing ; comment\n"))
	require.NoError(t, d.ValidateReadQuery("SELECT 'it''s; fine'; /* ; */"))
}

func TestDoltLiteDialectValidateWriteQuery(t *testing.T) {
	d := NewDialect()

	valid := []string{
		"INSERT INTO people VALUES (1);",
		"UPDATE people SET name = 'x';",
		"DELETE FROM people;",
		"REPLACE INTO people VALUES (1);",
		"SELECT dolt_commit('-Am', 'commit through exec');",
		"SELECT dolt_creds_new();",
	}
	for _, q := range valid {
		require.NoError(t, d.ValidateWriteQuery(q), "expected valid write query: %s", q)
	}

	invalid := []string{
		"SELECT * FROM people;",
		"WITH t AS (SELECT 1) SELECT * FROM t;",
		"",
	}
	for _, q := range invalid {
		require.Error(t, d.ValidateWriteQuery(q), "expected invalid write query: %s", q)
	}
}

func TestDoltLiteDialectValidateDDLQueries(t *testing.T) {
	d := NewDialect()

	require.NoError(t, d.ValidateCreateTableQuery("CREATE TABLE t (id INTEGER PRIMARY KEY);"))
	require.Error(t, d.ValidateCreateTableQuery("SELECT 1;"))
	require.Error(t, d.ValidateCreateTableQuery("DROP TABLE t;"))
	require.Error(t, d.ValidateCreateTableQuery("CREATE INDEX idx ON t(id);"))

	require.NoError(t, d.ValidateAlterTableQuery("ALTER TABLE t ADD COLUMN c TEXT;"))
	require.Error(t, d.ValidateAlterTableQuery("CREATE TABLE t (id INTEGER);"))
	require.Error(t, d.ValidateAlterTableQuery("SELECT 1;"))
}
