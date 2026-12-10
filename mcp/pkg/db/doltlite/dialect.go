// Package doltlite provides the embedded DoltLite (SQLite-compatible) dialect.
// Importing it registers db.DialectDoltLite with the db package. Opening a
// database additionally requires building with -tags "doltlite libsqlite3"
// and linking against libdoltlite; without the tag, the dialect's SQL
// generation and validation still work, but OpenDatabase returns
// ErrNotSupported.
package doltlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
)

const driverName = "doltlite"

// DefaultBusyTimeout is the default time DoltLite waits for a conflicting lock.
const DefaultBusyTimeout = 5 * time.Second

const maxBusyTimeout = time.Duration(1<<31-1) * time.Millisecond

var ErrInvalidBusyTimeout = errors.New("DoltLite busy timeout must be between 0 and 2147483647 milliseconds")

func init() {
	db.RegisterDialect(db.DialectDoltLite, func() db.Dialect { return NewDialect() })
}

// Dialect implements db.EmbeddedDialect for embedded DoltLite databases.
type Dialect struct {
	unsupportedTools map[string]bool
}

var (
	_ db.EmbeddedDialect = &Dialect{}
	_ db.ConfigValidator = &Dialect{}
)

func NewDialect() *Dialect {
	return &Dialect{
		unsupportedTools: map[string]bool{
			"list_databases":   true,
			"create_database":  true,
			"drop_database":    true,
			"clone_database":   true,
			"show_processlist": true,
			"kill_process":     true,
		},
	}
}

func (d *Dialect) SupportsTool(toolName string) bool {
	return !d.unsupportedTools[toolName]
}

func (d *Dialect) DriverName() string {
	return driverName
}

func (d *Dialect) FormatDSN(c db.Config) string {
	if c.DSN != "" {
		return c.DSN
	}
	return c.Path
}

func (d *Dialect) ConfigureTLS(_ *db.Config) error {
	return nil
}

// ValidateConfig requires a database file (or raw DSN) instead of a server
// address, and checks the busy timeout fits SQLite's millisecond int.
func (d *Dialect) ValidateConfig(c db.Config) error {
	if c.BusyTimeout < 0 || (c.BusyTimeout > 0 && c.BusyTimeout < time.Millisecond) || c.BusyTimeout > maxBusyTimeout {
		return ErrInvalidBusyTimeout
	}
	if c.DSN == "" && c.Path == "" {
		return db.ErrNoDatabaseFileDefined
	}
	return nil
}

// OpenDatabase opens the DoltLite database file and verifies that the linked
// SQLite library is DoltLite.
func (d *Dialect) OpenDatabase(c db.Config) (*sql.DB, error) {
	dsn := d.FormatDSN(c)

	if err := registerDriver(); err != nil {
		return nil, err
	}

	sqlDB, err := sql.Open(driverName, dsn)
	if err != nil {
		return nil, err
	}
	sqlDB.SetMaxIdleConns(0)

	if err := sqlDB.Ping(); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("failed to open DoltLite database %s (the file may have been written by an incompatible DoltLite version): %w", dsn, err)
	}

	var engine string
	if err := sqlDB.QueryRow("SELECT doltlite_engine();").Scan(&engine); err != nil {
		sqlDB.Close()
		return nil, fmt.Errorf("failed to verify DoltLite engine (is the binary linked against libdoltlite?): %w", err)
	}
	if engine != "prolly" {
		sqlDB.Close()
		return nil, fmt.Errorf("unexpected DoltLite storage engine %q, expected \"prolly\"", engine)
	}

	return sqlDB, nil
}

// PrepareConn applies the busy timeout and commit author to a pinned
// connection.
func (d *Dialect) PrepareConn(ctx context.Context, conn *sql.Conn, c db.Config) error {
	if _, err := conn.ExecContext(ctx, fmt.Sprintf("PRAGMA busy_timeout = %d;", c.BusyTimeout.Milliseconds())); err != nil {
		return err
	}
	if c.CommitName != "" {
		if _, err := conn.ExecContext(ctx, "SELECT dolt_config('user.name', ?);", c.CommitName); err != nil {
			return fmt.Errorf("failed to configure DoltLite commit author name: %w", err)
		}
	}
	if c.CommitEmail != "" {
		if _, err := conn.ExecContext(ctx, "SELECT dolt_config('user.email', ?);", c.CommitEmail); err != nil {
			return fmt.Errorf("failed to configure DoltLite commit author email: %w", err)
		}
	}
	return nil
}

func (d *Dialect) QuoteIdentifier(name string) string {
	return fmt.Sprintf(`"%s"`, strings.ReplaceAll(name, `"`, `""`))
}

func (d *Dialect) CallProcedure(proc db.DoltProcedure, args ...string) string {
	fnName := strings.ToLower(string(proc))
	quotedArgs := make([]string, len(args))
	for i, arg := range args {
		quotedArgs[i] = fmt.Sprintf("'%s'", db.EscapeStringLiteral(arg))
	}

	if proc == db.DoltCheckout && len(args) == 1 {
		return fmt.Sprintf(
			"SELECT CASE WHEN active_branch() = %s THEN 0 ELSE dolt_checkout(%s) END;",
			quotedArgs[0], quotedArgs[0],
		)
	}

	if proc == db.DoltReset && len(args) == 1 && args[0] == "." {
		return "SELECT dolt_reset();"
	}

	if proc == db.DoltBranch && len(args) == 2 && args[0] == "-f" {
		return fmt.Sprintf(
			"SELECT CASE WHEN active_branch() = %s THEN 0 ELSE dolt_branch(%s, %s) END;",
			quotedArgs[1], quotedArgs[0], quotedArgs[1],
		)
	}

	if proc == db.DoltPush && len(args) == 3 && args[0] == "--force" {
		return fmt.Sprintf("SELECT dolt_push(%s, %s, %s);", quotedArgs[1], quotedArgs[2], quotedArgs[0])
	}

	return fmt.Sprintf("SELECT %s(%s);", fnName, strings.Join(quotedArgs, ", "))
}

func (d *Dialect) UseDatabase(_ string) string {
	return ""
}

func (d *Dialect) ShowTablesQuery() string {
	return "SELECT name FROM sqlite_schema WHERE type = 'table' AND name NOT LIKE 'sqlite_%' ORDER BY name;"
}

func (d *Dialect) ShowCreateTableQuery(table string) string {
	return fmt.Sprintf(
		"SELECT name AS \"Table\", sql AS \"Create Table\" FROM sqlite_schema WHERE type = 'table' AND name = '%s';",
		db.EscapeStringLiteral(table),
	)
}

func (d *Dialect) DescribeTableQuery(table string) string {
	return fmt.Sprintf(
		"SELECT name AS \"Field\", type AS \"Type\", CASE WHEN \"notnull\" = 0 THEN 'YES' ELSE 'NO' END AS \"Null\", CASE WHEN pk > 0 THEN 'PRI' ELSE '' END AS \"Key\", dflt_value AS \"Default\" FROM pragma_table_info('%s');",
		db.EscapeStringLiteral(table),
	)
}

func (d *Dialect) HashOfFunction(ref string) string {
	return fmt.Sprintf("dolt_hashof('%s')", db.EscapeStringLiteral(ref))
}

func (d *Dialect) ListTableDiffChangesQuery(table, fromExpr, toExpr string) string {
	diffTable := d.QuoteIdentifier("dolt_diff_" + table)
	return fmt.Sprintf("SELECT * FROM %s(%s, %s);", diffTable, fromExpr, toExpr)
}

func liteLeadingKeyword(query string) string {
	s := query
	for {
		s = strings.TrimLeft(s, " \t\r\n;")
		switch {
		case strings.HasPrefix(s, "--"):
			idx := strings.Index(s, "\n")
			if idx < 0 {
				return ""
			}
			s = s[idx+1:]
		case strings.HasPrefix(s, "/*"):
			idx := strings.Index(s, "*/")
			if idx < 0 {
				return ""
			}
			s = s[idx+2:]
		default:
			end := strings.IndexFunc(s, func(r rune) bool {
				return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || r == '_')
			})
			if end < 0 {
				end = len(s)
			}
			return strings.ToUpper(s[:end])
		}
	}
}

func liteSecondKeyword(query string) string {
	first := liteLeadingKeyword(query)
	if first == "" {
		return ""
	}
	s := strings.TrimLeft(query, " \t\r\n;")
	idx := strings.Index(strings.ToUpper(s), first)
	if idx < 0 {
		return ""
	}
	return liteLeadingKeyword(s[idx+len(first):])
}

type liteTokenKind int

const (
	liteTokWord liteTokenKind = iota
	liteTokLParen
	liteTokRParen
	liteTokComma
	liteTokSemi
	liteTokOther
)

type liteToken struct {
	kind   liteTokenKind
	text   string
	quoted bool
}

func isLiteIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
}

func isLiteIdentPart(c byte) bool {
	return isLiteIdentStart(c) || (c >= '0' && c <= '9')
}

func liteScanTokens(query string) []liteToken {
	var tokens []liteToken
	n := len(query)
	for i := 0; i < n; {
		c := query[i]
		next := byte(0)
		if i+1 < n {
			next = query[i+1]
		}
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == '\f' || c == '\v':
			i++
		case c == '-' && next == '-':
			i += 2
			for i < n && query[i] != '\n' && query[i] != '\r' {
				i++
			}
		case c == '/' && next == '*':
			i += 2
			for i+1 < n && !(query[i] == '*' && query[i+1] == '/') {
				i++
			}
			if i+1 < n {
				i += 2
			} else {
				i = n
			}
		case c == '\'':
			i++
			for i < n {
				if query[i] == '\'' {
					if i+1 < n && query[i+1] == '\'' {
						i += 2
						continue
					}
					i++
					break
				}
				i++
			}
			tokens = append(tokens, liteToken{kind: liteTokOther})
		case c == '"' || c == '`':
			quote := c
			i++
			var b strings.Builder
			for i < n {
				if query[i] == quote {
					if i+1 < n && query[i+1] == quote {
						b.WriteByte(quote)
						i += 2
						continue
					}
					i++
					break
				}
				b.WriteByte(query[i])
				i++
			}
			tokens = append(tokens, liteToken{kind: liteTokWord, text: b.String(), quoted: true})
		case c == '[':
			i++
			start := i
			for i < n && query[i] != ']' {
				i++
			}
			text := query[start:i]
			if i < n {
				i++
			}
			tokens = append(tokens, liteToken{kind: liteTokWord, text: text, quoted: true})
		case isLiteIdentStart(c):
			start := i
			i++
			for i < n && isLiteIdentPart(query[i]) {
				i++
			}
			tokens = append(tokens, liteToken{kind: liteTokWord, text: query[start:i]})
		case c == '(':
			tokens = append(tokens, liteToken{kind: liteTokLParen, text: "("})
			i++
		case c == ')':
			tokens = append(tokens, liteToken{kind: liteTokRParen, text: ")"})
			i++
		case c == ',':
			tokens = append(tokens, liteToken{kind: liteTokComma, text: ","})
			i++
		case c == ';':
			tokens = append(tokens, liteToken{kind: liteTokSemi, text: ";"})
			i++
		default:
			tokens = append(tokens, liteToken{kind: liteTokOther})
			i++
		}
	}
	return tokens
}

func liteSingleStatementTokens(tokens []liteToken) ([]liteToken, bool) {
	// Trim leading and trailing semicolons; reject any interior semicolon.
	start := 0
	for start < len(tokens) && tokens[start].kind == liteTokSemi {
		start++
	}
	end := len(tokens)
	for end > start && tokens[end-1].kind == liteTokSemi {
		end--
	}
	stmt := tokens[start:end]
	for _, tok := range stmt {
		if tok.kind == liteTokSemi {
			return nil, false
		}
	}
	return stmt, true
}

func liteIsKeyword(tok liteToken, kw string) bool {
	return tok.kind == liteTokWord && !tok.quoted && strings.EqualFold(tok.text, kw)
}

func liteHasMutatingDoltFunction(tokens []liteToken) bool {
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i].kind == liteTokWord && tokens[i+1].kind == liteTokLParen {
			if db.IsMutatingDoltFunction(tokens[i].text) {
				return true
			}
		}
	}
	return false
}

func liteIsReadOnlyTokens(tokens []liteToken) bool {
	if len(tokens) == 0 {
		return false
	}
	if liteIsKeyword(tokens[0], "SELECT") || liteIsKeyword(tokens[0], "VALUES") {
		return true
	}
	if liteIsKeyword(tokens[0], "EXPLAIN") {
		idx := 1
		if idx+1 < len(tokens) && liteIsKeyword(tokens[idx], "QUERY") && liteIsKeyword(tokens[idx+1], "PLAN") {
			idx += 2
		}
		return liteIsReadOnlyTokens(tokens[idx:])
	}
	if liteIsKeyword(tokens[0], "WITH") {
		idx := 1
		if idx < len(tokens) && liteIsKeyword(tokens[idx], "RECURSIVE") {
			idx++
		}
		for {
			// CTE name.
			if idx >= len(tokens) || tokens[idx].kind != liteTokWord {
				return false
			}
			idx++
			// Optional column list.
			if idx < len(tokens) && tokens[idx].kind == liteTokLParen {
				depth := 0
				for idx < len(tokens) {
					if tokens[idx].kind == liteTokLParen {
						depth++
					} else if tokens[idx].kind == liteTokRParen {
						depth--
						if depth == 0 {
							idx++
							break
						}
					}
					idx++
				}
			}
			if idx >= len(tokens) || !liteIsKeyword(tokens[idx], "AS") {
				return false
			}
			idx++
			if idx < len(tokens) && liteIsKeyword(tokens[idx], "NOT") {
				idx++
			}
			if idx < len(tokens) && liteIsKeyword(tokens[idx], "MATERIALIZED") {
				idx++
			}
			if idx >= len(tokens) || tokens[idx].kind != liteTokLParen {
				return false
			}
			depth := 0
			for idx < len(tokens) {
				if tokens[idx].kind == liteTokLParen {
					depth++
				} else if tokens[idx].kind == liteTokRParen {
					depth--
					if depth == 0 {
						idx++
						break
					}
				}
				idx++
			}
			if depth != 0 {
				return false
			}
			if idx < len(tokens) && tokens[idx].kind == liteTokComma {
				idx++
				continue
			}
			return idx < len(tokens) && (liteIsKeyword(tokens[idx], "SELECT") || liteIsKeyword(tokens[idx], "VALUES"))
		}
	}
	return false
}

func (d *Dialect) ValidateReadQuery(query string) error {
	stmt, single := liteSingleStatementTokens(liteScanTokens(query))
	if !single || !liteIsReadOnlyTokens(stmt) {
		return db.ErrInvalidSQLReadQuery
	}
	if liteHasMutatingDoltFunction(stmt) {
		return db.ErrInvalidSQLReadQuery
	}
	return nil
}

func (d *Dialect) ValidateWriteQuery(query string) error {
	tokens := liteScanTokens(query)
	stmt, single := liteSingleStatementTokens(tokens)
	if len(tokens) == 0 || (single && len(stmt) == 0) {
		return db.ErrInvalidSQLWriteQuery
	}
	if single && liteIsReadOnlyTokens(stmt) {
		if liteHasMutatingDoltFunction(stmt) {
			return nil
		}
		return db.ErrInvalidSQLWriteQuery
	}
	return nil
}

func (d *Dialect) ValidateCreateTableQuery(query string) error {
	if liteLeadingKeyword(query) == "CREATE" && liteSecondKeyword(query) == "TABLE" {
		return nil
	}
	return db.ErrInvalidCreateTableSQLQuery
}

func (d *Dialect) ValidateAlterTableQuery(query string) error {
	if liteLeadingKeyword(query) == "ALTER" && liteSecondKeyword(query) == "TABLE" {
		return nil
	}
	return db.ErrInvalidAlterTableSQLQuery
}
