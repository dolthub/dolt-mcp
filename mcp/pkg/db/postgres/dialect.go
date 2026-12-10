// Package postgres provides the DoltgreSQL (PostgreSQL-compatible) dialect.
// Importing it registers db.DialectPostgres with the db package and links the
// pgx driver and PostgreSQL parser into the binary.
package postgres

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dolthub/dolt-mcp/mcp/pkg/db"

	"github.com/jackc/pgx/v5/pgconn"
	_ "github.com/jackc/pgx/v5/stdlib"
	pganalyze "github.com/pganalyze/pg_query_go/v6"
	pg_query "github.com/wasilibs/go-pgquery"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func init() {
	db.RegisterDialect(db.DialectPostgres, func() db.Dialect { return NewDialect() })
}

// Dialect implements db.Dialect for PostgreSQL-compatible DoltgreSQL servers.
type Dialect struct {
	unsupportedTools map[string]bool
}

var (
	_ db.Dialect                = &Dialect{}
	_ db.BranchDatabaseSelector = &Dialect{}
)

func NewDialect() *Dialect {
	return &Dialect{
		unsupportedTools: map[string]bool{
			"add_dolt_test":    true,
			"remove_dolt_test": true,
			"run_dolt_tests":   true,
			"kill_process":     true,
			"show_processlist": true,
		},
	}
}

func (d *Dialect) SupportsTool(toolName string) bool {
	return !d.unsupportedTools[toolName]
}

func (d *Dialect) DriverName() string {
	return "pgx"
}

func (d *Dialect) FormatDSN(c db.Config) string {
	if c.DSN != "" {
		return c.DSN
	}

	dsn := fmt.Sprintf("postgres://%s:%s@%s:%d", c.User, c.Password, c.Host, c.Port)
	if c.DatabaseName != "" {
		dsn += "/" + c.DatabaseName
	}

	options := []string{}
	sslMode := d.mapTLSToSSLMode(c.TLS, c.TLSCAFile)
	if sslMode != "" {
		options = append(options, fmt.Sprintf("sslmode=%s", sslMode))
	}
	if c.TLSCAFile != "" {
		options = append(options, fmt.Sprintf("sslrootcert=%s", c.TLSCAFile))
	}
	if c.MultiStatements {
		// PostgreSQL's extended query protocol (pgx's default) handles only
		// one statement per call. Simple protocol supports ';'-separated
		// multi-statement queries, mirroring MySQL's multiStatements=true.
		options = append(options, "default_query_exec_mode=simple_protocol")
	}
	if len(options) > 0 {
		dsn += "?" + strings.Join(options, "&")
	}

	return dsn
}

func (d *Dialect) mapTLSToSSLMode(tls, tlsCAFile string) string {
	switch tls {
	case "true":
		if tlsCAFile != "" {
			return "verify-ca"
		}
		return "require"
	case "false", "":
		return "disable"
	case "skip-verify":
		return "require"
	case "preferred":
		return "prefer"
	default:
		return "disable"
	}
}

func (d *Dialect) ConfigureTLS(_ *db.Config) error {
	// PostgreSQL handles TLS via sslmode DSN parameter, configured in FormatDSN.
	return nil
}

func (d *Dialect) QuoteIdentifier(name string) string {
	return fmt.Sprintf(`"%s"`, strings.ReplaceAll(name, `"`, `""`))
}

func (d *Dialect) CallProcedure(proc db.DoltProcedure, args ...string) string {
	pgName := strings.ToLower(string(proc))
	quotedArgs := make([]string, len(args))
	for i, arg := range args {
		quotedArgs[i] = fmt.Sprintf("'%s'", db.EscapeStringLiteral(arg))
	}
	return fmt.Sprintf("SELECT %s(%s);", pgName, strings.Join(quotedArgs, ", "))
}

func (d *Dialect) UseDatabase(database string) string {
	return fmt.Sprintf("USE %s;", d.QuoteIdentifier(database))
}

func (d *Dialect) UseDatabaseOnBranch(database, branch string) string {
	if database == "" || branch == "" {
		return ""
	}
	return fmt.Sprintf("USE %s;", d.QuoteIdentifier(database+"/"+branch))
}

// IsCheckoutPermissionDenied reports whether err is a PostgreSQL insufficient
// privilege error (SQLSTATE 42501) denying execution of dolt_checkout.
func (d *Dialect) IsCheckoutPermissionDenied(err error) bool {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "42501"
	}
	return false
}

func (d *Dialect) ShowTablesQuery() string {
	return "SHOW TABLES;"
}

func (d *Dialect) ShowCreateTableQuery(table string) string {
	return fmt.Sprintf("SHOW CREATE TABLE %s;", d.QuoteIdentifier(table))
}

func (d *Dialect) DescribeTableQuery(table string) string {
	return fmt.Sprintf("DESCRIBE %s;", d.QuoteIdentifier(table))
}

func (d *Dialect) HashOfFunction(ref string) string {
	return fmt.Sprintf("HASHOF('%s')", strings.ReplaceAll(ref, "'", "''"))
}

func (d *Dialect) ListTableDiffChangesQuery(table, fromExpr, toExpr string) string {
	diffTable := d.QuoteIdentifier("dolt_diff_" + table)
	return fmt.Sprintf("SELECT * FROM %s WHERE from_commit = %s AND to_commit = %s;", diffTable, fromExpr, toExpr)
}

// SQL validation using the PostgreSQL parser.

func (d *Dialect) parseSQLQuery(query string) (*pganalyze.ParseResult, error) {
	return pg_query.Parse(query)
}

func pgContainsUnsafeReadNode(msg protoreflect.Message) bool {
	if !msg.IsValid() {
		return false
	}

	switch n := msg.Interface().(type) {
	case *pganalyze.InsertStmt, *pganalyze.UpdateStmt, *pganalyze.DeleteStmt, *pganalyze.MergeStmt, *pganalyze.IntoClause:
		return true
	case *pganalyze.FuncCall:
		if len(n.Funcname) > 0 {
			last := n.Funcname[len(n.Funcname)-1].GetString_().GetSval()
			if db.IsMutatingDoltFunction(last) {
				return true
			}
		}
	}

	unsafe := false
	msg.Range(func(fd protoreflect.FieldDescriptor, v protoreflect.Value) bool {
		if fd.IsMap() || fd.Kind() != protoreflect.MessageKind {
			return true
		}
		if fd.IsList() {
			list := v.List()
			for i := 0; i < list.Len(); i++ {
				if pgContainsUnsafeReadNode(list.Get(i).Message()) {
					unsafe = true
					return false
				}
			}
			return true
		}
		if pgContainsUnsafeReadNode(v.Message()) {
			unsafe = true
			return false
		}
		return true
	})
	return unsafe
}

func (d *Dialect) isReadOnlyStatement(result *pganalyze.ParseResult) bool {
	if len(result.Stmts) != 1 || result.Stmts[0].Stmt == nil {
		return false
	}
	node := result.Stmts[0].Stmt
	switch {
	case node.GetSelectStmt() != nil, node.GetVariableShowStmt() != nil:
		return !pgContainsUnsafeReadNode(node.ProtoReflect())
	case node.GetExplainStmt() != nil:
		exp := node.GetExplainStmt()
		for _, opt := range exp.Options {
			if def := opt.GetDefElem(); def != nil && strings.EqualFold(def.Defname, "analyze") {
				return false
			}
		}
		if exp.Query == nil {
			return false
		}
		if exp.Query.GetSelectStmt() == nil && exp.Query.GetVariableShowStmt() == nil {
			return false
		}
		return !pgContainsUnsafeReadNode(exp.Query.ProtoReflect())
	default:
		return false
	}
}

func (d *Dialect) ValidateReadQuery(query string) error {
	result, err := d.parseSQLQuery(query)
	if err != nil {
		return err
	}
	if d.isReadOnlyStatement(result) {
		return nil
	}
	return db.ErrInvalidSQLReadQuery
}

func (d *Dialect) ValidateWriteQuery(query string) error {
	result, err := d.parseSQLQuery(query)
	if err != nil {
		return err
	}
	if d.isReadOnlyStatement(result) {
		return db.ErrInvalidSQLWriteQuery
	}
	return nil
}

func (d *Dialect) ValidateCreateTableQuery(query string) error {
	result, err := d.parseSQLQuery(query)
	if err != nil {
		return err
	}
	if len(result.Stmts) > 0 && result.Stmts[0].Stmt.GetCreateStmt() != nil {
		return nil
	}
	return db.ErrInvalidCreateTableSQLQuery
}

func (d *Dialect) ValidateAlterTableQuery(query string) error {
	result, err := d.parseSQLQuery(query)
	if err != nil {
		return err
	}
	if len(result.Stmts) > 0 && result.Stmts[0].Stmt.GetAlterTableStmt() != nil {
		return nil
	}
	return db.ErrInvalidAlterTableSQLQuery
}
