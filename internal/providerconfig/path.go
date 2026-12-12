package providerconfig

import (
	"path/filepath"
	"regexp"
	"strings"
)

// DefaultFileName is used when the sqlite database lives in a directory and
// no explicit provider config file was configured.
const DefaultFileName = "provider_configs.json"

// PathFromDSN returns the default provider config file path for a sqlite DSN:
// provider_configs.json next to the database file. Non-sqlite (postgres) and
// in-memory databases disable persistence by returning an empty path.
func PathFromDSN(dsn string) string {
	dsn = strings.TrimSpace(dsn)
	if dsn == "" || strings.Contains(dsn, ":memory:") {
		return ""
	}
	// Keep in sync with database.Open's postgres detection.
	if regexp.MustCompile(`^postgres(ql)?://`).MatchString(dsn) ||
		len(strings.Fields(dsn)) >= 3 {
		return ""
	}

	path := strings.TrimPrefix(dsn, "file:")
	if i := strings.IndexByte(path, '?'); i >= 0 {
		path = path[:i]
	}
	path = strings.TrimSpace(path)
	if path == "" || path == ":memory:" {
		return ""
	}
	return filepath.Join(filepath.Dir(path), DefaultFileName)
}
