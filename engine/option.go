package engine

import (
	"time"

	mt "github.com/1103020472/metatube-sdk-go/provider"
)

type Option func(*Engine)

func WithEngineName(name string) Option {
	return func(e *Engine) {
		e.name = name
	}
}

func WithRequestTimeout(timeout time.Duration) Option {
	return func(e *Engine) {
		e.timeout = timeout
	}
}

func WithActorProviderConfig(name string, config mt.Config) Option {
	return func(e *Engine) {
		e.actorProviderConfigs.Set(name, config)
	}
}

func WithMovieProviderConfig(name string, config mt.Config) Option {
	return func(e *Engine) {
		e.movieProviderConfigs.Set(name, config)
	}
}

// WithProviderConfigFile enables persistence of runtime movie provider
// configs (e.g. the JavDB cookie and on_miss switch) to a JSON file.
// The file is loaded on startup so clients do not have to push the same
// values again after every restart. An empty path disables persistence.
func WithProviderConfigFile(path string) Option {
	return func(e *Engine) {
		e.providerConfigFile = path
	}
}
