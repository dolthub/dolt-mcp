package doltlite

import (
	"errors"
	"testing"
	"time"

	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
)

func TestDoltLiteConfigValidation(t *testing.T) {
	config := db.Config{DialectType: db.DialectDoltLite}
	if err := config.Validate(); !errors.Is(err, db.ErrNoDatabaseFileDefined) {
		t.Fatalf("expected ErrNoDatabaseFileDefined, got %v", err)
	}

	config.Path = "/tmp/test.db"
	if err := config.Validate(); err != nil {
		t.Fatalf("expected valid DoltLite config, got %v", err)
	}

	config = db.Config{DialectType: db.DialectDoltLite, DSN: ":memory:"}
	if err := config.Validate(); err != nil {
		t.Fatalf("expected raw DSN to bypass path validation, got %v", err)
	}

	config.BusyTimeout = -time.Millisecond
	if err := config.Validate(); !errors.Is(err, ErrInvalidBusyTimeout) {
		t.Fatalf("expected ErrInvalidBusyTimeout, got %v", err)
	}

	config.BusyTimeout = time.Microsecond
	if err := config.Validate(); !errors.Is(err, ErrInvalidBusyTimeout) {
		t.Fatalf("expected ErrInvalidBusyTimeout, got %v", err)
	}
}
