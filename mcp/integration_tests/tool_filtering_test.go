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

func pickFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := ln.Addr().(*net.TCPAddr).Port
	require.NoError(t, ln.Close())
	return port
}

func copyExportedDBConfig(c db.Config) db.Config {
	return db.Config{
		DSN:             c.DSN,
		Host:            c.Host,
		User:            c.User,
		Password:        c.Password,
		DatabaseName:    c.DatabaseName,
		Port:            c.Port,
		ParseTime:       c.ParseTime,
		MultiStatements: c.MultiStatements,
		TLS:             c.TLS,
		TLSCAFile:       c.TLSCAFile,
		DialectType:     c.DialectType,
		Path:            c.Path,
		CommitName:      c.CommitName,
		CommitEmail:     c.CommitEmail,
		BusyTimeout:     c.BusyTimeout,
	}
}

func startFilteredMCPServer(t *testing.T, config db.Config, cfg toolsets.ToolFilterConfig) (*TestClient, *mcp.InitializeResult) {
	t.Helper()

	config = copyExportedDBConfig(config)

	dialect, err := db.NewDialect(config.DialectType)
	require.NoError(t, err)

	ts, err := toolsets.NewPrimitiveToolSetV1(dialect, cfg)
	require.NoError(t, err)

	port := pickFreePort(t)
	srv, err := pkg.NewMCPHTTPServer(
		zap.NewNop(),
		config,
		port,
		nil,
		"",
		nil,
		toolsets.WithToolSet(ts),
	)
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
	var (
		client     *TestClient
		serverInfo *mcp.InitializeResult
	)
	require.Eventually(t, func() bool {
		c, cerr := NewMCPHTTPTestClient(url)
		if cerr != nil {
			return false
		}
		info, ierr := c.Initialize(context.Background())
		if ierr != nil {
			return false
		}
		client = c
		serverInfo = info
		return true
	}, 5*time.Second, 50*time.Millisecond, "filtered MCP server did not become ready")

	return client, serverInfo
}

func testReadOnlyModeFiltering(s *testSuite, testBranchName string) {
	ctx := context.Background()
	client, _ := startFilteredMCPServer(s.t, s.mcpServer.DBConfig(), toolsets.ToolFilterConfig{
		ReadOnly: true,
	})

	listRes, err := client.ListTools(ctx)
	require.NoError(s.t, err)

	gotNames := make([]string, len(listRes.Tools))
	for i, tool := range listRes.Tools {
		gotNames[i] = tool.Name
	}
	sort.Strings(gotNames)

	expectedNames := make([]string, 0)
	for _, name := range toolsets.ReadOnlyToolNames() {
		if s.dialect.SupportsTool(name) {
			expectedNames = append(expectedNames, name)
		}
	}
	sort.Strings(expectedNames)
	require.Equal(s.t, expectedNames, gotNames)

	// Calling an excluded write tool fails as an unknown tool.
	_, err = client.CallTool(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name: tools.ExecToolName,
			Arguments: map[string]any{
				tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
				tools.WorkingBranchCallToolArgumentName:   testBranchName,
				tools.QueryCallToolArgumentName:           "DELETE FROM people;",
			},
		},
	})
	require.Error(s.t, err)
	require.Contains(s.t, err.Error(), tools.ExecToolName)

	// Calling a read-only tool succeeds.
	queryRes, err := client.CallTool(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name: tools.QueryToolName,
			Arguments: map[string]any{
				tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
				tools.WorkingBranchCallToolArgumentName:   testBranchName,
				tools.QueryCallToolArgumentName:           testQueryToolQuery.Get(s.dialectType),
			},
		},
	})
	require.NoError(s.t, err)
	require.False(s.t, queryRes.IsError)
}

func testAllowlistModeFiltering(s *testSuite, testBranchName string) {
	ctx := context.Background()
	client, _ := startFilteredMCPServer(s.t, s.mcpServer.DBConfig(), toolsets.ToolFilterConfig{
		AllowedTools:    []string{tools.QueryToolName, tools.SelectActiveBranchToolName},
		HasAllowedTools: true,
	})

	listRes, err := client.ListTools(ctx)
	require.NoError(s.t, err)

	gotNames := make([]string, len(listRes.Tools))
	for i, tool := range listRes.Tools {
		gotNames[i] = tool.Name
	}
	sort.Strings(gotNames)
	require.Equal(s.t, []string{tools.QueryToolName, tools.SelectActiveBranchToolName}, gotNames)

	// Tools outside the allowlist fail as unknown even if they are read-only.
	_, err = client.CallTool(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name: tools.ShowTablesToolName,
			Arguments: map[string]any{
				tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
				tools.WorkingBranchCallToolArgumentName:   testBranchName,
			},
		},
	})
	require.Error(s.t, err)
	require.Contains(s.t, err.Error(), tools.ShowTablesToolName)

	// Allowed tools execute normally.
	branchRes, err := client.CallTool(ctx, mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name: tools.SelectActiveBranchToolName,
			Arguments: map[string]any{
				tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
				tools.WorkingBranchCallToolArgumentName:   testBranchName,
			},
		},
	})
	require.NoError(s.t, err)
	require.False(s.t, branchRes.IsError)
	branchText, err := resultToString(branchRes)
	require.NoError(s.t, err)
	require.Contains(s.t, branchText, testBranchName)
}

func testSelectOnlyUserReadsBranchesWithoutExecute(s *testSuite, testBranchName string) {
	if s.dialectType != db.DialectMySQL {
		s.t.Skip("SELECT-only privilege test runs against MySQL-compatible Dolt")
	}

	ctx := context.Background()
	roUser := "mcp-select-only"
	roPassword := "selectonlypw"

	// Create a database user with SELECT privilege only and no EXECUTE privilege.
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

	client, _ := startFilteredMCPServer(s.t, roConfig, toolsets.ToolFilterConfig{
		ReadOnly: true,
	})

	// Verify branch-scoped read-only tools work on a non-main branch without EXECUTE.
	branchTools := []struct {
		name      string
		args      map[string]any
		expectSub string
	}{
		{
			name: tools.SelectActiveBranchToolName,
			args: map[string]any{
				tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
				tools.WorkingBranchCallToolArgumentName:   testBranchName,
			},
			expectSub: testBranchName,
		},
		{
			name: tools.QueryToolName,
			args: map[string]any{
				tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
				tools.WorkingBranchCallToolArgumentName:   testBranchName,
				tools.QueryCallToolArgumentName:           "SELECT * FROM `people`;",
			},
			expectSub: "tim",
		},
		{
			name: tools.ShowTablesToolName,
			args: map[string]any{
				tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
				tools.WorkingBranchCallToolArgumentName:   testBranchName,
			},
			expectSub: "people",
		},
		{
			name: tools.DescribeTableToolName,
			args: map[string]any{
				tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
				tools.WorkingBranchCallToolArgumentName:   testBranchName,
				tools.TableCallToolArgumentName:           "people",
			},
			expectSub: "first_name",
		},
		{
			name: tools.ListDoltCommitsToolName,
			args: map[string]any{
				tools.WorkingDatabaseCallToolArgumentName: mcpTestDatabaseName,
				tools.WorkingBranchCallToolArgumentName:   testBranchName,
			},
			expectSub: "seed test database",
		},
	}

	for _, tc := range branchTools {
		res, callErr := client.CallTool(ctx, mcp.CallToolRequest{
			Params: mcp.CallToolParams{
				Name:      tc.name,
				Arguments: tc.args,
			},
		})
		require.NoError(s.t, callErr, "tool %s failed RPC", tc.name)
		text, textErr := resultToString(res)
		require.NoError(s.t, textErr, "tool %s returned error result", tc.name)
		require.Contains(s.t, strings.ToLower(text), strings.ToLower(tc.expectSub), "tool %s output mismatch", tc.name)
	}
}
