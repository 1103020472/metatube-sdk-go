package engine

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm/clause"

	"github.com/1103020472/metatube-sdk-go/collection/sets"
	"github.com/1103020472/metatube-sdk-go/collection/slices"
	"github.com/1103020472/metatube-sdk-go/common/comparer"
	"github.com/1103020472/metatube-sdk-go/common/number"
	"github.com/1103020472/metatube-sdk-go/engine/providerid"
	"github.com/1103020472/metatube-sdk-go/model"
	mt "github.com/1103020472/metatube-sdk-go/provider"
)

func (e *Engine) searchMovieFromDB(keyword string, provider mt.MovieProvider, all bool) (results []*model.MovieSearchResult, err error) {
	var infos []*model.MovieInfo
	tx := e.db.
		// Note: keyword might be an ID or just a regular number, so we should
		// query both of them for best match. Also, case should not matter.
		Where("number = ? COLLATE NOCASE", keyword).
		Or("id = ? COLLATE NOCASE", keyword)
	if all {
		err = tx.Find(&infos).Error
	} else {
		err = e.db.
			Where("provider = ?", provider.Name()).
			Where(tx).
			Find(&infos).Error
	}
	if err == nil {
		for _, info := range infos {
			if !info.IsValid() {
				// normally it is valid, but just in case.
				continue
			}
			results = append(results, info.ToSearchResult())
		}
	}
	return
}

func (e *Engine) searchMovie(keyword string, provider mt.MovieProvider, fallback bool) (results []*model.MovieSearchResult, err error) {
	// Regular keyword searching.
	if searcher, ok := provider.(mt.MovieSearcher); ok {
		if keyword = searcher.NormalizeMovieKeyword(keyword); keyword == "" {
			return nil, mt.ErrInvalidKeyword
		}
		if fallback {
			defer func() {
				if innerResults, innerErr := e.searchMovieFromDB(keyword, provider, false);
				// ignore DB query error.
				innerErr == nil && len(innerResults) > 0 {
					// overwrite error.
					err = nil
					// update results.
					msr := sets.NewOrderedSetWithHash(func(v *model.MovieSearchResult) string { return v.Provider + v.ID })
					msr.Add(results...)
					msr.Add(innerResults...)
					results = msr.AsSlice()
				}
			}()
		}
		return searcher.SearchMovie(keyword)
	}
	// Fallback to movie info querying.
	info, err := e.getMovieInfoByProviderID(provider, keyword, true)
	if err != nil {
		return nil, err
	}
	return []*model.MovieSearchResult{info.ToSearchResult()}, nil
}

func (e *Engine) SearchMovie(keyword, name string, fallback bool) ([]*model.MovieSearchResult, error) {
	if keyword = number.Trim(keyword); keyword == "" {
		return nil, mt.ErrInvalidKeyword
	}
	provider, err := e.GetMovieProviderByName(name)
	if err != nil {
		return nil, err
	}
	return e.searchMovie(keyword, provider, fallback)
}

type movieSearchResponse struct {
	Results   []*model.MovieSearchResult
	Error     error
	Provider  mt.MovieProvider
	StartTime time.Time
	EndTime   time.Time
}

// searchMovieProviders searches the given providers concurrently and returns
// the merged results plus one log fragment per provider.
func (e *Engine) searchMovieProviders(keyword string, providers []mt.MovieProvider) (
	results []*model.MovieSearchResult, logParts []string) {
	if len(providers) == 0 {
		return nil, nil
	}

	respCh := make(chan movieSearchResponse)
	var wg sync.WaitGroup
	for _, provider := range providers {
		wg.Add(1)
		// Goroutine started time.
		startTime := time.Now()
		// Async searching.
		go func(provider mt.MovieProvider) {
			defer wg.Done()
			innerResults, innerErr := e.searchMovie(keyword, provider, false)
			respCh <- movieSearchResponse{
				Results:   innerResults,
				Error:     innerErr,
				Provider:  provider,
				StartTime: startTime,
				EndTime:   time.Now(),
			}
		}(provider)
	}
	go func() {
		wg.Wait()
		// notify when all searching tasks done.
		close(respCh)
	}()

	for resp := range respCh {
		errText := "no error"
		if resp.Error != nil {
			errText = resp.Error.Error()
		}
		logParts = append(logParts, fmt.Sprintf("%s(%s):<%s>",
			resp.Provider.Name(), resp.EndTime.Sub(resp.StartTime), errText))
		if resp.Error != nil {
			continue
		}
		results = append(results, resp.Results...)
	}
	return
}

// searchMovieAll searches the keyword from all providers. Providers marked as
// on-miss (e.g. JavDB) are deferred to a second phase and only searched when
// JavDB's primary providers did not return an exact number match. This keeps
// login-only/risk-controlled sources out of the hot path of bulk scraping.
func (e *Engine) searchMovieAll(keyword string) (results []*model.MovieSearchResult, err error) {
	var primary, deferred []mt.MovieProvider
	for _, provider := range e.movieProviders.Iterator() {
		if e.movieProviderOnMiss(provider) {
			deferred = append(deferred, provider)
		} else {
			primary = append(primary, provider)
		}
	}

	results, logParts := e.searchMovieProviders(keyword, primary)
	if len(deferred) > 0 {
		names := make([]string, 0, len(deferred))
		for _, provider := range deferred {
			names = append(names, provider.Name())
		}
		if hasExactMovieMatch(keyword, results) {
			logParts = append(logParts, fmt.Sprintf("on-miss skipped:<%s>", strings.Join(names, ",")))
		} else {
			logParts = append(logParts, fmt.Sprintf("on-miss triggered:<%s>", strings.Join(names, ",")))
			deferredResults, deferredParts := e.searchMovieProviders(keyword, deferred)
			results = append(results, deferredResults...)
			logParts = append(logParts, deferredParts...)
		}
	}

	e.logger.Printf("Search keyword %s: %s", keyword, strings.Join(logParts, " | "))
	return results, nil
}

// movieProviderOnMiss reports whether a provider is deferred to the second
// search phase. The runtime/env config key "on_miss" wins; otherwise the
// provider's own default applies.
func (e *Engine) movieProviderOnMiss(provider mt.MovieProvider) bool {
	if config, ok := e.GetMovieProviderConfig(provider.Name()); ok {
		if onMiss, err := config.GetBool("on_miss"); err == nil {
			return onMiss
		}
	}
	if deferred, ok := provider.(mt.DeferredSearcher); ok {
		return deferred.DeferredByDefault()
	}
	return false
}

// javdbPrimaryProviders lists the providers whose exact match is enough to
// skip the deferred JavDB fallback. Other providers (JAV321, JavBus, ...) are
// still searched in the first phase, but their exact matches must not prevent
// JavDB from being queried as the fallback source.
var javdbPrimaryProviders = []string{
	"FANZA",
	"MGS",
	"FC2",
	"fc2hub",
	"FC2PPVDB",
	"JAVFREE",
}

func isJavdbPrimaryProvider(name string) bool {
	for _, provider := range javdbPrimaryProviders {
		if strings.EqualFold(name, provider) {
			return true
		}
	}
	return false
}

// hasExactMovieMatch reports whether an exact number match from one of
// JavDB's primary providers refers to the searched number. Label rewrites
// such as "3DSVR00123" → "DSVR-123" are tolerated.
func hasExactMovieMatch(keyword string, results []*model.MovieSearchResult) bool {
	for _, result := range results {
		if result == nil || !result.IsValid() || !isJavdbPrimaryProvider(result.Provider) {
			continue
		}
		if number.SameNumber(result.Number, keyword) {
			return true
		}
	}
	return false
}

// SearchMovieAll searches the keyword from all providers.
func (e *Engine) SearchMovieAll(keyword string, fallback bool) (results []*model.MovieSearchResult, err error) {
	if keyword = number.Trim(keyword); keyword == "" {
		return nil, mt.ErrInvalidKeyword
	}

	defer func() {
		if err != nil {
			return
		}
		if len(results) == 0 {
			err = mt.ErrInfoNotFound
			return
		}
		// remove duplicate results, if any.
		msr := sets.NewOrderedSetWithHash(func(v *model.MovieSearchResult) string { return v.Provider + v.ID })
		msr.Add(results...)
		results = msr.AsSlice()
		// post-processing
		ps := new(slices.WeightedSlice[*model.MovieSearchResult, float64])
		for _, result := range results {
			if !result.IsValid() /* validation check */ {
				continue
			}
			if _, err := e.GetMovieProviderByName(result.Provider); err != nil {
				e.logger.Printf("ignore provider %s as not found", result.Provider)
				continue
			}
			priority := comparer.Compare(keyword, result.Number) *
				e.MustGetMovieProviderByName(result.Provider).Priority()
			ps.Append(result, priority)
		}
		// sort by priority.
		results = ps.SortFunc(sort.Stable).Slice()
	}()

	if fallback /* query database for missing results  */ {
		defer func() {
			if innerResults, innerErr := e.searchMovieFromDB(keyword, nil, true);
			// ignore DB query error.
			innerErr == nil && len(innerResults) > 0 {
				// overwrite error.
				err = nil
				// append results.
				results = append(results, innerResults...)
			}
		}()
	}

	results, err = e.searchMovieAll(keyword)
	return
}

func (e *Engine) getMovieInfoFromDB(provider mt.MovieProvider, id string) (*model.MovieInfo, error) {
	info := &model.MovieInfo{}
	err := e.db. // Exact match here.
			Where("provider = ?", provider.Name()).
			Where("id = ? COLLATE NOCASE", id).
			First(info).Error
	return info, err
}

func (e *Engine) getMovieInfoWithCallback(provider mt.MovieProvider, id string, lazy bool, callback func() (*model.MovieInfo, error)) (info *model.MovieInfo, err error) {
	defer func() {
		// metadata validation check.
		if err == nil && (info == nil || !info.IsValid()) {
			err = mt.ErrIncompleteMetadata
		}
	}()
	// Query DB first (by id).
	if lazy {
		if info, err = e.getMovieInfoFromDB(provider, id); err == nil && info.IsValid() {
			return // ignore DB query error.
		}
	}
	// delayed info auto-save.
	defer func() {
		if err == nil && info.IsValid() {
			e.db.Clauses(clause.OnConflict{
				UpdateAll: true,
			}).Create(info) // ignore error
		}
	}()
	return callback()
}

func (e *Engine) getMovieInfoByProviderID(provider mt.MovieProvider, id string, lazy bool) (*model.MovieInfo, error) {
	if id = provider.NormalizeMovieID(id); id == "" {
		return nil, mt.ErrInvalidID
	}
	return e.getMovieInfoWithCallback(provider, id, lazy, func() (*model.MovieInfo, error) {
		return provider.GetMovieInfoByID(id)
	})
}

func (e *Engine) GetMovieInfoByProviderID(pid providerid.ProviderID, lazy bool) (*model.MovieInfo, error) {
	provider, err := e.GetMovieProviderByName(pid.Provider)
	if err != nil {
		return nil, err
	}
	return e.getMovieInfoByProviderID(provider, pid.ID, lazy)
}

func (e *Engine) getMovieInfoByProviderURL(provider mt.MovieProvider, rawURL string, lazy bool) (*model.MovieInfo, error) {
	id, err := provider.ParseMovieIDFromURL(rawURL)
	switch {
	case err != nil:
		return nil, err
	case id == "":
		return nil, mt.ErrInvalidURL
	}
	return e.getMovieInfoWithCallback(provider, id, lazy, func() (*model.MovieInfo, error) {
		return provider.GetMovieInfoByURL(rawURL)
	})
}

func (e *Engine) GetMovieInfoByURL(rawURL string, lazy bool) (*model.MovieInfo, error) {
	provider, err := e.GetMovieProviderByURL(rawURL)
	if err != nil {
		return nil, err
	}
	return e.getMovieInfoByProviderURL(provider, rawURL, lazy)
}
