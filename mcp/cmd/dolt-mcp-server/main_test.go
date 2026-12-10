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

func TestResolveToolFilterConfig(t *testing.T) {
	oldReadOnly, oldTools := *readOnly, *allowedTools
	t.Cleanup(func() {
		*readOnly, *allowedTools = oldReadOnly, oldTools
	})

	cases := []struct {
		name        string
		set         map[string]bool
		flagRO      bool
		flagTools   string
		env         map[string]string
		wantRO      bool
		wantTools   []string
		wantHasList bool
		wantErr     bool
	}{
		{name: "defaults"},
		{name: "flag read-only", set: map[string]bool{readOnlyFlag: true}, flagRO: true, wantRO: true},
		{name: "env read-only", env: map[string]string{envMCPReadOnly: "true"}, wantRO: true},
		{name: "flag overrides env read-only", set: map[string]bool{readOnlyFlag: true}, flagRO: false, env: map[string]string{envMCPReadOnly: "true"}, wantRO: false},
		{name: "invalid env read-only", env: map[string]string{envMCPReadOnly: "yes"}, wantErr: true},
		{name: "empty env read-only", env: map[string]string{envMCPReadOnly: ""}, wantErr: true},
		{name: "flag tools", set: map[string]bool{toolsFlag: true}, flagTools: "query, list_databases", wantTools: []string{"query", "list_databases"}, wantHasList: true},
		{name: "env tools", env: map[string]string{envMCPTools: "query,show_tables"}, wantTools: []string{"query", "show_tables"}, wantHasList: true},
		{name: "flag overrides env tools", set: map[string]bool{toolsFlag: true}, flagTools: "query", env: map[string]string{envMCPTools: "show_tables"}, wantTools: []string{"query"}, wantHasList: true},
		{name: "empty flag tools", set: map[string]bool{toolsFlag: true}, flagTools: "", wantErr: true},
		{name: "empty env tools", env: map[string]string{envMCPTools: ""}, wantErr: true},
		{name: "whitespace env tools", env: map[string]string{envMCPTools: " , "}, wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			*readOnly = tc.flagRO
			*allowedTools = tc.flagTools
			cfg, err := resolveToolFilterConfig(tc.set, func(k string) (string, bool) {
				v, ok := tc.env[k]
				return v, ok
			})
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil (cfg=%+v)", cfg)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if cfg.ReadOnly != tc.wantRO || cfg.HasAllowedTools != tc.wantHasList || !reflect.DeepEqual(cfg.AllowedTools, tc.wantTools) {
				t.Fatalf("got %+v, want ReadOnly=%v HasAllowedTools=%v AllowedTools=%v", cfg, tc.wantRO, tc.wantHasList, tc.wantTools)
			}
		})
	}

	// Verify startup validation rejects contradictory or dialect-unsupported tool configs.
	mysql, err := db.NewDialect(db.DialectMySQL)
	if err != nil {
		t.Fatalf("unexpected dialect error: %v", err)
	}
	_, err = toolsets.NewPrimitiveToolSetV1(mysql, toolsets.ToolFilterConfig{ReadOnly: true, AllowedTools: []string{"query", "exec"}, HasAllowedTools: true})
	if err == nil || !strings.Contains(err.Error(), "exec") {
		t.Fatalf("expected read-only conflict error, got %v", err)
	}

	lite, err := db.NewDialect(db.DialectDoltLite)
	if err != nil {
		t.Fatalf("unexpected dialect error: %v", err)
	}
	_, err = toolsets.NewPrimitiveToolSetV1(lite, toolsets.ToolFilterConfig{AllowedTools: []string{"list_databases"}, HasAllowedTools: true})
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
