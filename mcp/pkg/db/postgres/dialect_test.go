package postgres

import (
	"errors"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/require"

	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
)

func TestPostgresDialectIsRegistered(t *testing.T) {
	d, err := db.NewDialect(db.DialectPostgres)
	require.NoError(t, err)
	require.IsType(t, &Dialect{}, d)
}

func TestPostgresDiffTableIdentifiersAndRefsAreEscaped(t *testing.T) {
	postgres := NewDialect()
	require.Equal(t,
		`SELECT * FROM "dolt_diff_odd""name" WHERE from_commit = 'from' AND to_commit = 'to';`,
		postgres.ListTableDiffChangesQuery(`odd"name`, "'from'", "'to'"))
	require.Equal(t, "HASHOF('a''b')", postgres.HashOfFunction("a'b"))
	require.Equal(t, "SELECT dolt_branch('a''b');", postgres.CallProcedure(db.DoltBranch, "a'b"))
}

func TestPostgresUseDatabaseOnBranch(t *testing.T) {
	postgres := NewDialect()
	require.Equal(t, `USE "mydb/main";`, postgres.UseDatabaseOnBranch("mydb", "main"))
	require.Equal(t, `USE "mydb/feature/sub";`, postgres.UseDatabaseOnBranch("mydb", "feature/sub"))
	require.Equal(t, `USE "my""db/br""anch";`, postgres.UseDatabaseOnBranch(`my"db`, `br"anch`))
	require.Equal(t, "", postgres.UseDatabaseOnBranch("", "main"))
	require.Equal(t, "", postgres.UseDatabaseOnBranch("mydb", ""))

	require.True(t, postgres.IsCheckoutPermissionDenied(&pgconn.PgError{Code: "42501"}))
	require.False(t, postgres.IsCheckoutPermissionDenied(&pgconn.PgError{Code: "42P01"}))
	require.False(t, postgres.IsCheckoutPermissionDenied(errors.New("other")))
}
