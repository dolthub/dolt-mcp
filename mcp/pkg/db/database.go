package db

import (
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"fmt"
	"strings"
	"time"
)

type ResultFormat int

const (
	ResultFormatUndefined = iota
	ResultFormatMarkdown
	ResultFormatCSV
)

var ErrUnsupportedResultFormat = errors.New("unsupported result format")
var ErrTransactionHasBeenCommittedOrRolledBack = errors.New("transaction has already been committed or rolled back")

type RowMap map[string]interface{}
type Columns []string

type DatabaseTransaction interface {
	QueryContext(ctx context.Context, query string, resultFormat ResultFormat) (string, error)
	ExecContext(ctx context.Context, query string) error
	Rollback(ctx context.Context) error
	Commit(ctx context.Context) error
}

type sqlExecutor interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type databaseTransactionImpl struct {
	executor sqlExecutor
	db       *sql.DB
	conn     *sql.Conn
	// embeddedDB is closed when the transaction finishes, for embedded
	// transactions that opened their own handle.
	embeddedDB *sql.DB
}

var _ DatabaseTransaction = &databaseTransactionImpl{}

func NewDatabaseTransaction(ctx context.Context, config Config) (DatabaseTransaction, error) {
	dialect, err := NewDialect(config.DialectType)
	if err != nil {
		return nil, err
	}
	if embedded, ok := dialect.(EmbeddedDialect); ok {
		return newEmbeddedTransaction(ctx, embedded, config)
	}

	db, err := newDB(dialect, config)
	if err != nil {
		return nil, err
	}
	_, err = db.ExecContext(ctx, "BEGIN;")
	if err != nil {
		db.Close()
		return nil, err
	}
	return &databaseTransactionImpl{
		executor: db,
		db:       db,
	}, nil
}

func newEmbeddedTransaction(ctx context.Context, dialect EmbeddedDialect, config Config) (DatabaseTransaction, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	database := config.embeddedDB
	var ownedDB *sql.DB
	if database == nil {
		var err error
		database, err = dialect.OpenDatabase(config)
		if err != nil {
			return nil, err
		}
		ownedDB = database
	}

	conn, err := database.Conn(ctx)
	if err != nil {
		if ownedDB != nil {
			_ = ownedDB.Close()
		}
		return nil, err
	}

	tx := &databaseTransactionImpl{
		executor:   conn,
		conn:       conn,
		embeddedDB: ownedDB,
	}

	if err = dialect.PrepareConn(ctx, conn, config); err != nil {
		return nil, tx.finish(err)
	}
	_, err = conn.ExecContext(ctx, "BEGIN;")
	if err != nil {
		err = tx.recoverPinnedTransaction(err)
		return nil, tx.finish(err)
	}
	return tx, nil
}

func (d *databaseTransactionImpl) QueryContext(ctx context.Context, query string, resultFormat ResultFormat) (string, error) {
	rowMap, columns, err := d.doQueryContext(ctx, query)
	if err != nil {
		return "", err
	}
	switch resultFormat {
	case ResultFormatMarkdown:
		return d.rowMapToMarkdown(rowMap, columns)
	case ResultFormatCSV:
		return d.rowMapToCSV(rowMap, columns)
	default:
		return "", ErrUnsupportedResultFormat
	}
}

func (d *databaseTransactionImpl) rowMapToMarkdown(rowMaps []RowMap, headers []string) (string, error) {
	var mdBuf strings.Builder

	// Write header row
	for i, header := range headers {
		if i > 0 {
			mdBuf.WriteString(" | ")
		}
		mdBuf.WriteString(header)
	}
	mdBuf.WriteString("\n")

	// Write separator row
	for i := range headers {
		if i > 0 {
			mdBuf.WriteString(" | ")
		}
		mdBuf.WriteString("---")
	}
	mdBuf.WriteString("\n")

	// Write data rows
	for _, rowMap := range rowMaps {
		for i, header := range headers {
			if i > 0 {
				mdBuf.WriteString(" | ")
			}
			value, exists := rowMap[header]
			if !exists {
				return "", fmt.Errorf("key '%s' not found in map", header)
			}
			mdBuf.WriteString(fmt.Sprintf("%v", value))
		}
		mdBuf.WriteString("\n")
	}

	return mdBuf.String(), nil
}

func (d *databaseTransactionImpl) rowMapToCSV(rowMaps []RowMap, headers []string) (string, error) {
	var csvBuf strings.Builder
	writer := csv.NewWriter(&csvBuf)

	if err := writer.Write(headers); err != nil {
		return "", fmt.Errorf("failed to write headers: %v", err)
	}

	for _, rowMap := range rowMaps {
		row := make([]string, len(headers))
		for i, header := range headers {
			value, exists := rowMap[header]
			if !exists {
				return "", fmt.Errorf("key '%s' not found in map", header)
			}
			row[i] = fmt.Sprintf("%v", value)
		}
		if err := writer.Write(row); err != nil {
			return "", fmt.Errorf("failed to write row: %v", err)
		}
	}

	writer.Flush()
	if err := writer.Error(); err != nil {
		return "", fmt.Errorf("error flushing CSV writer: %v", err)
	}

	return csvBuf.String(), nil
}

func (d *databaseTransactionImpl) doQueryContext(ctx context.Context, query string) ([]RowMap, Columns, error) {
	if d.executor == nil {
		return nil, nil, ErrTransactionHasBeenCommittedOrRolledBack
	}

	rows, err := d.executor.QueryContext(ctx, query)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return nil, nil, err
	}

	rowMaps := []RowMap{}
	for rows.Next() {
		// Create a slice of interface{}'s to hold each column value
		values := make([]interface{}, len(columns))

		// Create a slice of pointers to each value in values
		valuePtrs := make([]interface{}, len(columns))
		for i := range values {
			valuePtrs[i] = &values[i]
		}

		if err := rows.Scan(valuePtrs...); err != nil {
			return nil, nil, err
		}

		rowMap := make(map[string]interface{})
		for i, col := range columns {
			val := values[i]
			// Convert []byte to string for readability
			if b, ok := val.([]byte); ok {
				rowMap[col] = string(b)
			} else {
				rowMap[col] = val
			}
		}

		rowMaps = append(rowMaps, rowMap)
	}

	if err := rows.Err(); err != nil {
		return nil, nil, err
	}

	return rowMaps, columns, nil
}

func (d *databaseTransactionImpl) doExecContext(ctx context.Context, query string) error {
	if d.executor == nil {
		return ErrTransactionHasBeenCommittedOrRolledBack
	}
	_, err := d.executor.ExecContext(ctx, query)
	return err
}

func (d *databaseTransactionImpl) ExecContext(ctx context.Context, query string) error {
	return d.doExecContext(ctx, query)
}

func isNoActiveTransactionError(err error) bool {
	return err != nil && strings.Contains(err.Error(), "no transaction is active")
}

const embeddedTransactionCleanupTimeout = 5 * time.Second

func (d *databaseTransactionImpl) recoverPinnedTransaction(originalErr error) error {
	cleanupCtx, cancel := context.WithTimeout(context.Background(), embeddedTransactionCleanupTimeout)
	defer cancel()

	_, cleanupErr := d.conn.ExecContext(cleanupCtx, "ROLLBACK;")
	if cleanupErr == nil || isNoActiveTransactionError(cleanupErr) {
		return originalErr
	}

	return errors.Join(
		originalErr,
		fmt.Errorf("failed to clean up embedded transaction: %w", cleanupErr),
	)
}

func (d *databaseTransactionImpl) finish(err error) error {
	if d.conn != nil {
		cerr := d.conn.Close()
		if err == nil {
			err = cerr
		}
	}
	if d.db != nil {
		cerr := d.db.Close()
		if err == nil {
			err = cerr
		}
	}
	if d.embeddedDB != nil {
		cerr := d.embeddedDB.Close()
		if err == nil {
			err = cerr
		}
	}
	d.executor = nil
	d.conn = nil
	d.db = nil
	d.embeddedDB = nil
	return err
}

func (d *databaseTransactionImpl) Rollback(ctx context.Context) (err error) {
	if d.executor == nil {
		err = ErrTransactionHasBeenCommittedOrRolledBack
		return
	}

	defer func() {
		err = d.finish(err)
	}()

	err = d.doExecContext(ctx, "ROLLBACK;")
	if d.conn != nil && isNoActiveTransactionError(err) {
		err = nil
	} else if d.conn != nil && err != nil {
		err = d.recoverPinnedTransaction(err)
	}
	if err != nil {
		return
	}

	return
}

func (d *databaseTransactionImpl) Commit(ctx context.Context) (err error) {
	if d.executor == nil {
		err = ErrTransactionHasBeenCommittedOrRolledBack
		return
	}

	defer func() {
		err = d.finish(err)
	}()

	err = d.doExecContext(ctx, "COMMIT;")
	if d.conn != nil && isNoActiveTransactionError(err) {
		err = nil
	} else if d.conn != nil && err != nil {
		err = d.recoverPinnedTransaction(err)
	}
	if err != nil {
		return
	}

	return
}

// PrepareDatabase opens the shared handle for an embedded dialect. It is a
// no-op for server dialects.
func PrepareDatabase(config *Config) error {
	if config == nil {
		return errors.New("database config is nil")
	}
	dialect, err := NewDialect(config.DialectType)
	if err != nil {
		return err
	}
	embedded, ok := dialect.(EmbeddedDialect)
	if !ok {
		return nil
	}
	if err := config.Validate(); err != nil {
		return err
	}
	if config.embeddedDB != nil {
		return nil
	}
	database, err := embedded.OpenDatabase(*config)
	if err != nil {
		return err
	}
	config.embeddedDB = database
	return nil
}

// CloseDatabase closes the shared handle opened by PrepareDatabase, if any.
func CloseDatabase(config Config) error {
	if config.embeddedDB == nil {
		return nil
	}
	return config.embeddedDB.Close()
}

func newDB(dialect Dialect, config Config) (*sql.DB, error) {
	if err := dialect.ConfigureTLS(&config); err != nil {
		return nil, err
	}

	dsn := dialect.FormatDSN(config)

	db, err := sql.Open(dialect.DriverName(), dsn)
	if err != nil {
		return nil, err
	}

	if err := db.Ping(); err != nil {
		return nil, err
	}

	return db, nil
}
