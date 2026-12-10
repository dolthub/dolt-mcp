package toolsets

import (
	"errors"
	"fmt"
	"strings"

	"github.com/dolthub/dolt-mcp/mcp/pkg"
	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
	"github.com/dolthub/dolt-mcp/mcp/pkg/tools"
)

// ToolFilterConfig controls which tools PrimitiveToolSetV1 registers.
type ToolFilterConfig struct {
	// ReadOnly restricts registration to the explicitly maintained read-only tool set.
	ReadOnly bool
	// AllowedTools restricts registration to the named tools when provided.
	AllowedTools []string
	// HasAllowedTools marks the allowlist as explicitly provided even if
	// AllowedTools is empty, ensuring startup fails closed.
	HasAllowedTools bool
}

type PrimitiveToolSetV1 struct {
	allowedTools map[string]bool
}

var _ ToolSet = &PrimitiveToolSetV1{}

type registerFunc func(pkg.Server)

type toolRegistration struct {
	name     string
	register registerFunc
}

var toolRegistrations = []toolRegistration{
	{tools.ListDatabasesToolName, tools.RegisterListDatabasesTool},
	{tools.ListDoltBranchesToolName, tools.RegisterListDoltBranchesTool},
	{tools.CreateDatabaseToolName, tools.RegisterCreateDatabaseTool},
	{tools.DropDatabaseToolName, tools.RegisterDropDatabaseTool},
	{tools.ShowTablesToolName, tools.RegisterShowTablesTool},
	{tools.ShowProcesslistToolName, tools.RegisterShowProcesslistTool},
	{tools.ShowCreateTableToolName, tools.RegisterShowCreateTableTool},
	{tools.DescribeTableToolName, tools.RegisterDescribeTableTool},
	{tools.CreateTableToolName, tools.RegisterCreateTableTool},
	{tools.DropTableToolName, tools.RegisterDropTableTool},
	{tools.AlterTableToolName, tools.RegisterAlterTableTool},
	{tools.QueryToolName, tools.RegisterQueryTool},
	{tools.ExecToolName, tools.RegisterExecTool},
	{tools.KillProcessToolName, tools.RegisterKillProcessTool},
	{tools.SelectActiveBranchToolName, tools.RegisterSelectActiveBranchTool},
	{tools.SelectVersionToolName, tools.RegisterSelectVersionTool},
	{tools.CreateDoltBranchFromHeadToolName, tools.RegisterCreateDoltBranchFromHeadTool},
	{tools.CreateDoltBranchToolName, tools.RegisterCreateDoltBranchTool},
	{tools.MoveDoltBranchToolName, tools.RegisterMoveDoltBranchTool},
	{tools.DeleteDoltBranchToolName, tools.RegisterDeleteDoltBranchTool},
	{tools.StageTableForDoltCommitToolName, tools.RegisterStageTableForDoltCommitTool},
	{tools.StageAllTablesForDoltCommitToolName, tools.RegisterStageAllTablesForDoltCommitTool},
	{tools.UnstageTableToolName, tools.RegisterUnstageTableTool},
	{tools.UnstageAllTablesToolName, tools.RegisterUnstageAllTablesTool},
	{tools.CreateDoltCommitToolName, tools.RegisterCreateDoltCommitTool},
	{tools.DoltResetSoftToolName, tools.RegisterDoltResetSoftTool},
	{tools.DoltResetHardToolName, tools.RegisterDoltResetHardTool},
	{tools.ListDoltCommitsToolName, tools.RegisterListDoltCommitsTool},
	{tools.ListDoltDiffChangesInWorkingSetToolName, tools.RegisterListDoltDiffChangesInWorkingSetTool},
	{tools.ListDoltDiffChangesByTableNameToolName, tools.RegisterListDoltDiffChangesByTableNameTool},
	{tools.ListDoltDiffChangesInDateRangeToolName, tools.RegisterListDoltDiffChangesInDateRangeTool},
	{tools.GetDoltMergeStatusToolName, tools.RegisterGetDoltMergeStatusTool},
	{tools.MergeDoltBranchToolName, tools.RegisterMergeDoltBranchTool},
	{tools.MergeDoltBranchNoFastForwardToolName, tools.RegisterMergeDoltBranchNoFastForwardTool},
	{tools.ListDoltRemotesToolName, tools.RegisterListDoltRemotesTool},
	{tools.AddDoltRemoteToolName, tools.RegisterAddDoltRemoteTool},
	{tools.RemoveDoltRemoteToolName, tools.RegisterRemoveDoltRemoteTool},
	{tools.CloneDatabaseToolName, tools.RegisterCloneDatabaseTool},
	{tools.DoltFetchBranchToolName, tools.RegisterDoltFetchBranchTool},
	{tools.DoltFetchAllBranchesToolName, tools.RegisterDoltFetchAllBranchesTool},
	{tools.DoltPushBranchToolName, tools.RegisterDoltPushBranchTool},
	{tools.DoltPullBranchToolName, tools.RegisterDoltPullBranchTool},
	{tools.RunDoltTestsToolName, tools.RegisterRunDoltTestsTool},
	{tools.AddDoltTestToolName, tools.RegisterAddDoltTestTool},
	{tools.RemoveDoltTestToolName, tools.RegisterRemoveDoltTestTool},
}

// readOnlyToolNames is the explicitly maintained list of tools permitted in
// read-only mode. A read-only tool must not modify persistent database
// contents, schema, branch heads, working sets, remotes, test definitions,
// credentials, or privileges. Changing a tool's ReadOnlyHint annotation does
// not alter this list; updates must be made here and reflected in tests.
var readOnlyToolNames = []string{
	tools.ListDatabasesToolName,
	tools.SelectVersionToolName,
	tools.ListDoltBranchesToolName,
	tools.ListDoltRemotesToolName,
	tools.SelectActiveBranchToolName,
	tools.ShowTablesToolName,
	tools.ShowCreateTableToolName,
	tools.DescribeTableToolName,
	tools.QueryToolName,
	tools.ListDoltCommitsToolName,
	tools.ListDoltDiffChangesInWorkingSetToolName,
	tools.ListDoltDiffChangesByTableNameToolName,
	tools.ListDoltDiffChangesInDateRangeToolName,
	tools.GetDoltMergeStatusToolName,
	tools.ShowProcesslistToolName,
	tools.RunDoltTestsToolName,
}

// AllToolNames returns the names of every tool in PrimitiveToolSetV1.
func AllToolNames() []string {
	names := make([]string, len(toolRegistrations))
	for i, t := range toolRegistrations {
		names[i] = t.name
	}
	return names
}

// ReadOnlyToolNames returns a copy of the explicitly maintained read-only tool list.
func ReadOnlyToolNames() []string {
	names := make([]string, len(readOnlyToolNames))
	copy(names, readOnlyToolNames)
	return names
}

// ParseToolList parses a comma-separated list of tool names, failing closed if
// the input is empty or contains empty entries.
func ParseToolList(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, errors.New("tool allowlist must name at least one tool")
	}

	parts := strings.Split(raw, ",")
	seen := make(map[string]bool, len(parts))
	names := make([]string, 0, len(parts))
	for _, part := range parts {
		name := strings.TrimSpace(part)
		if name == "" {
			return nil, errors.New("tool allowlist contains an empty tool name")
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names, nil
}

// NewPrimitiveToolSetV1 constructs a validated PrimitiveToolSetV1 for the given
// dialect and filter configuration. It fails closed on empty allowlists,
// unknown tools, tools unsupported by dialect, or non-read-only tools combined
// with ReadOnly mode.
func NewPrimitiveToolSetV1(dialect db.Dialect, cfg ToolFilterConfig) (*PrimitiveToolSetV1, error) {
	knownTools := make(map[string]bool, len(toolRegistrations))
	for _, t := range toolRegistrations {
		knownTools[t.name] = true
	}

	readOnlyTools := make(map[string]bool, len(readOnlyToolNames))
	for _, name := range readOnlyToolNames {
		readOnlyTools[name] = true
	}

	if cfg.HasAllowedTools || cfg.AllowedTools != nil {
		if len(cfg.AllowedTools) == 0 {
			return nil, errors.New("tool allowlist must name at least one tool")
		}

		seen := make(map[string]bool, len(cfg.AllowedTools))
		normalized := make([]string, 0, len(cfg.AllowedTools))
		for _, rawName := range cfg.AllowedTools {
			name := strings.TrimSpace(rawName)
			if name == "" {
				return nil, errors.New("tool allowlist contains an empty tool name")
			}
			if !seen[name] {
				seen[name] = true
				normalized = append(normalized, name)
			}
		}

		var unknown []string
		for _, name := range normalized {
			if !knownTools[name] {
				unknown = append(unknown, name)
			}
		}
		if len(unknown) > 0 {
			return nil, fmt.Errorf("unknown tool(s) in allowlist: %s", strings.Join(unknown, ", "))
		}

		if cfg.ReadOnly {
			var disallowed []string
			for _, name := range normalized {
				if !readOnlyTools[name] {
					disallowed = append(disallowed, name)
				}
			}
			if len(disallowed) > 0 {
				return nil, fmt.Errorf("tool(s) not allowed in read-only mode: %s", strings.Join(disallowed, ", "))
			}
		}

		if dialect != nil {
			var unsupported []string
			for _, name := range normalized {
				if !dialect.SupportsTool(name) {
					unsupported = append(unsupported, name)
				}
			}
			if len(unsupported) > 0 {
				return nil, fmt.Errorf("tool(s) not supported by active dialect: %s", strings.Join(unsupported, ", "))
			}
		}

		allowed := make(map[string]bool, len(normalized))
		for _, name := range normalized {
			allowed[name] = true
		}
		return &PrimitiveToolSetV1{allowedTools: allowed}, nil
	}

	if cfg.ReadOnly {
		return &PrimitiveToolSetV1{allowedTools: readOnlyTools}, nil
	}

	return &PrimitiveToolSetV1{}, nil
}

func (v *PrimitiveToolSetV1) RegisterTools(server pkg.Server) {
	dialect := server.Dialect()
	for _, t := range toolRegistrations {
		if v.allowedTools != nil && !v.allowedTools[t.name] {
			continue
		}
		if dialect.SupportsTool(t.name) {
			t.register(server)
		}
	}
}