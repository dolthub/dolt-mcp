//go:build !doltlite

package doltlite

import (
	"errors"
	"testing"

	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
)

func TestPrepareDatabaseReportsMissingDoltLiteBuild(t *testing.T) {
	config := db.Config{DialectType: db.DialectDoltLite, Path: ":memory:"}
	err := db.PrepareDatabase(&config)
	if !errors.Is(err, ErrNotSupported) {
		t.Fatalf("expected ErrNotSupported, got %v", err)
	}
}
