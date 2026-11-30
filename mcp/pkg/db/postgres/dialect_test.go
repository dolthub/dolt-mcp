package postgres

import (
	"testing"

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
