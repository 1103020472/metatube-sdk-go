package engine

import (
	"log"
	"os"
	"strings"

	"github.com/1103020472/metatube-sdk-go/common/fetch"
	mt "github.com/1103020472/metatube-sdk-go/provider"
)

func (e *Engine) init() *Engine {
	e.initLogger()
	e.initFetcher()
	e.initActorProviders()
	e.initMovieProviders()
	e.loadProviderConfigFile()
	return e
}

func (e *Engine) initLogger() {
	e.logger = log.New(os.Stdout, "[ENGINE]\u0020", log.LstdFlags|log.Llongfile)
}

func (e *Engine) initFetcher() {
	e.fetcher = fetch.Default(&fetch.Config{Timeout: e.timeout})
}

// initActorProviders initializes actor providers.
func (e *Engine) initActorProviders() {
	for name, factory := range mt.RangeActorFactory {
		provider := factory()

		if s, ok := provider.(mt.RequestTimeoutSetter); ok {
			s.SetRequestTimeout(e.timeout /* global timeout */)
		}

		if config, hasConfig := e.actorProviderConfigs.Get(name); hasConfig {
			e.applyProviderConfig("actor", provider, config)
		}

		if provider.Priority() <= 0 {
			e.logger.Printf("Disable actor provider: %s", provider.Name())
			continue
		}

		// Add actor provider by name.
		e.actorProviders.Set(name, provider)
		// Add actor provider by host.
		e.addActorHost(provider.URL().Hostname(), provider)
		// Add any extra hosts declared by the provider.
		if hp, ok := provider.(mt.ExtraHostsProvider); ok {
			for _, extraHost := range hp.ExtraHosts() {
				e.addActorHost(strings.ToLower(strings.TrimSpace(extraHost)), provider)
			}
		}
	}
}

// addActorHost registers an actor provider under the given host.
func (e *Engine) addActorHost(host string, provider mt.ActorProvider) {
	e.actorHostProviders.Set(host,
		append(e.actorHostProviders.
			GetOrDefault(host, nil), provider))
}

// initMovieProviders initializes movie providers.
func (e *Engine) initMovieProviders() {
	// Snapshot env-based configs before any runtime update so that
	// GetMovieProviderConfig can always fall back to them.
	for name, config := range e.movieProviderConfigs.Iterator() {
		snapshot := mt.NewEditableConfig()
		if editable, ok := config.(mt.EditableConfig); ok {
			for k, v := range editable.Iterator() {
				snapshot.Set(k, v)
			}
		}
		e.initMovieProviderConfigs.Set(name, snapshot)
	}
	for name, factory := range mt.RangeMovieFactory {
		provider := factory()

		if s, ok := provider.(mt.RequestTimeoutSetter); ok {
			s.SetRequestTimeout(e.timeout /* global timeout */)
		}

		if config, hasConfig := e.movieProviderConfigs.Get(name); hasConfig {
			e.applyProviderConfig("movie", provider, config)
		}

		if provider.Priority() <= 0 {
			e.logger.Printf("Disable movie provider: %s", provider.Name())
			continue
		}

		// Add movie provider by name.
		e.movieProviders.Set(name, provider)
		// Add movie provider by host.
		host := provider.URL().Hostname()
		e.movieHostProviders.Set(host,
			append(e.movieHostProviders.
				GetOrDefault(host, nil), provider))
	}
	// Providers are all registered now, wire the fallbacks between them.
	e.initActorFallbacks()
	e.initInfoFallbacks()
}

// initActorFallbacks wires the actor fallbacks between movie providers, e.g.
// FANZA borrows the actor list from JavDB when neither FANZA nor av-wiki knows
// the actress of a movie.
//
// Providers are looked up by name so that they stay decoupled from each other,
// and the fallback is the very instance configured by the engine above, so the
// cookie / proxy / timeout settings of that provider keep working.
func (e *Engine) initActorFallbacks() {
	const (
		consumerProviderName = "FANZA"
		fallbackProviderName = "JavDB"
	)

	consumer, ok := e.movieProviders.Get(consumerProviderName)
	if !ok {
		return
	}
	setter, ok := consumer.(mt.ActorFallbackSetter)
	if !ok {
		return
	}

	fallback, ok := e.movieProviders.Get(fallbackProviderName)
	if !ok {
		e.logger.Printf("%s actor fallback disabled: %s provider not found",
			consumerProviderName, fallbackProviderName)
		return
	}
	numberProvider, ok := fallback.(mt.MovieNumberProvider)
	if !ok {
		return
	}

	setter.SetActorFallbackProvider(numberProvider)
	e.logger.Printf("Set %s actor fallback provider: %s",
		consumerProviderName, fallbackProviderName)
}

// initInfoFallbacks wires field-level fallbacks between movie providers, e.g.
// JavDB fills summary and preview video from JAV321 because JavDB does not
// publish those fields.
func (e *Engine) initInfoFallbacks() {
	const (
		consumerProviderName = "JavDB"
		fallbackProviderName = "JAV321"
	)

	consumer, ok := e.movieProviders.Get(consumerProviderName)
	if !ok {
		return
	}
	setter, ok := consumer.(mt.InfoFallbackSetter)
	if !ok {
		return
	}

	fallback, ok := e.movieProviders.Get(fallbackProviderName)
	if !ok {
		e.logger.Printf("%s info fallback disabled: %s provider not found",
			consumerProviderName, fallbackProviderName)
		return
	}
	numberProvider, ok := fallback.(mt.MovieNumberProvider)
	if !ok {
		return
	}

	setter.SetInfoFallbackProvider(numberProvider)
	e.logger.Printf("Set %s info fallback provider: %s",
		consumerProviderName, fallbackProviderName)
}

func (e *Engine) applyProviderConfig(providerType string, provider mt.Provider, config mt.Config) {
	const (
		proxyConfigKey    = "proxy"
		priorityConfigKey = "priority"
		timeoutConfigKey  = "timeout"
	)

	// Apply overridden priority.
	if config.Has(priorityConfigKey) {
		if v, err := config.GetFloat64(priorityConfigKey); err == nil {
			e.logger.Printf("Override %s provider priority: %s=%.2f", providerType, provider.Name(), v)
			provider.SetPriority(v)
		}
	}

	// Apply overridden proxy.
	if s, ok := provider.(mt.ProxySetter); ok && config.Has(proxyConfigKey) {
		if v, err := config.GetString(proxyConfigKey); err == nil {
			if err := s.SetProxy(v); err != nil {
				e.logger.Fatalf("Set proxy for %s provider '%s' error: %v", providerType, provider.Name(), v)
			}
			e.logger.Printf("Override %s provider proxy: %s=%s", providerType, provider.Name(), v)
		}
	}

	// Apply request timeout.
	if s, ok := provider.(mt.RequestTimeoutSetter); ok && config.Has(timeoutConfigKey) {
		if v, err := config.GetDuration(timeoutConfigKey); err == nil {
			e.logger.Printf("Override %s provider request timeout: %s=%s", providerType, provider.Name(), v)
			s.SetRequestTimeout(v)
		}
	}

	// Apply full config.
	if s, ok := provider.(mt.ConfigSetter); ok {
		if err := s.SetConfig(config); err != nil {
			e.logger.Fatalf("Set %s provider config for %s: %v", providerType, provider.Name(), err)
		}
	}
}
