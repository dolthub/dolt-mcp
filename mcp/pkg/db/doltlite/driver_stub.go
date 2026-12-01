//go:build !doltlite

package doltlite

import "errors"

// ErrNotSupported is returned when a DoltLite database is opened from a
// binary compiled without the "doltlite" build tag.
var ErrNotSupported = errors.New(
	"this binary was built without DoltLite support; rebuild with -tags \"doltlite libsqlite3\" and link against libdoltlite (see README)",
)

func registerDriver() error {
	return ErrNotSupported
}
