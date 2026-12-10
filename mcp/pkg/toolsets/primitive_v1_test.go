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
	dialect   db.Dialect
}

func (s *stubServer) MCP() *server.MCPServer { return s.mcpServer }
func (s *stubServer) DBConfig() db.Config    { return db.Config{} }
func (s *stubServer) Dialect() db.Dialect    { return s.dialect }

type restrictedDialect struct {
	*db.MySQLDialect
	unsupported map[string]bool
}

func (d *restrictedDialect) SupportsTool(name string) bool { return !d.unsupported[name] }

func newStubServer(dialect db.Dialect, ts ToolSet) *stubServer {
	s := &stubServer{
		mcpServer: server.NewMCPServer(pkg.DoltMCPServerName, pkg.DoltMCPServerVersion, server.WithToolCapabilities(true)),
		dialect:   dialect,
	}
	ts.RegisterTools(s)
	return s
}

func rpcMessage(t *testing.T, s *stubServer, msg map[string]any) mcp.JSONRPCMessage {
	t.Helper()
	raw, err := json.Marshal(msg)
	require.NoError(t, err)
	return s.mcpServer.HandleMessage(context.Background(), raw)
}

func listRegisteredTools(t *testing.T, s *stubServer) []mcp.Tool {
	t.Helper()
	resp, ok := rpcMessage(t, s, map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}).(mcp.JSONRPCResponse)
	require.True(t, ok)
	if r, ok := resp.Result.(mcp.ListToolsResult); ok {
		return r.Tools
	}
	return resp.Result.(*mcp.ListToolsResult).Tools
}

func registeredToolNames(t *testing.T, s *stubServer) []string {
	t.Helper()
	list := listRegisteredTools(t, s)
	names := make([]string, len(list))
	for i, tool := range list {
		names[i] = tool.Name
	}
	sort.Strings(names)
	return names
}

func TestReadOnlyToolListIsExplicitAndComplete(t *testing.T) {
	expectedReadOnly := []string{
		"describe_table", "get_dolt_merge_status", "list_databases", "list_dolt_branches",
		"list_dolt_commits", "list_dolt_diff_changes_by_table_name",
		"list_dolt_diff_changes_in_date_range", "list_dolt_diff_changes_in_working_set",
		"list_dolt_remotes", "query", "run_dolt_tests", "select_active_branch",
		"select_version", "show_create_table", "show_processlist", "show_tables",
	}
	expectedMutating := []string{
		"add_dolt_remote", "add_dolt_test", "alter_table", "clone_database",
		"create_database", "create_dolt_branch", "create_dolt_branch_from_head",
		"create_dolt_commit", "create_table", "delete_dolt_branch",
		"dolt_fetch_all_branches", "dolt_fetch_branch", "dolt_pull_branch",
		"dolt_push_branch", "dolt_reset_hard", "dolt_reset_soft", "drop_database",
		"drop_table", "exec", "kill_process", "merge_dolt_branch",
		"merge_dolt_branch_no_fast_forward", "move_dolt_branch", "remove_dolt_remote",
		"remove_dolt_test", "stage_all_tables_for_dolt_commit",
		"stage_table_for_dolt_commit", "unstage_all_tables", "unstage_table",
	}

	gotReadOnly := ReadOnlyToolNames()
	sort.Strings(gotReadOnly)
	require.Equal(t, expectedReadOnly, gotReadOnly)

	// Every tool in PrimitiveToolSetV1 must be explicitly classified here.
	allExpected := append(append([]string{}, expectedReadOnly...), expectedMutating...)
	sort.Strings(allExpected)
	gotAll := AllToolNames()
	sort.Strings(gotAll)
	require.Equal(t, allExpected, gotAll)

	ts, err := NewPrimitiveToolSetV1(db.NewMySQLDialect(), ToolFilterConfig{ReadOnly: true})
	require.NoError(t, err)
	for _, tool := range listRegisteredTools(t, newStubServer(db.NewMySQLDialect(), ts)) {
		require.NotNil(t, tool.Annotations.ReadOnlyHint)
		require.True(t, *tool.Annotations.ReadOnlyHint, "tool %s has ReadOnlyHint=false", tool.Name)
	}
}

func TestParseToolList(t *testing.T) {
	got, err := ParseToolList(" query , list_databases , query , show_tables ")
	require.NoError(t, err)
	require.Equal(t, []string{"query", "list_databases", "show_tables"}, got)

	for _, raw := range []string{"", "   ", ",", " , ", "query,", ",query", "query,,show_tables"} {
		_, err := ParseToolList(raw)
		require.Error(t, err, "expected error for %q", raw)
	}
}

func TestNewPrimitiveToolSetV1(t *testing.T) {
	mysql := db.NewMySQLDialect()
	restricted := &restrictedDialect{
		MySQLDialect: mysql,
		unsupported:  map[string]bool{"list_databases": true, "show_processlist": true},
	}

	allNames := AllToolNames()
	sort.Strings(allNames)
	roNames := ReadOnlyToolNames()
	sort.Strings(roNames)

	// Zero-value PrimitiveToolSetV1 keeps backwards compatibility.
	require.Equal(t, allNames, registeredToolNames(t, newStubServer(mysql, &PrimitiveToolSetV1{})))

	validCases := []struct {
		name     string
		dialect  db.Dialect
		cfg      ToolFilterConfig
		expected []string
	}{
		{"default", mysql, ToolFilterConfig{}, allNames},
		{"read-only", mysql, ToolFilterConfig{ReadOnly: true}, roNames},
		{"allowlist", mysql, ToolFilterConfig{AllowedTools: []string{"query", "exec"}, HasAllowedTools: true}, []string{"exec", "query"}},
		{"read-only subset", mysql, ToolFilterConfig{ReadOnly: true, AllowedTools: []string{"query", "show_tables"}, HasAllowedTools: true}, []string{"query", "show_tables"}},
	}
	for _, tc := range validCases {
		t.Run(tc.name, func(t *testing.T) {
			ts, err := NewPrimitiveToolSetV1(tc.dialect, tc.cfg)
			require.NoError(t, err)
			require.Equal(t, tc.expected, registeredToolNames(t, newStubServer(tc.dialect, ts)))
		})
	}

	// Read-only mode omits dialect-unsupported tools automatically.
	tsRestricted, err := NewPrimitiveToolSetV1(restricted, ToolFilterConfig{ReadOnly: true})
	require.NoError(t, err)
	gotRestricted := registeredToolNames(t, newStubServer(restricted, tsRestricted))
	require.NotContains(t, gotRestricted, "list_databases")
	require.Len(t, gotRestricted, len(roNames)-2)

	errCases := []struct {
		name    string
		dialect db.Dialect
		cfg     ToolFilterConfig
		wantSub string
	}{
		{"empty explicit allowlist", mysql, ToolFilterConfig{HasAllowedTools: true}, "at least one"},
		{"empty non-nil slice", mysql, ToolFilterConfig{AllowedTools: []string{}}, "at least one"},
		{"blank entry", mysql, ToolFilterConfig{AllowedTools: []string{"query", " "}}, "empty tool name"},
		{"unknown tool", mysql, ToolFilterConfig{AllowedTools: []string{"query", "bogus"}, HasAllowedTools: true}, "bogus"},
		{"read-only with write tool", mysql, ToolFilterConfig{ReadOnly: true, AllowedTools: []string{"query", "exec"}, HasAllowedTools: true}, "exec"},
		{"dialect unsupported tool", restricted, ToolFilterConfig{AllowedTools: []string{"query", "list_databases"}, HasAllowedTools: true}, "list_databases"},
	}
	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewPrimitiveToolSetV1(tc.dialect, tc.cfg)
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.wantSub)
		})
	}
}

func TestSingleRegistrationBoundaryForDiscoveryAndInvocation(t *testing.T) {
	dialect := db.NewMySQLDialect()
	ts, err := NewPrimitiveToolSetV1(dialect, ToolFilterConfig{ReadOnly: true})
	require.NoError(t, err)
	s := newStubServer(dialect, ts)

	names := registeredToolNames(t, s)
	for _, excluded := range []string{"exec", "drop_database", "dolt_reset_hard", "dolt_push_branch"} {
		require.NotContains(t, names, excluded)

		resp := rpcMessage(t, s, map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "tools/call",
			"params":  map[string]any{"name": excluded, "arguments": map[string]any{}},
		})
		errResp, ok := resp.(mcp.JSONRPCError)
		require.True(t, ok, "expected JSONRPCError for excluded tool %s", excluded)
		require.Equal(t, mcp.INVALID_PARAMS, errResp.Error.Code)
		require.Contains(t, errResp.Error.Message, excluded)
	}
}
