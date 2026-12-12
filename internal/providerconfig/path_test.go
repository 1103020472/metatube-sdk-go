package providerconfig

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPathFromDSN(t *testing.T) {
	nextTo := func(dir string) string {
		return filepath.Join(dir, DefaultFileName)
	}

	tests := []struct {
		dsn  string
		want string
	}{
		{"/config/metatube.db", nextTo("/config")},
		{"file:/config/metatube.db?cache=shared", nextTo("/config")},
		{"file:/config/metatube.db?_pragma=busy_timeout(5000)", nextTo("/config")},
		{"metatube.db", nextTo(".")},
		{"", ""},
		{"   ", ""},
		{"file::memory:?cache=shared", ""},
		{"postgres://user:pass@localhost:5432/metatube", ""},
		{"host=localhost user=postgres dbname=metatube", ""},
	}

	for _, tt := range tests {
		assert.Equal(t, tt.want, PathFromDSN(tt.dsn), "dsn=%q", tt.dsn)
	}
}
