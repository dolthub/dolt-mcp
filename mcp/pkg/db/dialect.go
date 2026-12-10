package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
)

// DialectType represents the type of SQL database dialect.
type DialectType string

const (
	DialectMySQL    DialectType = "mysql"
	DialectPostgres DialectType = "postgres"
	DialectDoltLite DialectType = "doltlite"
)

// Validation errors returned by Dialect validation methods.
var (
	ErrInvalidSQLReadQuery        = errors.New("invalid read query")
	ErrInvalidSQLWriteQuery       = errors.New("invalid write query")
	ErrInvalidCreateTableSQLQuery = errors.New("invalid create table statement")
	ErrInvalidAlterTableSQLQuery  = errors.New("invalid alter table statement")
)

// DoltProcedure represents a Dolt stored procedure name shared across dialects.
type DoltProcedure string

const (
	DoltCheckout DoltProcedure = "DOLT_CHECKOUT"
	DoltCommit   DoltProcedure = "DOLT_COMMIT"
	DoltBranch   DoltProcedure = "DOLT_BRANCH"
	DoltAdd      DoltProcedure = "DOLT_ADD"
	DoltReset    DoltProcedure = "DOLT_RESET"
	DoltMerge    DoltProcedure = "DOLT_MERGE"
	DoltRemote   DoltProcedure = "DOLT_REMOTE"
	DoltClone    DoltProcedure = "DOLT_CLONE"
	DoltFetch    DoltProcedure = "DOLT_FETCH"
	DoltPush     DoltProcedure = "DOLT_PUSH"
	DoltPull     DoltProcedure = "DOLT_PULL"
)

// Dialect encapsulates all SQL dialect differences between database engines.
type Dialect interface {
	// SupportsTool returns whether the given tool name is supported by this dialect.
	SupportsTool(toolName string) bool

	// Connection setup
	DriverName() string
	FormatDSN(c Config) string
	ConfigureTLS(c *Config) error

	// SQL generation
	QuoteIdentifier(name string) string
	CallProcedure(proc DoltProcedure, args ...string) string
	// UseDatabase returns a statement selecting the given database, or ""
	// when the dialect has no database selection (single-database engines).
	UseDatabase(database string) string

	// Schema inspection statements, which have no common syntax across engines.
	ShowTablesQuery() string
	ShowCreateTableQuery(table string) string
	DescribeTableQuery(table string) string

	// HashOfFunction returns a SQL expression resolving the given ref to a
	// commit hash.
	HashOfFunction(ref string) string
	// ListTableDiffChangesQuery returns a query listing dolt_diff_<table>
	// changes between two commits. fromExpr and toExpr are SQL expressions
	// (a quoted ref string or a HashOfFunction expression).
	ListTableDiffChangesQuery(table, fromExpr, toExpr string) string

	// SQL validation
	ValidateReadQuery(query string) error
	ValidateWriteQuery(query string) error
	ValidateCreateTableQuery(query string) error
	ValidateAlterTableQuery(query string) error
}

// EmbeddedDialect is implemented by dialects for in-process engines. Rather
// than dialing a server per transaction, an embedded dialect opens one shared
// *sql.DB in PrepareDatabase and pins a connection from it per transaction.
type EmbeddedDialect interface {
	Dialect

	// OpenDatabase opens and verifies the shared handle for the configured
	// database.
	OpenDatabase(c Config) (*sql.DB, error)
	// PrepareConn runs per-connection setup before a transaction begins.
	PrepareConn(ctx context.Context, conn *sql.Conn, c Config) error
}

// ConfigValidator is implemented by dialects whose Config requirements differ
// from the default host/user/port checks.
type ConfigValidator interface {
	ValidateConfig(c Config) error
}

// BranchDatabaseSelector is implemented by dialects that can fall back to
// selecting a database and branch in a single statement (for example,
// USE `db/branch`) when invoking DOLT_CHECKOUT is denied by database privileges.
type BranchDatabaseSelector interface {
	UseDatabaseOnBranch(database, branch string) string
	IsCheckoutPermissionDenied(err error) bool
}

// StringLiteralEscaper is implemented by dialects whose single-quoted string
// literal escaping differs from standard SQL (for example, MySQL backslash
// escaping).
type StringLiteralEscaper interface {
	EscapeStringLiteral(s string) string
}

// DialectFactory constructs a new Dialect instance.
type DialectFactory func() Dialect

// ErrDialectNotRegistered is returned when a dialect's package was not linked
// into the binary.
var ErrDialectNotRegistered = errors.New("dialect not registered")

var (
	dialectsMu sync.RWMutex
	dialects   = map[DialectType]DialectFactory{
		DialectMySQL: func() Dialect { return NewMySQLDialect() },
	}
)

// RegisterDialect makes a dialect available to NewDialect. It is intended to
// be called from the init function of a dialect package, so that a binary
// only links the drivers and parsers of the dialects it imports. It panics if
// f is nil or the dialect type is already registered.
func RegisterDialect(dt DialectType, f DialectFactory) {
	dialectsMu.Lock()
	defer dialectsMu.Unlock()
	if f == nil {
		panic("db: RegisterDialect factory is nil")
	}
	if _, dup := dialects[dt]; dup {
		panic(fmt.Sprintf("db: RegisterDialect called twice for dialect %q", dt))
	}
	dialects[dt] = f
}

// NewDialect creates a Dialect for the given DialectType. The empty
// DialectType selects MySQL. Dialects other than MySQL are only available
// once their package (for example
// github.com/dolthub/dolt-mcp/mcp/pkg/db/postgres) has been imported.
func NewDialect(dt DialectType) (Dialect, error) {
	if dt == "" {
		dt = DialectMySQL
	}
	dialectsMu.RLock()
	f, ok := dialects[dt]
	dialectsMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: %q is not supported by this binary", ErrDialectNotRegistered, dt)
	}
	return f(), nil
}

// EscapeStringLiteral escapes s for use inside a single-quoted SQL string
// literal.
func EscapeStringLiteral(s string) string {
	return strings.ReplaceAll(s, "'", "''")
}

// EscapeDialectStringLiteral escapes s for use inside a single-quoted SQL
// string literal according to d, defaulting to EscapeStringLiteral.
func EscapeDialectStringLiteral(d Dialect, s string) string {
	if esc, ok := d.(StringLiteralEscaper); ok {
		return esc.EscapeStringLiteral(s)
	}
	return EscapeStringLiteral(s)
}

var readOnlyDoltFunctions = map[string]bool{
	"dolt_version":                         true,
	"dolt_hashof":                          true,
	"dolt_hashof_table":                    true,
	"dolt_hashof_db":                       true,
	"dolt_merge_base":                      true,
	"dolt_diff":                            true,
	"dolt_diff_summary":                    true,
	"dolt_diff_stat":                       true,
	"dolt_schema_diff":                     true,
	"dolt_patch":                           true,
	"dolt_log":                             true,
	"dolt_test_run":                        true,
	"dolt_preview_merge_conflicts":         true,
	"dolt_preview_merge_conflicts_summary": true,
	"dolt_query_diff":                      true,
	"dolt_reflog":                          true,
	"dolt_branch_status":                   true,
}

// IsMutatingDoltFunction reports whether a dolt_* SQL function name should be
// treated as potentially mutating. Only explicitly allowlisted read-only
// dolt_* functions (and per-table diff/history functions) are permitted in
// read-only queries.
func IsMutatingDoltFunction(name string) bool {
	lower := strings.ToLower(name)
	if !strings.HasPrefix(lower, "dolt_") {
		return false
	}
	if readOnlyDoltFunctions[lower] {
		return false
	}
	if strings.HasPrefix(lower, "dolt_diff_") ||
		strings.HasPrefix(lower, "dolt_commit_diff_") ||
		strings.HasPrefix(lower, "dolt_history_") {
		return false
	}
	return true
}
