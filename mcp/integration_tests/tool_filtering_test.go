package integration_tests

import (
	"context"
	"fmt"
	"net"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/dolthub/dolt-mcp/mcp/pkg"
	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
	"github.com/dolthub/dolt-mcp/mcp/pkg/tools"
	"github.com/dolthub/dolt-mcp/mcp/pkg/toolsets"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
)

func startFilteredMCPServer(t *testing.T, base db.Config, cfg toolsets.ToolFilterConfig) *TestClient {
	t.Helper()

	config := base.Clone()

	dialect, err := db.NewDialect(config.DialectType)
	require.NoError(t, err)
	ts, err := toolsets.NewPrimitiveToolSetV1(dialect, cfg)
	require.NoError(t, err)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())

	srv, err := pkg.NewMCPHTTPServer(zap.NewNop(), config, port, nil, "", nil, toolsets.WithToolSet(ts))
	require.NoError(t, err)

	srvCtx, cancel := context.WithCancel(context.Background())
	eg, egCtx := errgroup.WithContext(srvCtx)
	eg.Go(func() error {
		srv.ListenAndServe(egCtx)
		return nil
	})
	t.Cleanup(func() {
		cancel()
		_ = eg.Wait()
	})

	url := fmt.Sprintf("http://127.0.0.1:%d/mcp", port)
	var client *TestClient
	require.Eventually(t, func() bool {
		c, cerr := NewMCPHTTPTestClient(url)
		if cerr != nil {
			return false
		}
		if _, ierr := c.Initialize(context.Background()); ierr != nil {
			return false
		}
		client = c
		return true
	}, 5*time.Second, 50*time.Millisecond)
	return client
}

func listToolNames(t *testing.T, ctx context.Context, client *TestClient) []string {
	t.Helper()
	res, err := client.ListTools(ctx)
	require.NoError(t, err)
	names := make([]string, len(res.Tools))
	for i, tool := range res.Tools {
		names[i] = tool.Name
	}
	sort.Strings(names)
	return names
}

func callTool(ctx context.Context, client *TestClient, name string, args map[string]any) (*mcp.CallToolResult, error) {
	return client.CallTool(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{Name: name, Arguments: args},
	})
}

func testReadOnlyModeFiltering(s *testSuite, testBranchName string) {
	ctx := context.Background()
	client := startFilteredMCPServer(s.t, s.mcpServer.DBConfig(), toolsets.ToolFilterConfig{ReadOnly: true})

	var expected []string
	for _, name := range toolsets.ReadOnlyToolNames() {
		if s.dialect.SupportsTool(name) {
			expected = append(expected, name)
		}
	}
	sort.Strings(expected)
	require.Equal(s.t, expected, listToolNames(s.t, ctx, client))

	_, err := callTool(ctx, client, tools.ExecToolName, map[string]any{
		tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
		tools.WorkingBranchCallToolArgumentName:   testBranchName,
		tools.QueryCallToolArgumentName:           "DELETE FROM people;",
	})
	require.Error(s.t, err)
	require.Contains(s.t, err.Error(), tools.ExecToolName)

	res, err := callTool(ctx, client, tools.QueryToolName, map[string]any{
		tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
		tools.WorkingBranchCallToolArgumentName:   testBranchName,
		tools.QueryCallToolArgumentName:           testQueryToolQuery.Get(s.dialectType),
	})
	require.NoError(s.t, err)
	require.False(s.t, res.IsError)

	// Verify database-qualified table names still resolve against the target
	// branch when DOLT_CHECKOUT is permitted (not silently against main).
	if s.dialectType == db.DialectMySQL {
		_, err := s.testDb.ExecContext(ctx, "INSERT INTO `people` VALUES (999, 'BranchOnly', 'User');")
		require.NoError(s.t, err)
		require.NoError(s.t, s.addAndCommitChanges("add branch-only row"))

		qualRes, err := callTool(ctx, client, tools.QueryToolName, map[string]any{
			tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
			tools.WorkingBranchCallToolArgumentName:   testBranchName,
			tools.QueryCallToolArgumentName:           fmt.Sprintf("SELECT * FROM `%s`.`people` WHERE id = 999;", mcpTestDatabaseName),
		})
		require.NoError(s.t, err)
		qualText, err := resultToString(qualRes)
		require.NoError(s.t, err)
		require.Contains(s.t, qualText, "BranchOnly")
	}
}

func testAllowlistModeFiltering(s *testSuite, testBranchName string) {
	ctx := context.Background()
	client := startFilteredMCPServer(s.t, s.mcpServer.DBConfig(), toolsets.ToolFilterConfig{
		AllowedTools: []string{tools.QueryToolName, tools.SelectActiveBranchToolName},
	})

	require.Equal(s.t, []string{tools.QueryToolName, tools.SelectActiveBranchToolName}, listToolNames(s.t, ctx, client))

	_, err := callTool(ctx, client, tools.ShowTablesToolName, map[string]any{
		tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
		tools.WorkingBranchCallToolArgumentName:   testBranchName,
	})
	require.Error(s.t, err)
	require.Contains(s.t, err.Error(), tools.ShowTablesToolName)

	res, err := callTool(ctx, client, tools.SelectActiveBranchToolName, map[string]any{
		tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
		tools.WorkingBranchCallToolArgumentName:   testBranchName,
	})
	require.NoError(s.t, err)
	text, err := resultToString(res)
	require.NoError(s.t, err)
	require.Contains(s.t, text, testBranchName)
}

func testSelectOnlyUserReadsBranchesWithoutExecute(s *testSuite, testBranchName string) {
	if s.dialectType != db.DialectMySQL {
		s.t.Skip("SELECT-only privilege test runs against MySQL-compatible Dolt")
	}

	ctx := context.Background()
	roUser, roPassword := "mcp-select-only", "selectonlypw"

	// Create a user with SELECT privilege only and no EXECUTE privilege.
	_, err := s.testDb.ExecContext(ctx, fmt.Sprintf("DROP USER IF EXISTS '%s'@'%%';", roUser))
	require.NoError(s.t, err)
	_, err = s.testDb.ExecContext(ctx, fmt.Sprintf("CREATE USER '%s'@'%%' IDENTIFIED BY '%s';", roUser, roPassword))
	require.NoError(s.t, err)
	_, err = s.testDb.ExecContext(ctx, fmt.Sprintf("GRANT SELECT ON %s.* TO '%s'@'%%';", mcpTestDatabaseName, roUser))
	require.NoError(s.t, err)
	s.t.Cleanup(func() {
		_, _ = s.testDb.ExecContext(context.Background(), fmt.Sprintf("DROP USER IF EXISTS '%s'@'%%';", roUser))
	})

	roConfig := s.mcpServer.DBConfig()
	roConfig.User = roUser
	roConfig.Password = roPassword

	// Confirm the database actually denies CALL DOLT_CHECKOUT for this SELECT-only user.
	roTx, err := db.NewDatabaseTransaction(ctx, roConfig)
	require.NoError(s.t, err)
	require.NoError(s.t, roTx.ExecContext(ctx, s.dialect.UseDatabase(mcpTestDatabaseName)))
	require.Error(s.t, roTx.ExecContext(ctx, s.dialect.CallProcedure(db.DoltCheckout, testBranchName)))
	_ = roTx.Rollback(ctx)

	client := startFilteredMCPServer(s.t, roConfig, toolsets.ToolFilterConfig{ReadOnly: true})

	baseArgs := func(extra ...string) map[string]any {
		args := map[string]any{
			tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
			tools.WorkingBranchCallToolArgumentName:   testBranchName,
		}
		for i := 0; i+1 < len(extra); i += 2 {
			args[extra[i]] = extra[i+1]
		}
		return args
	}

	checks := []struct {
		name, expect string
		args         map[string]any
	}{
		{tools.SelectActiveBranchToolName, testBranchName, baseArgs()},
		{tools.QueryToolName, "tim", baseArgs(tools.QueryCallToolArgumentName, "SELECT * FROM `people`;")},
		{tools.ShowTablesToolName, "people", baseArgs()},
		{tools.ShowCreateTableToolName, "people", baseArgs(tools.TableCallToolArgumentName, "people")},
		{tools.DescribeTableToolName, "first_name", baseArgs(tools.TableCallToolArgumentName, "people")},
		{tools.ListDoltCommitsToolName, "seed test database", baseArgs()},
		{tools.ListDoltDiffChangesInWorkingSetToolName, "commit_hash", baseArgs()},
		{tools.ListDoltDiffChangesByTableNameToolName, "from_commit", baseArgs(
			tools.TableCallToolArgumentName, "people",
			tools.HashOfFromCommitCallToolArgumentName, "HEAD~1",
			tools.HashOfToCommitCallToolArgumentName, "HEAD",
		)},
		{tools.ListDoltDiffChangesInDateRangeToolName, "commit_hash", baseArgs(
			tools.StartDateCallToolArgumentName, "2000-01-01",
			tools.EndDateCallToolArgumentName, "2100-01-01",
		)},
		{tools.GetDoltMergeStatusToolName, "is_merging", baseArgs()},
	}
	for _, tc := range checks {
		res, err := callTool(ctx, client, tc.name, tc.args)
		require.NoError(s.t, err, tc.name)
		text, err := resultToString(res)
		require.NoError(s.t, err, tc.name)
		require.Contains(s.t, strings.ToLower(text), strings.ToLower(tc.expect), tc.name)
	}
}
