package db

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/go-sql-driver/mysql"

	gosql "github.com/dolthub/go-mysql-server/sql"
	"github.com/dolthub/vitess/go/vt/sqlparser"
)

// MySQLDialect implements Dialect for MySQL-compatible Dolt servers.
type MySQLDialect struct {
	unsupportedTools map[string]bool
}

var (
	_ Dialect                = &MySQLDialect{}
	_ BranchDatabaseSelector = &MySQLDialect{}
	_ StringLiteralEscaper   = &MySQLDialect{}
)

func NewMySQLDialect() *MySQLDialect {
	return &MySQLDialect{}
}

func (d *MySQLDialect) SupportsTool(toolName string) bool {
	if d.unsupportedTools == nil {
		return true
	}
	return !d.unsupportedTools[toolName]
}

func (d *MySQLDialect) DriverName() string {
	return "mysql"
}

func (d *MySQLDialect) FormatDSN(c Config) string {
	if c.DSN != "" {
		return c.DSN
	}

	dsn := fmt.Sprintf("%s:%s@tcp(%s:%d)/", c.User, c.Password, c.Host, c.Port)
	if c.DatabaseName != "" {
		dsn += c.DatabaseName
	}

	options := []string{}
	if c.ParseTime {
		options = append(options, "parseTime=true")
	}
	if c.MultiStatements {
		options = append(options, "multiStatements=true")
	}
	if c.TLS != "" {
		options = append(options, fmt.Sprintf("tls=%s", c.TLS))
	}
	if len(options) > 0 {
		dsn += "?" + strings.Join(options, "&")
	}

	return dsn
}

func (d *MySQLDialect) ConfigureTLS(c *Config) error {
	if c.TLSCAFile == "" {
		return nil
	}
	rootCertPool := x509.NewCertPool()
	pem, err := os.ReadFile(c.TLSCAFile)
	if err != nil {
		return fmt.Errorf("failed to read CA file %s: %w", c.TLSCAFile, err)
	}
	if ok := rootCertPool.AppendCertsFromPEM(pem); !ok {
		return fmt.Errorf("failed to append CA certificate from %s", c.TLSCAFile)
	}
	tlsConfig := &tls.Config{
		RootCAs: rootCertPool,
	}
	if err := mysql.RegisterTLSConfig("custom", tlsConfig); err != nil {
		return fmt.Errorf("failed to register TLS config: %w", err)
	}
	c.TLS = "custom"
	return nil
}

func (d *MySQLDialect) QuoteIdentifier(name string) string {
	return fmt.Sprintf("`%s`", strings.ReplaceAll(name, "`", "``"))
}

// EscapeStringLiteral escapes backslashes and single quotes for MySQL string
// literals.
func (d *MySQLDialect) EscapeStringLiteral(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, `\`, `\\`), "'", "''")
}

func (d *MySQLDialect) CallProcedure(proc DoltProcedure, args ...string) string {
	quotedArgs := make([]string, len(args))
	for i, arg := range args {
		quotedArgs[i] = fmt.Sprintf("'%s'", d.EscapeStringLiteral(arg))
	}
	return fmt.Sprintf("CALL %s(%s);", string(proc), strings.Join(quotedArgs, ", "))
}

func (d *MySQLDialect) UseDatabase(database string) string {
	return fmt.Sprintf("USE %s;", d.QuoteIdentifier(database))
}

func (d *MySQLDialect) UseDatabaseOnBranch(database, branch string) string {
	if database == "" || branch == "" {
		return ""
	}
	return fmt.Sprintf("USE %s;", d.QuoteIdentifier(database+"/"+branch))
}

// IsCheckoutPermissionDenied reports whether err is a MySQL/Dolt privilege
// error denying execution of DOLT_CHECKOUT (error 1142 or 1370).
func (d *MySQLDialect) IsCheckoutPermissionDenied(err error) bool {
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1142 || mysqlErr.Number == 1370
	}
	return false
}

func (d *MySQLDialect) ShowTablesQuery() string {
	return "SHOW TABLES;"
}

func (d *MySQLDialect) ShowCreateTableQuery(table string) string {
	return fmt.Sprintf("SHOW CREATE TABLE %s;", d.QuoteIdentifier(table))
}

func (d *MySQLDialect) DescribeTableQuery(table string) string {
	return fmt.Sprintf("DESCRIBE %s;", d.QuoteIdentifier(table))
}

func (d *MySQLDialect) HashOfFunction(ref string) string {
	return fmt.Sprintf("HASHOF('%s')", d.EscapeStringLiteral(ref))
}

func (d *MySQLDialect) ListTableDiffChangesQuery(table, fromExpr, toExpr string) string {
	diffTable := d.QuoteIdentifier("dolt_diff_" + table)
	return fmt.Sprintf("SELECT * FROM %s WHERE from_commit = %s AND to_commit = %s;", diffTable, fromExpr, toExpr)
}

// SQL validation using the Vitess MySQL parser.

func (d *MySQLDialect) parseSQLQuery(query string) (sqlparser.Statement, error) {
	sqlCtx := gosql.NewEmptyContext()
	sqlMode := gosql.LoadSqlMode(sqlCtx)
	return sqlparser.ParseWithOptions(sqlCtx, query, sqlMode.ParserOptions())
}

func (d *MySQLDialect) isReadOnlyStatement(stmt sqlparser.Statement) bool {
	switch s := stmt.(type) {
	case sqlparser.SelectStatement:
		unsafe := false
		_ = sqlparser.Walk(func(node sqlparser.SQLNode) (bool, error) {
			switch n := node.(type) {
			case *sqlparser.Into:
				if n != nil {
					unsafe = true
					return false, nil
				}
			case *sqlparser.SetOp:
				// SetOp.walkSubtree does not visit node.Into, so inspect it directly.
				if n != nil && n.Into != nil {
					unsafe = true
					return false, nil
				}
			case *sqlparser.FuncExpr:
				if n != nil && IsMutatingDoltFunction(n.Name.Lowered()) {
					unsafe = true
					return false, nil
				}
			}
			return true, nil
		}, s)
		return !unsafe
	case *sqlparser.Show, *sqlparser.OtherRead:
		return true
	case *sqlparser.Explain:
		if s.Analyze || s.Statement == nil {
			return false
		}
		return d.isReadOnlyStatement(s.Statement)
	default:
		return false
	}
}

func (d *MySQLDialect) ValidateReadQuery(query string) error {
	stmt, err := d.parseSQLQuery(query)
	if err != nil {
		return err
	}
	if d.isReadOnlyStatement(stmt) {
		return nil
	}
	return ErrInvalidSQLReadQuery
}

func (d *MySQLDialect) ValidateWriteQuery(query string) error {
	stmt, err := d.parseSQLQuery(query)
	if err != nil {
		return err
	}
	if d.isReadOnlyStatement(stmt) {
		return ErrInvalidSQLWriteQuery
	}
	return nil
}

func (d *MySQLDialect) ValidateCreateTableQuery(query string) error {
	stmt, err := d.parseSQLQuery(query)
	if err != nil {
		return err
	}
	switch stmt.(type) {
	case *sqlparser.DDL:
		return nil
	}
	return ErrInvalidCreateTableSQLQuery
}

func (d *MySQLDialect) ValidateAlterTableQuery(query string) error {
	stmt, err := d.parseSQLQuery(query)
	if err != nil {
		return err
	}
	switch stmt.(type) {
	case *sqlparser.AlterTable:
		return nil
	}
	return ErrInvalidAlterTableSQLQuery
}
