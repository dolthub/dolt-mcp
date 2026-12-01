//go:build doltlite

package doltlite

import (
	"database/sql"
	"sync"

	sqlite3 "github.com/mattn/go-sqlite3"
)

var registerDriverOnce sync.Once

func registerDriver() error {
	registerDriverOnce.Do(func() {
		sql.Register(driverName, &sqlite3.SQLiteDriver{})
	})
	return nil
}
