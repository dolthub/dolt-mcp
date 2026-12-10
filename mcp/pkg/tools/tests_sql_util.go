package tools

import (
	"strings"

	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
)

func singleQuoteEscape(s string) string {
	if s == "" {
		return s
	}
	return strings.ReplaceAll(s, "'", "''")
}

// escapeSQLStringLiteral escapes s for use inside a single-quoted SQL string
// literal for the given dialect, also escaping backslashes for MySQL.
func escapeSQLStringLiteral(dialect db.Dialect, s string) string {
	if _, isMySQL := dialect.(*db.MySQLDialect); isMySQL {
		s = strings.ReplaceAll(s, `\`, `\\`)
	}
	return strings.ReplaceAll(s, "'", "''")
}
