package engine

import (
	"io"
	"log"
	"net/url"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"

	"github.com/1103020472/metatube-sdk-go/collection/maps"
	"github.com/1103020472/metatube-sdk-go/model"
	mt "github.com/1103020472/metatube-sdk-go/provider"
)

type stubMovieProvider struct {
	name    string
	results []*model.MovieSearchResult
	err     error
	calls   int
}

func (p *stubMovieProvider) Name() string           { return p.name }
func (p *stubMovieProvider) Priority() float64      { return 1 }
func (p *stubMovieProvider) SetPriority(float64)    {}
func (p *stubMovieProvider) Language() language.Tag { return language.Japanese }
func (p *stubMovieProvider) URL() *url.URL          { return &url.URL{} }

func (p *stubMovieProvider) NormalizeMovieID(id string) string { return id }
func (p *stubMovieProvider) ParseMovieIDFromURL(string) (string, error) {
	return "", mt.ErrInvalidURL
}
func (p *stubMovieProvider) GetMovieInfoByID(string) (*model.MovieInfo, error) {
	return nil, mt.ErrInfoNotFound
}
func (p *stubMovieProvider) GetMovieInfoByURL(string) (*model.MovieInfo, error) {
	return nil, mt.ErrInfoNotFound
}
func (p *stubMovieProvider) SearchMovie(string) ([]*model.MovieSearchResult, error) {
	p.calls++
	return p.results, p.err
}
func (p *stubMovieProvider) NormalizeMovieKeyword(keyword string) string { return keyword }

// stubDeferredMovieProvider implements mt.DeferredSearcher.
type stubDeferredMovieProvider struct {
	stubMovieProvider
}

func (p *stubDeferredMovieProvider) DeferredByDefault() bool { return true }

func validMovieResult(provider, number string) *model.MovieSearchResult {
	return &model.MovieSearchResult{
		ID:       provider + "-" + number,
		Number:   number,
		Title:    "title " + number,
		Provider: provider,
		Homepage: "https://example.com/" + provider + "/" + number,
	}
}

func newOnMissTestEngine(providers ...mt.MovieProvider) *Engine {
	engine := &Engine{
		logger:                   log.New(io.Discard, "", 0),
		movieProviders:           maps.NewCaseInsensitiveMap[mt.MovieProvider](),
		movieProviderConfigs:     maps.NewCaseInsensitiveMap[mt.Config](),
		initMovieProviderConfigs: maps.NewCaseInsensitiveMap[mt.Config](),
	}
	for _, provider := range providers {
		engine.movieProviders.Set(provider.Name(), provider)
	}
	return engine
}

func TestSearchMovieAllSkipsOnMissOnExactMatch(t *testing.T) {
	primary := &stubMovieProvider{
		name:    "FANZA",
		results: []*model.MovieSearchResult{validMovieResult("FANZA", "SSIS-001")},
	}
	deferred := &stubDeferredMovieProvider{stubMovieProvider{
		name:    "JavDB",
		results: []*model.MovieSearchResult{validMovieResult("JavDB", "SSIS-001")},
	}}
	engine := newOnMissTestEngine(primary, deferred)

	results, err := engine.searchMovieAll("SSIS-001")
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "FANZA", results[0].Provider)
	assert.Equal(t, 0, deferred.calls, "JavDB must not be queried on an exact match")
	assert.Equal(t, 1, primary.calls)
}

func TestSearchMovieAllTriggersOnMissWithoutExactMatch(t *testing.T) {
	primary := &stubMovieProvider{
		name:    "FANZA",
		results: []*model.MovieSearchResult{validMovieResult("FANZA", "SSIS-999")},
	}
	deferred := &stubDeferredMovieProvider{stubMovieProvider{
		name:    "JavDB",
		results: []*model.MovieSearchResult{validMovieResult("JavDB", "SSIS-001")},
	}}
	engine := newOnMissTestEngine(primary, deferred)

	results, err := engine.searchMovieAll("SSIS-001")
	require.NoError(t, err)
	require.Len(t, results, 2)
	assert.Equal(t, 1, deferred.calls)
}

func TestSearchMovieAllTriggersOnMissWhenPrimaryErrors(t *testing.T) {
	primary := &stubMovieProvider{name: "FANZA", err: mt.ErrInfoNotFound}
	deferred := &stubDeferredMovieProvider{stubMovieProvider{
		name:    "JavDB",
		results: []*model.MovieSearchResult{validMovieResult("JavDB", "FC2-3060957")},
	}}
	engine := newOnMissTestEngine(primary, deferred)

	results, err := engine.searchMovieAll("FC2-3060957")
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, 1, deferred.calls, "a miss must fall back to JavDB")
}

func TestSearchMovieAllSkipsJavDBOnJavdbPrimaryExactMatch(t *testing.T) {
	for _, name := range javdbPrimaryProviders {
		t.Run(name, func(t *testing.T) {
			primary := &stubMovieProvider{
				name:    name,
				results: []*model.MovieSearchResult{validMovieResult(name, "ADN-023")},
			}
			deferred := &stubDeferredMovieProvider{stubMovieProvider{
				name:    "JavDB",
				results: []*model.MovieSearchResult{validMovieResult("JavDB", "ADN-023")},
			}}
			engine := newOnMissTestEngine(primary, deferred)

			results, err := engine.searchMovieAll("ADN-023")
			require.NoError(t, err)
			require.Len(t, results, 1)
			assert.Equal(t, name, results[0].Provider)
			assert.Equal(t, 0, deferred.calls, "a JavDB primary source exact match must suppress JavDB")
		})
	}
}

func TestSearchMovieAllJavDBNotSkippedByNonJavdbPrimaryExactMatch(t *testing.T) {
	fanza := &stubMovieProvider{
		name: "FANZA",
		results: []*model.MovieSearchResult{
			validMovieResult("FANZA", "MADN-023"),
			validMovieResult("FANZA", "ADN-230"),
		},
	}
	jav321 := &stubMovieProvider{
		name:    "JAV321",
		results: []*model.MovieSearchResult{validMovieResult("JAV321", "ADN-023")},
	}
	javbus := &stubMovieProvider{
		name:    "JavBus",
		results: []*model.MovieSearchResult{validMovieResult("JavBus", "ADN-023")},
	}
	deferred := &stubDeferredMovieProvider{stubMovieProvider{
		name:    "JavDB",
		results: []*model.MovieSearchResult{validMovieResult("JavDB", "ADN-023")},
	}}
	engine := newOnMissTestEngine(fanza, jav321, javbus, deferred)

	results, err := engine.searchMovieAll("ADN-023")
	require.NoError(t, err)
	require.Len(t, results, 5)
	assert.Equal(t, 1, deferred.calls, "JAV321/JavBus exact matches must not suppress the JavDB fallback")

	var hasJavDB bool
	for _, result := range results {
		if result.Provider == "JavDB" {
			hasJavDB = true
			break
		}
	}
	assert.True(t, hasJavDB, "JavDB fallback results must be included")
}

func TestSearchMovieAllExactMatchToleratesVRLabel(t *testing.T) {
	primary := &stubMovieProvider{
		name:    "FANZA",
		results: []*model.MovieSearchResult{validMovieResult("FANZA", "DSVR-123")},
	}
	deferred := &stubDeferredMovieProvider{stubMovieProvider{
		name:    "JavDB",
		results: []*model.MovieSearchResult{validMovieResult("JavDB", "DSVR-123")},
	}}
	engine := newOnMissTestEngine(primary, deferred)

	_, err := engine.searchMovieAll("3DSVR00123")
	require.NoError(t, err)
	assert.Equal(t, 0, deferred.calls, "3DSVR00123 and DSVR-123 are the same number")
}

func TestSearchMovieAllOnMissConfigOverride(t *testing.T) {
	t.Run("DisableDefaultOnMiss", func(t *testing.T) {
		primary := &stubMovieProvider{
			name:    "FANZA",
			results: []*model.MovieSearchResult{validMovieResult("FANZA", "SSIS-001")},
		}
		deferred := &stubDeferredMovieProvider{stubMovieProvider{
			name:    "JavDB",
			results: []*model.MovieSearchResult{validMovieResult("JavDB", "SSIS-001")},
		}}
		engine := newOnMissTestEngine(primary, deferred)
		config := mt.NewEditableConfig()
		config.Set("on_miss", "false")
		engine.movieProviderConfigs.Set("JavDB", config)

		_, err := engine.searchMovieAll("SSIS-001")
		require.NoError(t, err)
		assert.Equal(t, 1, deferred.calls, "on_miss=false searches JavDB in the first phase")
	})

	t.Run("EnableOnMissExplicitly", func(t *testing.T) {
		primary := &stubMovieProvider{
			name:    "FANZA",
			results: []*model.MovieSearchResult{validMovieResult("FANZA", "SSIS-001")},
		}
		secondary := &stubMovieProvider{
			name:    "JAV321",
			results: []*model.MovieSearchResult{validMovieResult("JAV321", "SSIS-001")},
		}
		engine := newOnMissTestEngine(primary, secondary)
		config := mt.NewEditableConfig()
		config.Set("on_miss", "true")
		engine.movieProviderConfigs.Set("JAV321", config)

		results, err := engine.searchMovieAll("SSIS-001")
		require.NoError(t, err)
		require.Len(t, results, 1)
		assert.Equal(t, 0, secondary.calls, "on_miss=true defers any provider")
	})
}
