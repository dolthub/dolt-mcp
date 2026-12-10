package db

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewDialectDefaultsToMySQL(t *testing.T) {
	for _, dt := range []DialectType{"", DialectMySQL} {
		d, err := NewDialect(dt)
		require.NoError(t, err)
		require.IsType(t, &MySQLDialect{}, d)
	}
}

func TestNewDialectRequiresRegistration(t *testing.T) {
	// The postgres and doltlite packages are not imported by package db, so
	// their dialects must not be available here.
	for _, dt := range []DialectType{DialectPostgres, DialectDoltLite, "bogus"} {
		_, err := NewDialect(dt)
		require.True(t, errors.Is(err, ErrDialectNotRegistered), "dialect %q: %v", dt, err)
	}
}

func TestConfigValidateRejectsUnregisteredDialect(t *testing.T) {
	config := Config{DialectType: DialectPostgres, Host: "localhost", User: "root", Port: 5432}
	require.ErrorIs(t, config.Validate(), ErrDialectNotRegistered)
}

func TestRegisterDialectPanicsOnDuplicate(t *testing.T) {
	require.Panics(t, func() {
		RegisterDialect(DialectMySQL, func() Dialect { return NewMySQLDialect() })
	})
}

func TestMySQLDiffTableIdentifiersAndRefsAreEscaped(t *testing.T) {
	mysql := NewMySQLDialect()
	require.Equal(t,
		"SELECT * FROM `dolt_diff_odd``name` WHERE from_commit = 'from' AND to_commit = 'to';",
		mysql.ListTableDiffChangesQuery("odd`name", "'from'", "'to'"))
	require.Equal(t, "HASHOF('a''b')", mysql.HashOfFunction("a'b"))
	require.Equal(t, `HASHOF('a\\''b')`, mysql.HashOfFunction(`a\'b`))
	require.Equal(t, "CALL DOLT_BRANCH('a''b');", mysql.CallProcedure(DoltBranch, "a'b"))
	require.Equal(t, `CALL DOLT_BRANCH('a\\''b');`, mysql.CallProcedure(DoltBranch, `a\'b`))
}

func TestMySQLUseDatabaseOnBranch(t *testing.T) {
	mysql := NewMySQLDialect()
	require.Equal(t, "USE `mydb/main`;", mysql.UseDatabaseOnBranch("mydb", "main"))
	require.Equal(t, "USE `mydb/feature/sub`;", mysql.UseDatabaseOnBranch("mydb", "feature/sub"))
	require.Equal(t, "USE `my``db/br``anch`;", mysql.UseDatabaseOnBranch("my`db", "br`anch"))
	require.Equal(t, "", mysql.UseDatabaseOnBranch("", "main"))
	require.Equal(t, "", mysql.UseDatabaseOnBranch("mydb", ""))
}
