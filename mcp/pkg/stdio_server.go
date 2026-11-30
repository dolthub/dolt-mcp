package pkg

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
	"github.com/mark3labs/mcp-go/server"
	"go.uber.org/zap"
)

type stdioServerImpl struct {
	mcp         *server.MCPServer
	stdioServer *server.StdioServer
	dbConfig    db.Config
	dialect     db.Dialect
}

type StdioServer interface {
	Server
	ServeStdio(ctx context.Context)
}

var _ StdioServer = &stdioServerImpl{}

func NewMCPStdioServer(logger *zap.Logger, config db.Config, opts ...Option) (StdioServer, error) {
	dialect, err := db.NewDialect(config.DialectType)
	if err != nil {
		return nil, err
	}
	if err := db.PrepareDatabase(&config); err != nil {
		return nil, fmt.Errorf("failed to prepare database: %w", err)
	}

	errorWriter := NewZapErrorWriter(logger)
	errorLogger := log.New(errorWriter, "Dolt MCP server error:", 0)

	mcp := server.NewMCPServer(
		DoltMCPServerName,
		DoltMCPServerVersion,
		server.WithToolCapabilities(true),
		server.WithLogging(),
	)

	stdioServer := server.NewStdioServer(mcp)
	stdioServer.SetErrorLogger(errorLogger)

	srv := &stdioServerImpl{
		mcp:         mcp,
		dbConfig:    config,
		dialect:     dialect,
		stdioServer: stdioServer,
	}

	for _, opt := range opts {
		opt(srv)
	}

	return srv, nil
}

func (s *stdioServerImpl) DBConfig() db.Config {
	return s.dbConfig
}

func (s *stdioServerImpl) Dialect() db.Dialect {
	return s.dialect
}

func (s *stdioServerImpl) MCP() *server.MCPServer {
	return s.mcp
}

func (s *stdioServerImpl) ServeStdio(ctx context.Context) {
	defer func() {
		if err := db.CloseDatabase(s.dbConfig); err != nil {
			// The protocol is already stopping, so report cleanup through stderr.
			fmt.Fprintln(os.Stderr, "failed to close database:", err)
		}
	}()
	serveStdio(ctx, s.stdioServer)
}

func serveStdio(ctx context.Context, srv *server.StdioServer) {
	// Start the server
	fmt.Println("Serving Dolt MCP on Stdin")
	if err := srv.Listen(ctx, os.Stdin, os.Stdout); err != nil && err != io.EOF && err != context.Canceled {
		fmt.Println("error serving Dolt MCP server:", err.Error())
	}

	fmt.Println("Successfully stopped Dolt MCP server.")
}
