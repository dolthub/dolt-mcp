package toolsets

import (
	"context"
	"encoding/json"
	"sort"
	"testing"

	"github.com/dolthub/dolt-mcp/mcp/pkg"
	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
	"github.com/stretchr/testify/require"
)

type stubServer struct {
	mcpServer *server.MCPServer
	config    db.Config
	dialect   db.Dialect
}

func (s *stubServer) MCP() *server.MCPServer {
	return s.mcpServer
}

func (s *stubServer) DBConfig() db.Config {
	return s.config
}

func (s *stubServer) Dialect() db.Dialect {
	return s.dialect
}

type restrictedDialect struct {
	*db.MySQLDialect
	unsupported map[string]bool
}

func (d *restrictedDialect) SupportsTool(name string) bool {
	return !d.unsupported[name]
}

func newStubServer(dialect db.Dialect, ts ToolSet) *stubServer {
	mcpServer := server.NewMCPServer(
		pkg.DoltMCPServerName,
		pkg.DoltMCPServerVersion,
		server.WithToolCapabilities(true),
	)
	s := &stubServer{
		mcpServer: mcpServer,
		dialect:   dialect,
	}
	ts.RegisterTools(s)
	return s
}

func listRegisteredTools(t *testing.T, s *stubServer) []mcp.Tool {
	t.Helper()
	req := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "tools/list",
	}
	rawReq, err := json.Marshal(req)
	require.NoError(t, err)

	respMsg := s.mcpServer.HandleMessage(context.Background(), rawReq)
	resp, ok := respMsg.(mcp.JSONRPCResponse)
	require.True(t, ok, "expected JSONRPCResponse, got %T", respMsg)

	result, ok := resp.Result.(mcp.ListToolsResult)
	if !ok {
		resultPtr, ptrOk := resp.Result.(*mcp.ListToolsResult)
		require.True(t, ptrOk, "expected ListToolsResult, got %T", resp.Result)
		return resultPtr.Tools
	}
	return result.Tools
}

func registeredToolNames(t *testing.T, s *stubServer) []string {
	t.Helper()
	tools := listRegisteredTools(t, s)
	names := make([]string, len(tools))
	for i, tool := range tools {
		names[i] = tool.Name
	}
	sort.Strings(names)
	return names
}

func TestReadOnlyToolListIsExplicitAndComplete(t *testing.T) {
	expectedReadOnly := []string{
		"describe_table",
		"get_dolt_merge_status",
		"list_databases",
		"list_dolt_branches",
		"list_dolt_commits",
		"list_dolt_diff_changes_by_table_name",
		"list_dolt_diff_changes_in_date_range",
		"list_dolt_diff_changes_in_working_set",
		"list_dolt_remotes",
		"query",
		"run_dolt_tests",
		"select_active_branch",
		"select_version",
		"show_create_table",
		"show_processlist",
		"show_tables",
	}

	expectedMutating := []string{
		"add_dolt_remote",
		"add_dolt_test",
		"alter_table",
		"clone_database",
		"create_database",
		"create_dolt_branch",
		"create_dolt_branch_from_head",
		"create_dolt_commit",
		"create_table",
		"delete_dolt_branch",
		"dolt_fetch_all_branches",
		"dolt_fetch_branch",
		"dolt_pull_branch",
		"dolt_push_branch",
		"dolt_reset_hard",
		"dolt_reset_soft",
		"drop_database",
		"drop_table",
		"exec",
		"kill_process",
		"merge_dolt_branch",
		"merge_dolt_branch_no_fast_forward",
		"move_dolt_branch",
		"remove_dolt_remote",
		"remove_dolt_test",
		"stage_all_tables_for_dolt_commit",
		"stage_table_for_dolt_commit",
		"unstage_all_tables",
		"unstage_table",
	}

	gotReadOnly := ReadOnlyToolNames()
	sort.Strings(gotReadOnly)
	require.Equal(t, expectedReadOnly, gotReadOnly)

	// Verify every tool in PrimitiveToolSetV1 is explicitly classified as
	// either read-only or mutating so newly added tools require an explicit
	// classification decision.
	allExpected := append(append([]string{}, expectedReadOnly...), expectedMutating...)
	sort.Strings(allExpected)

	gotAll := AllToolNames()
	sort.Strings(gotAll)
	require.Equal(t, allExpected, gotAll)

	// Verify every tool registered in read-only mode also carries ReadOnlyHint=true.
	ts, err := NewPrimitiveToolSetV1(db.NewMySQLDialect(), ToolFilterConfig{ReadOnly: true})
	require.NoError(t, err)
	s := newStubServer(db.NewMySQLDialect(), ts)
	for _, tool := range listRegisteredTools(t, s) {
		require.NotNil(t, tool.Annotations.ReadOnlyHint, "tool %s missing ReadOnlyHint", tool.Name)
		require.True(t, *tool.Annotations.ReadOnlyHint, "tool %s in read-only set has ReadOnlyHint=false", tool.Name)
	}
}

func TestParseToolList(t *testing.T) {
	t.Run("valid lists", func(t *testing.T) {
		got, err := ParseToolList("query")
		require.NoError(t, err)
		require.Equal(t, []string{"query"}, got)

		got, err = ParseToolList(" query , list_databases , query , show_tables ")
		require.NoError(t, err)
		require.Equal(t, []string{"query", "list_databases", "show_tables"}, got)
	})

	t.Run("empty and malformed lists fail closed", func(t *testing.T) {
		invalid := []string{
			"",
			"   ",
			",",
			" , , ",
			"query,",
			",query",
			"query,,show_tables",
		}
		for _, raw := range invalid {
			_, err := ParseToolList(raw)
			require.Error(t, err, "expected error for %q", raw)
		}
	})
}

func TestNewPrimitiveToolSetV1DefaultAndZeroValue(t *testing.T) {
	dialect := db.NewMySQLDialect()
	expectedAll := AllToolNames()
	sort.Strings(expectedAll)

	// Zero-value PrimitiveToolSetV1 keeps backwards compatibility.
	sZero := newStubServer(dialect, &PrimitiveToolSetV1{})
	require.Equal(t, expectedAll, registeredToolNames(t, sZero))

	ts, err := NewPrimitiveToolSetV1(dialect, ToolFilterConfig{})
	require.NoError(t, err)
	sDefault := newStubServer(dialect, ts)
	require.Equal(t, expectedAll, registeredToolNames(t, sDefault))
}

func TestNewPrimitiveToolSetV1ReadOnlyMode(t *testing.T) {
	dialect := db.NewMySQLDialect()
	ts, err := NewPrimitiveToolSetV1(dialect, ToolFilterConfig{ReadOnly: true})
	require.NoError(t, err)

	s := newStubServer(dialect, ts)
	expected := ReadOnlyToolNames()
	sort.Strings(expected)
	require.Equal(t, expected, registeredToolNames(t, s))

	// Dialect-unsupported read-only tools are omitted automatically.
	restricted := &restrictedDialect{
		MySQLDialect: db.NewMySQLDialect(),
		unsupported: map[string]bool{
			"list_databases":   true,
			"show_processlist": true,
		},
	}
	tsRestricted, err := NewPrimitiveToolSetV1(restricted, ToolFilterConfig{ReadOnly: true})
	require.NoError(t, err)
	sRestricted := newStubServer(restricted, tsRestricted)
	names := registeredToolNames(t, sRestricted)
	require.NotContains(t, names, "list_databases")
	require.NotContains(t, names, "show_processlist")
	require.Len(t, names, len(expected)-2)
}

func TestNewPrimitiveToolSetV1AllowlistAndValidation(t *testing.T) {
	dialect := db.NewMySQLDialect()

	t.Run("valid allowlist", func(t *testing.T) {
		ts, err := NewPrimitiveToolSetV1(dialect, ToolFilterConfig{
			AllowedTools:    []string{"query", "list_databases", "exec"},
			HasAllowedTools: true,
		})
		require.NoError(t, err)
		s := newStubServer(dialect, ts)
		require.Equal(t, []string{"exec", "list_databases", "query"}, registeredToolNames(t, s))
	})

	t.Run("read-only combined with read-only allowlist", func(t *testing.T) {
		ts, err := NewPrimitiveToolSetV1(dialect, ToolFilterConfig{
			ReadOnly:        true,
			AllowedTools:    []string{"query", "show_tables"},
			HasAllowedTools: true,
		})
		require.NoError(t, err)
		s := newStubServer(dialect, ts)
		require.Equal(t, []string{"query", "show_tables"}, registeredToolNames(t, s))
	})

	t.Run("empty allowlist fails closed", func(t *testing.T) {
		_, err := NewPrimitiveToolSetV1(dialect, ToolFilterConfig{
			HasAllowedTools: true,
		})
		require.Error(t, err)

		_, err = NewPrimitiveToolSetV1(dialect, ToolFilterConfig{
			AllowedTools: []string{},
		})
		require.Error(t, err)

		_, err = NewPrimitiveToolSetV1(dialect, ToolFilterConfig{
			AllowedTools: []string{"query", "   "},
		})
		require.Error(t, err)
	})

	t.Run("unknown tool fails closed", func(t *testing.T) {
		_, err := NewPrimitiveToolSetV1(dialect, ToolFilterConfig{
			AllowedTools:    []string{"query", "does_not_exist"},
			HasAllowedTools: true,
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "does_not_exist")
	})

	t.Run("read-only with mutating tool fails closed", func(t *testing.T) {
		_, err := NewPrimitiveToolSetV1(dialect, ToolFilterConfig{
			ReadOnly:        true,
			AllowedTools:    []string{"query", "exec", "drop_database"},
			HasAllowedTools: true,
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "exec")
		require.Contains(t, err.Error(), "drop_database")
	})

	t.Run("dialect-unsupported tool in allowlist fails closed", func(t *testing.T) {
		restricted := &restrictedDialect{
			MySQLDialect: db.NewMySQLDialect(),
			unsupported: map[string]bool{
				"list_databases": true,
			},
		}
		_, err := NewPrimitiveToolSetV1(restricted, ToolFilterConfig{
			AllowedTools:    []string{"query", "list_databases"},
			HasAllowedTools: true,
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "list_databases")
	})
}

func TestSingleRegistrationBoundaryForDiscoveryAndInvocation(t *testing.T) {
	dialect := db.NewMySQLDialect()
	ts, err := NewPrimitiveToolSetV1(dialect, ToolFilterConfig{
		ReadOnly: true,
	})
	require.NoError(t, err)

	s := newStubServer(dialect, ts)

	// Excluded tools are not present in tools/list.
	names := registeredToolNames(t, s)
	require.NotContains(t, names, "exec")
	require.NotContains(t, names, "drop_database")
	require.NotContains(t, names, "dolt_reset_hard")
	require.NotContains(t, names, "dolt_push_branch")

	// Calling an excluded tool directly fails as an unknown tool.
	for _, excluded := range []string{"exec", "drop_database", "dolt_reset_hard", "dolt_push_branch"} {
		callReq := map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "tools/call",
			"params": map[string]any{
				"name":      excluded,
				"arguments": map[string]any{},
			},
		}
		rawReq, err := json.Marshal(callReq)
		require.NoError(t, err)

		respMsg := s.mcpServer.HandleMessage(context.Background(), rawReq)
		errResp, ok := respMsg.(mcp.JSONRPCError)
		require.True(t, ok, "expected JSONRPCError when calling excluded tool %s, got %T", excluded, respMsg)
		require.Equal(t, mcp.INVALID_PARAMS, errResp.Error.Code)
		require.Contains(t, errResp.Error.Message, excluded)
	}
}
