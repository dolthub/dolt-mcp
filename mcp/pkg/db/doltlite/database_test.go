//go:build doltlite

package doltlite

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/dolthub/dolt-mcp/mcp/pkg/db"
)

func newPreparedDoltLiteTestConfig(t *testing.T) db.Config {
	t.Helper()
	config := db.Config{
		DialectType: db.DialectDoltLite,
		Path:        t.TempDir() + "/database.db",
		BusyTimeout: DefaultBusyTimeout,
	}
	require.NoError(t, db.PrepareDatabase(&config))
	t.Cleanup(func() { require.NoError(t, db.CloseDatabase(config)) })
	return config
}

func TestDoltLiteCanceledTransactionDoesNotBlockNextOperation(t *testing.T) {
	config := newPreparedDoltLiteTestConfig(t)

	finishers := []struct {
		name   string
		finish func(db.DatabaseTransaction, context.Context) error
	}{
		{name: "rollback", finish: func(tx db.DatabaseTransaction, ctx context.Context) error {
			return tx.Rollback(ctx)
		}},
		{name: "commit", finish: func(tx db.DatabaseTransaction, ctx context.Context) error {
			return tx.Commit(ctx)
		}},
	}

	for _, test := range finishers {
		t.Run(test.name, func(t *testing.T) {
			tx, err := db.NewDatabaseTransaction(context.Background(), config)
			require.NoError(t, err)

			canceledCtx, cancel := context.WithCancel(context.Background())
			cancel()
			finishErr := test.finish(tx, canceledCtx)
			if finishErr != nil {
				require.ErrorIs(t, finishErr, context.Canceled)
			}

			next, err := db.NewDatabaseTransaction(context.Background(), config)
			require.NoError(t, err)
			require.NoError(t, next.Rollback(context.Background()))
		})
	}
}

func TestDoltLiteTransactionsUseIndependentHandles(t *testing.T) {
	config := newPreparedDoltLiteTestConfig(t)

	first, err := db.NewDatabaseTransaction(context.Background(), config)
	require.NoError(t, err)
	t.Cleanup(func() {
		if first != nil {
			_ = first.Rollback(context.Background())
		}
	})

	type transactionResult struct {
		tx  db.DatabaseTransaction
		err error
	}
	secondResult := make(chan transactionResult, 1)
	go func() {
		tx, txErr := db.NewDatabaseTransaction(context.Background(), config)
		secondResult <- transactionResult{tx: tx, err: txErr}
	}()

	var second db.DatabaseTransaction
	select {
	case result := <-secondResult:
		require.NoError(t, result.err)
		second = result.tx
	case <-time.After(2 * time.Second):
		t.Fatal("second DoltLite transaction blocked behind the first")
	}
	require.NoError(t, second.Rollback(context.Background()))
	require.NoError(t, first.Rollback(context.Background()))
	first = nil
}

func TestDoltLiteBusyTimeout(t *testing.T) {
	config := newPreparedDoltLiteTestConfig(t)
	config.BusyTimeout = 1234 * time.Millisecond

	tx, err := db.NewDatabaseTransaction(context.Background(), config)
	require.NoError(t, err)
	result, err := tx.QueryContext(context.Background(), "PRAGMA busy_timeout;", db.ResultFormatCSV)
	require.NoError(t, err)
	require.Equal(t, "timeout\n1234\n", result)
	require.NoError(t, tx.Rollback(context.Background()))
}

func TestDoltLiteCoordinatesConcurrentWriters(t *testing.T) {
	config := newPreparedDoltLiteTestConfig(t)
	ctx := context.Background()

	setup, err := db.NewDatabaseTransaction(ctx, config)
	require.NoError(t, err)
	require.NoError(t, setup.ExecContext(ctx, "CREATE TABLE concurrent_writes (id INTEGER PRIMARY KEY);"))
	require.NoError(t, setup.Commit(ctx))

	first, err := db.NewDatabaseTransaction(ctx, config)
	require.NoError(t, err)
	require.NoError(t, first.ExecContext(ctx, "INSERT INTO concurrent_writes VALUES (1);"))

	second, err := db.NewDatabaseTransaction(ctx, config)
	require.NoError(t, err)
	secondWrite := make(chan error, 1)
	secondStarted := make(chan struct{})
	go func() {
		close(secondStarted)
		secondWrite <- second.ExecContext(ctx, "INSERT INTO concurrent_writes VALUES (2);")
	}()

	require.Eventually(t, func() bool {
		select {
		case <-secondStarted:
			return true
		default:
			return false
		}
	}, time.Second, 10*time.Millisecond)
	require.NoError(t, first.Commit(ctx))
	var secondErr error
	require.Eventually(t, func() bool {
		select {
		case secondErr = <-secondWrite:
			return true
		default:
			return false
		}
	}, 2*time.Second, 10*time.Millisecond)
	require.NoError(t, secondErr)
	require.NoError(t, second.Commit(ctx))

	verify, err := db.NewDatabaseTransaction(ctx, config)
	require.NoError(t, err)
	result, err := verify.QueryContext(ctx, "SELECT count(*) AS count FROM concurrent_writes;", db.ResultFormatCSV)
	require.NoError(t, err)
	require.Equal(t, "count\n2\n", result)
	require.NoError(t, verify.Rollback(ctx))
}
