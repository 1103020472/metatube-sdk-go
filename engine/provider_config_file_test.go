package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/1103020472/metatube-sdk-go/internal/envconfig"
	mt "github.com/1103020472/metatube-sdk-go/provider"
)

func TestProviderConfigFileRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "provider_configs.json")
	e := New(nil, WithProviderConfigFile(path))

	config := mt.NewEditableConfig()
	config.Set("cookie", "session=abc")
	config.Set("on_miss", "true")
	require.NoError(t, e.SetMovieProviderConfig("JavDB", config))

	info, err := os.Stat(path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" {
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}
	_, err = os.Stat(path + ".tmp")
	assert.True(t, os.IsNotExist(err), "temporary file should be renamed away")

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var stored map[string]map[string]string
	require.NoError(t, json.Unmarshal(raw, &stored))
	assert.Equal(t, "session=abc", stored["JavDB"]["cookie"])
	assert.Equal(t, "true", stored["JavDB"]["on_miss"])

	restored := New(nil, WithProviderConfigFile(path))
	got, ok := restored.GetMovieProviderConfig("JavDB")
	require.True(t, ok)
	cookie, err := got.GetString("cookie")
	require.NoError(t, err)
	assert.Equal(t, "session=abc", cookie)
	onMiss, err := got.GetBool("on_miss")
	require.NoError(t, err)
	assert.True(t, onMiss)
}

func TestProviderConfigFileRemovesDeletedKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "provider_configs.json")
	e := New(nil, WithProviderConfigFile(path))

	config := mt.NewEditableConfig()
	config.Set("cookie", "session=old")
	require.NoError(t, e.SetMovieProviderConfig("JavDB", config))

	// Mirror route/providerconfig.go: copy the current config, delete the
	// key, then push the remainder.
	current, ok := e.GetMovieProviderConfig("JavDB")
	require.True(t, ok)
	next := mt.NewEditableConfig()
	for key, value := range current.(mt.EditableConfig).Iterator() {
		next.Set(key, value)
	}
	next.Delete("cookie")
	require.NoError(t, e.SetMovieProviderConfig("JavDB", next))

	restored := New(nil, WithProviderConfigFile(path))
	_, ok = restored.GetMovieProviderConfig("JavDB")
	assert.False(t, ok)
}

func TestProviderConfigFileIgnoresMalformedFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "provider_configs.json")
	require.NoError(t, os.WriteFile(path, []byte("{not json"), 0o600))

	e := New(nil, WithProviderConfigFile(path))
	_, ok := e.GetMovieProviderConfig("JavDB")
	assert.False(t, ok)
}

func TestProviderConfigFileSkipsUnknownProvider(t *testing.T) {
	path := filepath.Join(t.TempDir(), "provider_configs.json")
	data := `{"Nope":{"cookie":"x"},"JavDB":{"on_miss":"true"}}`
	require.NoError(t, os.WriteFile(path, []byte(data), 0o600))

	e := New(nil, WithProviderConfigFile(path))
	config, ok := e.GetMovieProviderConfig("JavDB")
	require.True(t, ok)
	onMiss, err := config.GetBool("on_miss")
	require.NoError(t, err)
	assert.True(t, onMiss)
}

func TestProviderConfigFileSkipsEnvValues(t *testing.T) {
	path := filepath.Join(t.TempDir(), "provider_configs.json")
	envConfig := mt.NewEditableConfig()
	envConfig.Set("proxy", "http://127.0.0.1:7890")

	e := New(nil, WithMovieProviderConfig("JavDB", envConfig), WithProviderConfigFile(path))
	pushRuntimeConfig(t, e, "JavDB", map[string]string{"cookie": "session=abc"})

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var stored map[string]map[string]string
	require.NoError(t, json.Unmarshal(raw, &stored))
	assert.Equal(t, map[string]string{"cookie": "session=abc"}, stored["JavDB"])

	restored := New(nil,
		WithMovieProviderConfig("JavDB", envConfig),
		WithProviderConfigFile(path))
	got, ok := restored.GetMovieProviderConfig("JavDB")
	require.True(t, ok)
	proxy, err := got.GetString("proxy")
	require.NoError(t, err)
	assert.Equal(t, "http://127.0.0.1:7890", proxy)
	cookie, err := got.GetString("cookie")
	require.NoError(t, err)
	assert.Equal(t, "session=abc", cookie)
}

func TestProviderConfigFileSkipsUpperCaseEnvKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "provider_configs.json")
	envConfig := envconfig.NewConfig()
	envConfig.Set("PRIORITY", "980")

	e := New(nil, WithMovieProviderConfig("JavDB", envConfig), WithProviderConfigFile(path))
	// The HTTP route starts from the merged config, so the runtime snapshot
	// contains the uppercase env key next to the lowercase runtime keys.
	pushRuntimeConfig(t, e, "JavDB", map[string]string{"cookie": "session=abc"})

	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	var stored map[string]map[string]string
	require.NoError(t, json.Unmarshal(raw, &stored))
	assert.Equal(t, map[string]string{"cookie": "session=abc"}, stored["JavDB"])
}

// pushRuntimeConfig mirrors route/providerconfig.go: copy the current merged
// config, apply the updates, then push the result back to the engine.
func pushRuntimeConfig(t *testing.T, e *Engine, provider string, updates map[string]string) {
	t.Helper()
	current, ok := e.GetMovieProviderConfig(provider)
	require.True(t, ok)
	next := mt.NewEditableConfig()
	for key, value := range current.(mt.EditableConfig).Iterator() {
		next.Set(key, value)
	}
	for key, value := range updates {
		next.Set(key, value)
	}
	require.NoError(t, e.SetMovieProviderConfig(provider, next))
}
