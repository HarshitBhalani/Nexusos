// Package migrations embeds the SQL migrations so every binary knows the
// schema version it expects.
package migrations

import (
	"embed"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
)

//go:embed *.sql
var FS embed.FS

var fileVersion = regexp.MustCompile(`^(\d+)_[a-z0-9_]+\.(up|down)\.sql$`)

// LatestVersion returns the highest migration version embedded in the binary.
func LatestVersion() (uint, error) {
	entries, err := fs.ReadDir(FS, ".")
	if err != nil {
		return 0, err
	}
	var latest uint64
	for _, e := range entries {
		m := fileVersion.FindStringSubmatch(e.Name())
		if m == nil {
			return 0, fmt.Errorf("unexpected migration file name %q", e.Name())
		}
		v, err := strconv.ParseUint(m[1], 10, 32)
		if err != nil {
			return 0, err
		}
		latest = max(latest, v)
	}
	return uint(latest), nil
}
