package pkg

import (
	"os/exec"
	"strings"
	"testing"
)

// TestEmbeddingPackagesExcludeOptionalDialects guards the packages that the
// dolt binary imports to embed the MCP server. They must not depend on the
// Doltgres or DoltLite drivers and parsers, which are only linked in by
// importing the db/postgres and db/doltlite packages. The doltlite build tag
// is set so that tag-gated imports are caught too, since `go mod tidy` in a
// dependent module considers every build tag.
func TestEmbeddingPackagesExcludeOptionalDialects(t *testing.T) {
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go toolchain not on PATH")
	}

	out, err := exec.Command(goBin, "list", "-deps", "-tags", "doltlite libsqlite3",
		"github.com/dolthub/dolt-mcp/mcp/pkg",
		"github.com/dolthub/dolt-mcp/mcp/pkg/db",
		"github.com/dolthub/dolt-mcp/mcp/pkg/toolsets",
	).CombinedOutput()
	if err != nil {
		t.Fatalf("go list failed: %v\n%s", err, out)
	}

	forbidden := []string{
		"github.com/dolthub/dolt-mcp/mcp/pkg/db/postgres",
		"github.com/dolthub/dolt-mcp/mcp/pkg/db/doltlite",
		"github.com/jackc/pgx",
		"github.com/pganalyze/pg_query_go",
		"github.com/wasilibs/go-pgquery",
		"github.com/tetratelabs/wazero",
		"github.com/mattn/go-sqlite3",
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, prefix := range forbidden {
			if dep == prefix || strings.HasPrefix(dep, prefix+"/") {
				t.Errorf("embedding packages depend on %s", dep)
			}
		}
	}
}
