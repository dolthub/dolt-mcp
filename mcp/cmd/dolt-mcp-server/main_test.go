package main

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
	"github.com/dolthub/dolt-mcp/mcp/pkg/toolsets"
)

func TestGetTLSConfigWithValidCertAndKey(t *testing.T) {
	certFile := "testdata/server.crt"
	keyFile := "testdata/server.key"

	tlsConfig, err := getTLSConfig(certFile, keyFile, "")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if tlsConfig == nil {
		t.Fatal("expected tlsConfig, got nil")
	}

	if len(tlsConfig.Certificates) != 1 {
		t.Fatalf("expected 1 certificate, got %d", len(tlsConfig.Certificates))
	}
}

func TestGetTLSConfigWithMissingCertOrKey(t *testing.T) {
	_, err := getTLSConfig("", "testdata/server.key", "")
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	_, err = getTLSConfig("testdata/server.crt", "", "")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestGetTLSConfigWithInvalidCertOrKey(t *testing.T) {
	_, err := getTLSConfig("invalid.crt", "invalid.key", "")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestGetTLSConfigWithValidCA(t *testing.T) {
	certFile := "testdata/server.crt"
	keyFile := "testdata/server.key"
	caFile := "testdata/ca.crt"

	tlsConfig, err := getTLSConfig(certFile, keyFile, caFile)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if tlsConfig.ClientCAs == nil {
		t.Fatal("expected ClientCAs, got nil")
	}
}

func TestParseClaimsMapWithValidInput(t *testing.T) {
	input := "key1=value1,key2=value2"
	expected := map[string]string{"key1": "value1", "key2": "value2"}

	result, err := parseClaimsMap(&input)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if len(result) != len(expected) {
		t.Fatalf("expected %d claims, got %d", len(expected), len(result))
	}

	for k, v := range expected {
		if result[k] != v {
			t.Fatalf("expected %s=%s, got %s=%s", k, v, k, result[k])
		}
	}
}

func TestParseClaimsMapWithInvalidInput(t *testing.T) {
	input := "key1=value1,key2"

	_, err := parseClaimsMap(&input)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestParseClaimsMapWithEmptyInput(t *testing.T) {
	input := ""

	result, err := parseClaimsMap(&input)
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}

	if result != nil {
		t.Fatalf("expected nil, got %v", result)
	}
}

func TestValidateArgsWithValidArgs(t *testing.T) {
	serveHTTP = boolPtr(true)
	mcpPort = intPtr(8080)

	err := validateArgs(db.DialectMySQL, "localhost", "user", 3306, "")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestValidateArgsWithMissingHost(t *testing.T) {
	serveHTTP = boolPtr(true)
	mcpPort = intPtr(8080)

	err := validateArgs(db.DialectMySQL, "", "user", 3306, "")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestValidateArgsWithMissingUser(t *testing.T) {
	serveHTTP = boolPtr(true)
	mcpPort = intPtr(8080)

	err := validateArgs(db.DialectMySQL, "localhost", "", 3306, "")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestValidateArgsWithMissingPort(t *testing.T) {
	serveHTTP = boolPtr(true)
	mcpPort = intPtr(8080)

	err := validateArgs(db.DialectMySQL, "localhost", "user", 0, "")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestValidateArgsWithMissingMCPPort(t *testing.T) {
	serveHTTP = boolPtr(true)
	mcpPort = intPtr(0)

	err := validateArgs(db.DialectMySQL, "localhost", "user", 3306, "")
	if err == nil {
		t.Fatal("expected error, got nil")
	}
}

func TestValidateArgsDoltLiteRequiresDBFile(t *testing.T) {
	serveHTTP = boolPtr(true)
	mcpPort = intPtr(8080)

	err := validateArgs(db.DialectDoltLite, "", "", 0, "")
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	err = validateArgs(db.DialectDoltLite, "", "", 0, "/tmp/test.db")
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
}

func TestResolveDialectDoltLite(t *testing.T) {
	oldDolt, oldDoltgres, oldDoltLite := *useDolt, *doltgres, *doltlite
	t.Cleanup(func() {
		*useDolt, *doltgres, *doltlite = oldDolt, oldDoltgres, oldDoltLite
	})

	*useDolt, *doltgres, *doltlite = false, false, true
	dialectType, err := resolveDialect(map[string]bool{doltliteFlag: true})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if dialectType != db.DialectDoltLite {
		t.Fatalf("expected DoltLite dialect, got %s", dialectType)
	}

	_, err = resolveDialect(map[string]bool{doltFlag: true, doltliteFlag: true})
	if err == nil {
		t.Fatal("expected mutually exclusive dialect error")
	}
}

func envLookup(m map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestResolveToolFilterConfigDefaults(t *testing.T) {
	oldReadOnly, oldTools := *readOnly, *allowedTools
	t.Cleanup(func() {
		*readOnly, *allowedTools = oldReadOnly, oldTools
	})

	*readOnly = false
	*allowedTools = ""

	cfg, err := resolveToolFilterConfig(map[string]bool{}, envLookup(nil))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if cfg.ReadOnly || cfg.HasAllowedTools || cfg.AllowedTools != nil {
		t.Fatalf("expected empty default config, got %+v", cfg)
	}
}

func TestResolveToolFilterConfigReadOnly(t *testing.T) {
	oldReadOnly, oldTools := *readOnly, *allowedTools
	t.Cleanup(func() {
		*readOnly, *allowedTools = oldReadOnly, oldTools
	})

	// CLI flag enables read-only mode.
	*readOnly = true
	*allowedTools = ""
	cfg, err := resolveToolFilterConfig(map[string]bool{readOnlyFlag: true}, envLookup(nil))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !cfg.ReadOnly {
		t.Fatal("expected ReadOnly=true")
	}

	// Environment variable enables read-only mode when flag is not set.
	*readOnly = false
	cfg, err = resolveToolFilterConfig(map[string]bool{}, envLookup(map[string]string{envMCPReadOnly: "true"}))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !cfg.ReadOnly {
		t.Fatal("expected ReadOnly=true from env")
	}

	// Explicit --read-only=false overrides MCP_READ_ONLY=true.
	*readOnly = false
	cfg, err = resolveToolFilterConfig(map[string]bool{readOnlyFlag: true}, envLookup(map[string]string{envMCPReadOnly: "true"}))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if cfg.ReadOnly {
		t.Fatal("expected CLI flag to override env var")
	}

	// Invalid MCP_READ_ONLY values fail closed.
	for _, invalid := range []string{"", "yes", "1", "invalid"} {
		_, err = resolveToolFilterConfig(map[string]bool{}, envLookup(map[string]string{envMCPReadOnly: invalid}))
		if err == nil {
			t.Fatalf("expected error for MCP_READ_ONLY=%q", invalid)
		}
	}
}

func TestResolveToolFilterConfigToolsAllowlist(t *testing.T) {
	oldReadOnly, oldTools := *readOnly, *allowedTools
	t.Cleanup(func() {
		*readOnly, *allowedTools = oldReadOnly, oldTools
	})

	*readOnly = false

	// CLI flag sets allowlist.
	*allowedTools = "query, list_databases"
	cfg, err := resolveToolFilterConfig(map[string]bool{toolsFlag: true}, envLookup(nil))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !cfg.HasAllowedTools || !reflect.DeepEqual(cfg.AllowedTools, []string{"query", "list_databases"}) {
		t.Fatalf("unexpected allowlist config: %+v", cfg)
	}

	// Env var sets allowlist when flag is unset.
	*allowedTools = ""
	cfg, err = resolveToolFilterConfig(map[string]bool{}, envLookup(map[string]string{envMCPTools: "query,show_tables"}))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !cfg.HasAllowedTools || !reflect.DeepEqual(cfg.AllowedTools, []string{"query", "show_tables"}) {
		t.Fatalf("unexpected allowlist config from env: %+v", cfg)
	}

	// CLI flag overrides env var.
	*allowedTools = "query"
	cfg, err = resolveToolFilterConfig(map[string]bool{toolsFlag: true}, envLookup(map[string]string{envMCPTools: "show_tables"}))
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !reflect.DeepEqual(cfg.AllowedTools, []string{"query"}) {
		t.Fatalf("expected CLI flag to override env var, got %v", cfg.AllowedTools)
	}

	// Empty --tools or empty MCP_TOOLS fails closed.
	*allowedTools = ""
	_, err = resolveToolFilterConfig(map[string]bool{toolsFlag: true}, envLookup(nil))
	if err == nil {
		t.Fatal("expected error for empty --tools")
	}

	_, err = resolveToolFilterConfig(map[string]bool{}, envLookup(map[string]string{envMCPTools: ""}))
	if err == nil {
		t.Fatal("expected error for empty MCP_TOOLS")
	}

	_, err = resolveToolFilterConfig(map[string]bool{}, envLookup(map[string]string{envMCPTools: " , "}))
	if err == nil {
		t.Fatal("expected error for whitespace-only MCP_TOOLS")
	}
}

func TestResolveToolFilterConfigEndToEndValidation(t *testing.T) {
	oldReadOnly, oldTools := *readOnly, *allowedTools
	t.Cleanup(func() {
		*readOnly, *allowedTools = oldReadOnly, oldTools
	})

	// Contradictory --read-only and mutating tool in MCP_TOOLS fails closed.
	*readOnly = true
	*allowedTools = ""
	cfg, err := resolveToolFilterConfig(
		map[string]bool{readOnlyFlag: true},
		envLookup(map[string]string{envMCPTools: "query,exec"}),
	)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	dialect, err := db.NewDialect(db.DialectMySQL)
	if err != nil {
		t.Fatalf("unexpected dialect error: %v", err)
	}
	_, err = toolsets.NewPrimitiveToolSetV1(dialect, cfg)
	if err == nil || !strings.Contains(err.Error(), "exec") {
		t.Fatalf("expected read-only conflict error naming exec, got %v", err)
	}

	// Dialect-unsupported tool in --tools fails closed for DoltLite.
	*readOnly = false
	*allowedTools = "list_databases"
	cfg, err = resolveToolFilterConfig(map[string]bool{toolsFlag: true}, envLookup(nil))
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	liteDialect, err := db.NewDialect(db.DialectDoltLite)
	if err != nil {
		t.Fatalf("unexpected dialect error: %v", err)
	}
	_, err = toolsets.NewPrimitiveToolSetV1(liteDialect, cfg)
	if err == nil || !strings.Contains(err.Error(), "list_databases") {
		t.Fatalf("expected unsupported dialect tool error, got %v", err)
	}
}

func intPtr(i int) *int {
	return &i
}

func boolPtr(b bool) *bool {
	return &b
}
