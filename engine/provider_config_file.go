package engine

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	mt "github.com/1103020472/metatube-sdk-go/provider"
)

// loadProviderConfigFile restores runtime movie provider configs from disk.
// A missing file is normal (first start); a malformed file is ignored so that
// a broken file never prevents the server from booting.
func (e *Engine) loadProviderConfigFile() {
	if e.providerConfigFile == "" {
		return
	}

	data, err := os.ReadFile(e.providerConfigFile)
	if err != nil {
		if !os.IsNotExist(err) {
			e.logger.Printf("Read provider config file %s: %v", e.providerConfigFile, err)
		}
		return
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return
	}

	var stored map[string]map[string]string
	if err := json.Unmarshal(data, &stored); err != nil {
		e.logger.Printf("Ignore malformed provider config file %s: %v", e.providerConfigFile, err)
		return
	}

	names := make([]string, 0, len(stored))
	for name := range stored {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		values := stored[name]
		if len(values) == 0 {
			continue
		}
		config := mt.NewEditableConfig()
		for key, value := range values {
			config.Set(strings.ToLower(key), value)
		}
		if err := e.applyMovieProviderConfig(name, config); err != nil {
			if errors.Is(err, mt.ErrProviderNotFound) {
				e.logger.Printf("Skip persisted config for unknown provider: %s", name)
				continue
			}
			e.logger.Printf("Apply persisted config for %s: %v", name, err)
			continue
		}
		e.logger.Printf("Restore movie provider config: %s (%d keys)", name, len(values))
	}
}

// writeProviderConfigFile persists the current runtime movie provider configs.
// The caller must hold providerConfigFileMu.
func (e *Engine) writeProviderConfigFile() {
	path := e.providerConfigFile
	if path == "" {
		return
	}

	configs := e.movieProviderConfigsForPersistence()
	data, err := json.Marshal(configs)
	if err != nil {
		e.logger.Printf("Encode provider config file %s: %v", path, err)
		return
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		e.logger.Printf("Create provider config dir %s: %v", dir, err)
		return
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		e.logger.Printf("Write provider config file %s: %v", tmp, err)
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		e.logger.Printf("Replace provider config file %s: %v", path, err)
		return
	}
	e.logger.Printf("Persist movie provider config: %d provider(s) -> %s", len(configs), path)
}

// movieProviderConfigsForPersistence returns runtime configs without keys that
// still equal their env-derived value, so env-only settings (e.g. a compose
// proxy) are not duplicated into the file. A provider with no runtime-only
// keys is omitted entirely.
func (e *Engine) movieProviderConfigsForPersistence() map[string]map[string]string {
	result := make(map[string]map[string]string)
	for name, config := range e.movieProviderConfigs.Iterator() {
		editable, ok := config.(mt.EditableConfig)
		if !ok {
			continue
		}
		envConfig, _ := e.initMovieProviderConfigs.Get(name)
		envValues := lowerCaseConfigValues(envConfig)

		values := make(map[string]string)
		for key, value := range editable.Iterator() {
			key = strings.ToLower(key)
			if envValue, ok := envValues[key]; ok && envValue == value {
				continue
			}
			values[key] = value
		}
		if len(values) > 0 {
			result[name] = values
		}
	}
	return result
}

// lowerCaseConfigValues flattens a config into lowercase keys so env-derived
// values (whose keys stay uppercase, e.g. "PRIORITY") can be compared with
// runtime keys case-insensitively.
func lowerCaseConfigValues(config mt.Config) map[string]string {
	values := make(map[string]string)
	if config == nil {
		return values
	}
	editable, ok := config.(mt.EditableConfig)
	if !ok {
		return values
	}
	for key, value := range editable.Iterator() {
		values[strings.ToLower(key)] = value
	}
	return values
}
