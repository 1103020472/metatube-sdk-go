package javdb

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gocolly/colly/v2"
	"golang.org/x/text/language"

	"github.com/1103020472/metatube-sdk-go/common/fetch"
	"github.com/1103020472/metatube-sdk-go/common/number"
	"github.com/1103020472/metatube-sdk-go/common/parser"
	sdkerrors "github.com/1103020472/metatube-sdk-go/errors"
	"github.com/1103020472/metatube-sdk-go/model"
	"github.com/1103020472/metatube-sdk-go/provider"
	"github.com/1103020472/metatube-sdk-go/provider/internal/actorname"
	"github.com/1103020472/metatube-sdk-go/provider/internal/scraper"
)

var (
	_ provider.MovieProvider      = (*JavDB)(nil)
	_ provider.MovieSearcher      = (*JavDB)(nil)
	_ provider.Fetcher            = (*JavDB)(nil)
	_ provider.ConfigSetter       = (*JavDB)(nil)
	_ provider.DeferredSearcher   = (*JavDB)(nil)
	_ provider.InfoFallbackSetter = (*JavDB)(nil)
)

const (
	Name     = "JavDB"
	Priority = 1000 - 4
)

const (
	baseURL = "https://javdb.com/"
)

// searchURL and movieURL are variables so tests can point them at a local
// server.
var (
	searchURL = "https://javdb.com/search?q=%s&f=all"
	movieURL  = "https://javdb.com/v/%s"
)

// JavDB identifies a movie by a short hash in its URL
// (https://javdb.com/v/Mb4Dbv) instead of by the movie number.
var movieIDRegexp = regexp.MustCompile(`(?i)^/v/([a-z\d]+)`)

// JavDB requires a dash in the VR serial numbers: "3DSVR00123" finds nothing,
// while "DSVR-123" matches. Jellyfin's plugin converts "DSVR-123" into
// "3DSVR00123" before searching, so translate it back here.
var vrNumberRegexp = regexp.MustCompile(`^3?(DSVR|VRKM|SAVR)[-_]?(\d+)$`)

var scoreRegexp = regexp.MustCompile(`(\d+(?:\.\d+)?)\s*分`)

// fullNumberRegexp matches a complete movie number such as "MDVR-411",
// "SSIS001", "259LUXU-1234" or "FC2-PPV-1234567". Titles contain spaces or
// non-ASCII characters, so they never match and are therefore never filtered.
var fullNumberRegexp = regexp.MustCompile(`(?i)^[a-z\d]+(?:[-_][a-z\d]+)*\d$`)

// fc2KeywordRegexp matches FC2 numbers with an explicit prefix, e.g.
// "FC2-4752473", "FC2PPV-4752473", "FC2_PPV_4752473" or the multi-part
// "FC2-PPV-4798264-cd1".
var fc2KeywordRegexp = regexp.MustCompile(`(?i)^FC2(?:[-_]?PPV)?[-_]?\d+(?:[-_](?:c|cd\d{1,2}|\d{1,3}))*$`)

// fc2DigitsRegexp matches a bare FC2 content id such as "4752473". JavDB
// indexes FC2 entries by the plain number, so callers that only have the
// digits still search FC2.
var fc2DigitsRegexp = regexp.MustCompile(`^\d{5,8}$`)

// movieHashRegexp matches JavDB's native movie IDs (e.g. "Mb4Dbv"), which are
// alphanumeric and never contain separators.
var movieHashRegexp = regexp.MustCompile(`^[A-Za-z\d]+$`)

// errCloudflare is returned when Cloudflare refuses to serve real content,
// which usually means the request needs to go through a proxy.
var errCloudflare = sdkerrors.New(
	http.StatusForbidden,
	"javdb: request blocked by Cloudflare challenge, configure a proxy for this provider",
)

// errLoginRequired is returned for entries whose detail page is only visible
// to logged-in JavDB users, e.g. most FC2 and amateur entries. Such movies can
// still be found by search, but only a session cookie unlocks their details.
var errLoginRequired = sdkerrors.New(
	http.StatusUnauthorized,
	"JavDB 该条目需要登录后才能访问（常见于 FC2 等素人番号），请在服务端配置 JavDB cookie",
)

// errCookieExpired is returned when a session cookie was configured but no
// longer works (JavDB redirected a cookie-carrying request to the login
// page). It tells the user to refresh the cookie instead of setting one.
var errCookieExpired = sdkerrors.New(
	http.StatusUnauthorized,
	"JavDB cookie 已失效，请重新从浏览器复制 _jdb_session cookie 并更新配置",
)

// errSearchLoginRequired is returned when JavDB rejects an anonymous search.
// JavDB serves /search only to logged-in users and answers anonymous (or
// expired) sessions with a bare 403 instead of redirecting to /login.
var errSearchLoginRequired = sdkerrors.New(
	http.StatusUnauthorized,
	"JavDB 搜索需要登录 cookie：匿名搜索返回 403，请在插件配置中填写 JavDB Cookie",
)

type JavDB struct {
	*fetch.Fetcher
	*scraper.Scraper

	// anonymousScraper has its own HTTP backend and a permanent nil cookie
	// jar. It must never share the session scraper's cookie jar: Colly's
	// Clone shares the backend, so a Set-Cookie from a login-only request
	// would otherwise leak into every later "anonymous" search.
	anonymousScraper *scraper.Scraper

	// cookie is an optional JavDB session cookie. JavDB only serves search
	// results to logged-in users, so searches carry it when configured.
	// Detail pages stay anonymous unless they are login-only (FC2 etc).
	cookie atomic.Value // string

	// infoFallback fills fields JavDB does not provide (summary, preview
	// video, ...) from another provider such as JAV321.
	infoFallback provider.MovieNumberProvider
}

func New() *JavDB {
	return &JavDB{
		Fetcher:          fetch.Default(&fetch.Config{Referer: baseURL}),
		Scraper:          newJavdbScraper(false),
		anonymousScraper: newJavdbScraper(true),
	}
}

// DeferredByDefault keeps JavDB out of the concurrent search fan-out: it is
// only queried when the primary providers did not return an exact number
// match. JavDB is the only source for FC2/amateur entries, so those still fall
// back to it, while a bulk import of regular titles no longer spends a JavDB
// session request (and account risk) on every item.
func (javdb *JavDB) DeferredByDefault() bool { return true }

func newJavdbScraper(disableCookies bool) *scraper.Scraper {
	options := []scraper.Option{
		scraper.WithHeaders(map[string]string{
			"Referer":         baseURL,
			"Accept-Language": "zh-TW,zh;q=0.9,ja;q=0.8,en;q=0.7",
		}),
		// JavDB sits behind Cloudflare and bans accounts that scrape too
		// fast, keep the request rate low.
		scraper.WithLimit(&colly.LimitRule{
			DomainGlob:  "javdb.com",
			Parallelism: 1,
			Delay:       1 * time.Second,
		}),
	}
	if disableCookies {
		options = append(options, scraper.WithDisableCookies())
	}
	return scraper.NewDefaultScraper(
		Name, baseURL, Priority, language.Chinese, options...)
}

// SetConfig accepts an extra "cookie" value, e.g.
// MT_MOVIE_PROVIDER_JAVDB__COOKIE="<session cookie>", which unlocks the
// login-only detail pages (most FC2 and amateur entries).
func (javdb *JavDB) SetConfig(config provider.Config) error {
	value, err := config.GetString("cookie")
	if err != nil {
		value = ""
	}
	value = strings.TrimSpace(value)
	previous, _ := javdb.cookie.Load().(string)
	if value == previous {
		return nil
	}
	javdb.cookie.Store(value)
	if javdb.Scraper != nil {
		return javdb.Scraper.ResetCookies()
	}
	return nil
}

// sessionCookie returns the configured JavDB session cookie, or "".
func (javdb *JavDB) sessionCookie() string {
	cookie, _ := javdb.cookie.Load().(string)
	return cookie
}

// collector returns a cloned collector. The session cookie is only attached
// when withCookie is set, which must only be done for detail-page fetches.
func (javdb *JavDB) collector(withCookie bool) *colly.Collector {
	s := javdb.Scraper
	if !withCookie && javdb.anonymousScraper != nil {
		s = javdb.anonymousScraper
	}
	c := s.ClonedCollector()
	c.ParseHTTPErrorResponse = true
	if cookie := javdb.sessionCookie(); withCookie && cookie != "" {
		c.OnRequest(func(r *colly.Request) {
			r.Headers.Set("Cookie", cookie)
		})
	}
	return c
}

// SetProxy updates both the session and anonymous collectors.
func (javdb *JavDB) SetProxy(proxyURL string) error {
	if err := javdb.Scraper.SetProxy(proxyURL); err != nil {
		return err
	}
	if javdb.anonymousScraper != nil {
		return javdb.anonymousScraper.SetProxy(proxyURL)
	}
	return nil
}

// SetRequestTimeout updates both the session and anonymous collectors.
func (javdb *JavDB) SetRequestTimeout(timeout time.Duration) {
	javdb.Scraper.SetRequestTimeout(timeout)
	if javdb.anonymousScraper != nil {
		javdb.anonymousScraper.SetRequestTimeout(timeout)
	}
}

func (javdb *JavDB) NormalizeMovieID(id string) string {
	return strings.TrimSpace(id)
}

func (javdb *JavDB) ParseMovieIDFromURL(rawURL string) (string, error) {
	homepage, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	if ss := movieIDRegexp.FindStringSubmatch(homepage.Path); len(ss) == 2 {
		return ss[1], nil
	}
	return "", provider.ErrInvalidURL
}

func (javdb *JavDB) GetMovieInfoByID(id string) (*model.MovieInfo, error) {
	info, err := javdb.getMovieInfoByID(id)
	if err != nil {
		return nil, err
	}
	return javdb.fillMissingInfo(info), nil
}

func (javdb *JavDB) getMovieInfoByID(id string) (*model.MovieInfo, error) {
	id = javdb.NormalizeMovieID(id)
	if id == "" {
		return nil, provider.ErrInvalidID
	}

	// Movie numbers contain separators, so they can never be JavDB hashes.
	// Resolve them through search directly instead of requesting /v/<number>.
	if !movieHashRegexp.MatchString(id) {
		return javdb.getMovieInfoByNumber(id)
	}

	// JavDB movie IDs are hashes, movie numbers are resolved through search.
	// A hash that does not resolve is stale; never search the hash itself,
	// because search carries the session cookie and the hash is not a number.
	return javdb.getMovieInfoByURL(fmt.Sprintf(movieURL, url.PathEscape(id)))
}

// GetMovieInfoByNumber resolves a movie number (e.g. "IPVR-328") into movie
// info by searching JavDB and picking the matching entry, if any.
//
// It intentionally returns only JavDB's own fields: the engine also uses it
// as FANZA's actor fallback source, where an extra JAV321 lookup would be
// wasted.
func (javdb *JavDB) GetMovieInfoByNumber(movieNumber string) (*model.MovieInfo, error) {
	return javdb.getMovieInfoByNumber(movieNumber)
}

func (javdb *JavDB) getMovieInfoByNumber(movieNumber string) (*model.MovieInfo, error) {
	keyword := javdb.NormalizeMovieKeyword(movieNumber)
	if keyword == "" {
		return nil, provider.ErrInvalidID
	}

	// The search itself always stays anonymous. FC2 entries are the only ones
	// JavDB hides behind a login, so only their detail page is fetched with
	// the session cookie.
	withCookie := isFC2Keyword(keyword)

	results, err := javdb.searchMovie(keyword)
	if err != nil {
		return nil, err
	}

	// An identical number wins, JavDB's own rewrites are the second choice:
	// "259LUXU-1234" is listed as "LUXU-1234" and "FC2-PPV-1234567" as
	// "FC2-1234567". Trying exact matches first also keeps numbers such as
	// "MDVR-011" from matching "MDVR-11".
	if result := findResultByNumber(results, keyword, true); result != nil {
		return javdb.fetchSearchResult(result, withCookie)
	}
	if result := findResultByNumber(results, keyword, false); result != nil {
		return javdb.fetchSearchResult(result, withCookie)
	}
	return nil, provider.ErrInfoNotFound
}

// fetchSearchResult fetches the detail page of a search hit. FC2 hits always
// carry the session cookie; other hits are fetched anonymously and only fall
// back to the cookie when JavDB redirects them to the login page, which is
// what happens for login-only amateur entries.
func (javdb *JavDB) fetchSearchResult(result *model.MovieSearchResult, withCookie bool) (*model.MovieInfo, error) {
	if withCookie {
		return javdb.fetchMovieInfo(result.Homepage, true)
	}
	return javdb.getMovieInfoByURL(result.Homepage)
}

// GetMovieInfoByURL fetches a movie page without the session cookie. Entries
// that JavDB only shows to logged-in users (typically FC2) are retried once
// with the cookie, so the session is never used for pages that do not need it.
func (javdb *JavDB) GetMovieInfoByURL(rawURL string) (*model.MovieInfo, error) {
	info, err := javdb.getMovieInfoByURL(rawURL)
	if err != nil {
		return nil, err
	}
	return javdb.fillMissingInfo(info), nil
}

func (javdb *JavDB) getMovieInfoByURL(rawURL string) (*model.MovieInfo, error) {
	info, err := javdb.fetchMovieInfo(rawURL, false)
	if err != nil && javdb.sessionCookie() != "" && errors.Is(err, errLoginRequired) {
		return javdb.fetchMovieInfo(rawURL, true)
	}
	return info, err
}

// SetInfoFallbackProvider injects the provider used to fill fields JavDB does
// not expose (e.g. summary and preview video from JAV321).
func (javdb *JavDB) SetInfoFallbackProvider(fallback provider.MovieNumberProvider) {
	javdb.infoFallback = fallback
}

// fillMissingInfo queries the fallback provider by number and fills only the
// fields that are still empty on the JavDB result. Fallback failures are
// ignored so that JavDB metadata is still returned.
func (javdb *JavDB) fillMissingInfo(info *model.MovieInfo) *model.MovieInfo {
	if info == nil || javdb.infoFallback == nil || info.Number == "" || !hasMissingInfoFields(info) {
		return info
	}
	fallback, err := javdb.infoFallback.GetMovieInfoByNumber(info.Number)
	if err != nil {
		if !errors.Is(err, provider.ErrInfoNotFound) && !errors.Is(err, provider.ErrInvalidID) {
			log.Printf("[%s] info fallback failed for %s: %v", javdb.Name(), info.Number, err)
		}
		return info
	}
	if fallback == nil {
		return info
	}
	if mergeMissingInfo(info, fallback) {
		name := "fallback"
		if named, ok := javdb.infoFallback.(interface{ Name() string }); ok && named.Name() != "" {
			name = named.Name()
		}
		log.Printf("[%s] filled missing fields from %s: %s", javdb.Name(), name, info.Number)
	}
	return info
}

func hasMissingInfoFields(info *model.MovieInfo) bool {
	return info.Summary == "" ||
		info.PreviewVideoURL == "" ||
		info.Maker == "" ||
		info.Series == "" ||
		len(info.Actors) == 0 ||
		len(info.Genres) == 0 ||
		len(info.PreviewImages) == 0 ||
		info.Score == 0 ||
		info.Runtime == 0 ||
		time.Time(info.ReleaseDate).IsZero()
}

// mergeMissingInfo copies fields that are empty in dst from src. Existing
// JavDB values are never overwritten; it reports whether anything was filled.
func mergeMissingInfo(dst, src *model.MovieInfo) bool {
	if dst == nil || src == nil {
		return false
	}
	filled := false
	if dst.Summary == "" && src.Summary != "" {
		dst.Summary = src.Summary
		filled = true
	}
	if dst.PreviewVideoURL == "" && src.PreviewVideoURL != "" {
		dst.PreviewVideoURL = src.PreviewVideoURL
		filled = true
	}
	if dst.Maker == "" && src.Maker != "" {
		dst.Maker = src.Maker
		filled = true
	}
	if dst.Series == "" && src.Series != "" {
		dst.Series = src.Series
		filled = true
	}
	if len(dst.Actors) == 0 {
		if actors := actorname.Clean(src.Actors); len(actors) > 0 {
			dst.Actors = actors
			filled = true
		}
	}
	if len(dst.Genres) == 0 && len(src.Genres) > 0 {
		dst.Genres = append([]string(nil), src.Genres...)
		filled = true
	}
	if len(dst.PreviewImages) == 0 && len(src.PreviewImages) > 0 {
		dst.PreviewImages = append([]string(nil), src.PreviewImages...)
		filled = true
	}
	if dst.Score == 0 && src.Score != 0 {
		dst.Score = src.Score
		filled = true
	}
	if dst.Runtime == 0 && src.Runtime != 0 {
		dst.Runtime = src.Runtime
		filled = true
	}
	if time.Time(dst.ReleaseDate).IsZero() && !time.Time(src.ReleaseDate).IsZero() {
		dst.ReleaseDate = src.ReleaseDate
		filled = true
	}
	return filled
}

func (javdb *JavDB) fetchMovieInfo(rawURL string, withCookie bool) (info *model.MovieInfo, err error) {
	id, err := javdb.ParseMovieIDFromURL(rawURL)
	if err != nil {
		return nil, err
	}

	info = &model.MovieInfo{
		ID:            id,
		Provider:      javdb.Name(),
		Homepage:      rawURL,
		Actors:        []string{},
		PreviewImages: []string{},
		Genres:        []string{},
	}

	c := javdb.collector(withCookie)

	var reqErr error
	c.OnResponse(func(r *colly.Response) {
		reqErr = javdb.responseError(r, withCookie)
	})

	// Title, JavDB shows a localized title but keeps the original one in a
	// hidden span. Prefer the original so that it stays consistent with the
	// search results and with the other providers, and let the caller handle
	// the localization.
	c.OnXML(`//h2[contains(@class, "title")]`, func(e *colly.XMLElement) {
		title := strings.TrimSpace(e.ChildText(`.//strong[@class="current-title"]`))
		if origin := strings.TrimSpace(e.ChildText(`.//span[@class="origin-title"]`)); origin != "" {
			title = origin
		}
		info.Title = title
	})

	// Cover
	c.OnXML(`//div[contains(@class, "column-video-cover")]//img[@class="video-cover"]`, func(e *colly.XMLElement) {
		if src := e.Attr("src"); src != "" {
			info.CoverURL = e.Request.AbsoluteURL(src)
		}
	})

	// Number, ReleaseDate, Runtime & Score live in the info panel.
	c.OnXML(`//nav[@class="panel movie-panel-info"]//*[contains(@class, "panel-block")]`, func(e *colly.XMLElement) {
		label := strings.TrimRight(strings.TrimSpace(e.ChildText(`.//strong`)), ":：")
		value := e.ChildText(`.//span[@class="value"]`)
		switch label {
		case "番號":
			if number := strings.ToUpper(strings.TrimSpace(value)); number != "" {
				info.Number = number
			}
		case "日期":
			info.ReleaseDate = parser.ParseDate(value)
		case "時長":
			info.Runtime = parser.ParseRuntime(value)
		case "評分":
			info.Score = parseScore(value)
		}
	})

	// Director, Maker & Series are the only links of their kind in the panel.
	c.OnXML(`//nav[@class="panel movie-panel-info"]//a[starts-with(@href, "/directors/")]`, func(e *colly.XMLElement) {
		info.Director = strings.TrimSpace(e.Text)
	})
	c.OnXML(`//nav[@class="panel movie-panel-info"]//a[starts-with(@href, "/makers/")]`, func(e *colly.XMLElement) {
		info.Maker = strings.TrimSpace(e.Text)
	})
	c.OnXML(`//nav[@class="panel movie-panel-info"]//a[starts-with(@href, "/series/")]`, func(e *colly.XMLElement) {
		info.Series = strings.TrimSpace(e.Text)
	})

	// Genres, JavDB may repeat the same tag (e.g. "VR"), so deduplicate them.
	seenGenres := make(map[string]struct{})
	c.OnXML(`//nav[@class="panel movie-panel-info"]//a[starts-with(@href, "/tags")]`, func(e *colly.XMLElement) {
		genre := strings.TrimSpace(e.Text)
		if genre == "" {
			return
		}
		if _, ok := seenGenres[genre]; !ok {
			seenGenres[genre] = struct{}{}
			info.Genres = append(info.Genres, genre)
		}
	})

	// Actors, only keep actresses. JavDB marks female actors with class
	// "actor-female" (legacy pages use a child "symbol female"), while male
	// actor links have no gender class. JavDB also shows placeholders such as
	// "N/A", which must not end up as an actor name.
	c.OnXML(`//nav[@class="panel movie-panel-info"]//a[starts-with(@href, "/actors/") and (contains(concat(' ', normalize-space(@class), ' '), ' actor-female ') or .//strong[contains(concat(' ', normalize-space(@class), ' '), ' symbol female ')])]`, func(e *colly.XMLElement) {
		if actor := strings.TrimSpace(e.Text); actor != "" && !actorname.IsPlaceholder(actor) {
			info.Actors = append(info.Actors, actor)
		}
	})

	// Previews
	c.OnXML(`//*[contains(@class, "preview-images")]/a[@class="tile-item"]`, func(e *colly.XMLElement) {
		if href := e.Attr("href"); href != "" {
			info.PreviewImages = append(info.PreviewImages, e.Request.AbsoluteURL(href))
		}
	})

	// Thumb, JavDB serves the same asset for cover and thumb.
	c.OnScraped(func(_ *colly.Response) {
		if info.ThumbURL == "" {
			info.ThumbURL = info.CoverURL
		}
	})

	if err = c.Visit(info.Homepage); err != nil {
		return nil, err
	}
	if reqErr != nil {
		return nil, reqErr
	}
	if info.Title == "" || info.CoverURL == "" {
		// Not a movie page, e.g. JavDB redirected to the homepage.
		return nil, provider.ErrInfoNotFound
	}
	return info, nil
}

func (javdb *JavDB) NormalizeMovieKeyword(keyword string) string {
	keyword = strings.ToUpper(strings.TrimSpace(keyword))
	if ss := vrNumberRegexp.FindStringSubmatch(keyword); len(ss) == 3 {
		return fmt.Sprintf("%s-%s", ss[1], strings.TrimLeft(ss[2], "0"))
	}
	// A bare FC2 content id ("4752474") is how callers that only keep the
	// digits spell the number, while JavDB lists the entry as "FC2-4752474".
	if fc2DigitsRegexp.MatchString(keyword) {
		return "FC2-" + keyword
	}
	return keyword
}

// isFC2Keyword reports whether a keyword refers to an FC2 entry, either by its
// explicit prefix ("FC2-PPV-4752473") or as the bare content id ("4752473").
// FC2 ids have 5 to 8 digits, currently 7.
func isFC2Keyword(keyword string) bool {
	keyword = strings.TrimSpace(keyword)
	return fc2KeywordRegexp.MatchString(keyword) || fc2DigitsRegexp.MatchString(keyword)
}

// SearchMovie searches JavDB and drops the results that do not belong to the
// queried number. JavDB's own search is fuzzy: "MDVR-411" also returns
// MDVR-441, MDVR-421, MDVR-419 and so on, and only ranks the queried movie
// first. Since callers (e.g. Jellyfin's identify dialog) list every result,
// those unrelated entries are filtered out here.
func (javdb *JavDB) SearchMovie(keyword string) (results []*model.MovieSearchResult, err error) {
	keyword = javdb.NormalizeMovieKeyword(keyword)
	if keyword == "" {
		return nil, provider.ErrInvalidKeyword
	}

	results, err = javdb.searchMovie(keyword)
	if err != nil || len(results) == 0 {
		return results, err
	}
	return narrowSearchResults(results, keyword), nil
}

// narrowSearchResults drops the fuzzy search results that do not refer to the
// wanted number. JavDB's search is fuzzy: querying "FC2-4731501" returns
// "FC2-4731001", "FC2-4734501" and other neighbours when the exact entry is
// not indexed. Such results are never useful for a complete number, so an
// empty slice is returned instead of falling back to JavDB's own list.
// Title searches are fuzzy by nature and keep JavDB's results as-is.
func narrowSearchResults(results []*model.MovieSearchResult, keyword string) []*model.MovieSearchResult {
	if filtered := filterResultsByNumber(results, keyword); len(filtered) > 0 {
		return filtered
	}
	if fullNumberRegexp.MatchString(keyword) {
		return nil
	}
	return results
}

// searchMovie returns JavDB's raw search results, without any filtering.
func (javdb *JavDB) searchMovie(keyword string) (results []*model.MovieSearchResult, err error) {
	// JavDB only serves /search to logged-in users: an anonymous request gets
	// a bare 403 with an empty body. Send the cookie when one is configured.
	withCookie := javdb.sessionCookie() != ""
	c := javdb.collector(withCookie)

	var reqErr error
	c.OnResponse(func(r *colly.Response) {
		reqErr = javdb.responseError(r, withCookie)
	})

	c.OnXML(`//div[contains(@class, "movie-list")]/div[@class="item"]/a[@class="box"]`, func(e *colly.XMLElement) {
		homepage := e.Request.AbsoluteURL(e.Attr("href"))
		id, idErr := javdb.ParseMovieIDFromURL(homepage)
		if idErr != nil {
			return
		}

		number := strings.ToUpper(strings.TrimSpace(e.ChildText(`.//div[@class="video-title"]/strong`)))
		title := strings.TrimSpace(e.Attr("title"))
		if title == "" {
			// Fallback, strip the leading number from the title element.
			title = strings.TrimSpace(strings.TrimPrefix(
				e.ChildText(`.//div[@class="video-title"]`), number))
		}

		var thumb string
		if src := e.ChildAttr(`.//div[contains(@class, "cover")]/img`, "src"); src != "" {
			thumb = e.Request.AbsoluteURL(src)
		}
		results = append(results, &model.MovieSearchResult{
			ID:       id,
			Number:   number,
			Title:    title,
			Provider: javdb.Name(),
			Homepage: homepage,
			ThumbURL: thumb,
			CoverURL: thumb,
			Score: parseScore(
				e.ChildText(`.//div[@class="score"]/span[@class="value"]`)),
			ReleaseDate: parser.ParseDate(
				e.ChildText(`.//div[@class="meta"]`)),
		})
	})

	if err = c.Visit(fmt.Sprintf(searchURL, url.QueryEscape(keyword))); err != nil {
		return nil, err
	}
	if reqErr != nil {
		return nil, reqErr
	}
	return results, nil
}

func init() {
	provider.Register(Name, New)
}

// responseError converts a JavDB response into a meaningful error, so that
// callers never mistake a Cloudflare challenge page for real content.
func (javdb *JavDB) responseError(r *colly.Response, withCookie bool) error {
	switch {
	case r == nil:
		return nil
	case isLoginRedirect(r):
		// A cookie-carrying request that still lands on the login page has
		// expired; without the cookie the entry simply needs a login.
		if withCookie {
			return errCookieExpired
		}
		return errLoginRequired
	case isBareForbidden(r):
		// JavDB answers anonymous/expired search with an empty 403 instead of
		// redirecting to /login. A challenge page always has headers or a
		// body, so an empty 403 is JavDB's own login gate.
		if withCookie {
			return errCookieExpired
		}
		return errSearchLoginRequired
	case isCloudflareChallenge(r):
		return errCloudflare
	case r.StatusCode == http.StatusNotFound:
		return provider.ErrInfoNotFound
	case r.StatusCode != http.StatusOK:
		return sdkerrors.FromCode(r.StatusCode)
	}
	return nil
}

// isBareForbidden reports whether JavDB returned an empty 403. Cloudflare
// challenge/block pages always carry either the Cf-Mitigated header or an
// HTML body, so an empty response is the login gate of JavDB itself.
func isBareForbidden(r *colly.Response) bool {
	return r != nil && r.StatusCode == http.StatusForbidden &&
		(r.Headers == nil || !strings.EqualFold(r.Headers.Get("Cf-Mitigated"), "challenge")) &&
		len(bytes.TrimSpace(r.Body)) == 0
}

// isLoginRedirect reports whether the request ended up on JavDB's login page,
// which is how JavDB hides the details of login-only entries.
func isLoginRedirect(r *colly.Response) bool {
	return r != nil && r.Request != nil && r.Request.URL != nil &&
		strings.HasPrefix(r.Request.URL.Path, "/login")
}

// isCloudflareChallenge reports whether the response is a Cloudflare
// interstitial or block page instead of the requested content.
func isCloudflareChallenge(r *colly.Response) bool {
	if r == nil {
		return false
	}
	if strings.EqualFold(r.Headers.Get("Cf-Mitigated"), "challenge") {
		return true
	}
	switch r.StatusCode {
	case http.StatusForbidden, http.StatusTooManyRequests, http.StatusServiceUnavailable:
		return true
	}
	if r.StatusCode != http.StatusOK {
		return false
	}
	// Challenge pages are served with 200 as well.
	for _, marker := range [][]byte{
		[]byte("Just a moment"),
		[]byte("_cf_chl_opt"),
		[]byte("cf-challenge"),
		[]byte("Enable JavaScript and cookies to continue"),
		[]byte("Attention Required! | Cloudflare"),
		[]byte("Sorry, you have been blocked"),
	} {
		if bytes.Contains(r.Body, marker) {
			return true
		}
	}
	return false
}

func isNotFound(err error) bool {
	var httpErr *sdkerrors.HTTPError
	return errors.As(err, &httpErr) && httpErr.Code == http.StatusNotFound
}

// parseScore parses JavDB's score text, e.g. "4.32分, 由195人評價".
func parseScore(s string) float64 {
	if ss := scoreRegexp.FindStringSubmatch(s); len(ss) > 1 {
		v, _ := strconv.ParseFloat(ss[1], 64)
		return v
	}
	return 0
}

// matchesNumber reports whether a number refers to the wanted one. When exact
// is set, the numbers have to be identical; otherwise JavDB's rewrites of the
// label prefix are tolerated as well.
func matchesNumber(got, wanted string, exact bool) bool {
	if number.NormalizeNumber(got) == number.NormalizeNumber(wanted) {
		return true
	}
	return !exact && number.SameNumber(got, wanted)
}

// findResultByNumber returns the first result referring to the wanted number.
func findResultByNumber(results []*model.MovieSearchResult, wanted string, exact bool) *model.MovieSearchResult {
	for _, result := range results {
		if matchesNumber(result.Number, wanted, exact) {
			return result
		}
	}
	return nil
}

// filterResultsByNumber returns the results that refer to the wanted number.
// It returns nil for keywords that are not a complete movie number, and when
// no result is similar enough, so that the caller can fall back to the raw
// search results.
func filterResultsByNumber(results []*model.MovieSearchResult, wanted string) []*model.MovieSearchResult {
	if !fullNumberRegexp.MatchString(wanted) {
		return nil
	}
	// Identical numbers win over JavDB's rewritten ones.
	if exact := filterResults(results, wanted, true); len(exact) > 0 {
		return exact
	}
	return filterResults(results, wanted, false)
}

func filterResults(results []*model.MovieSearchResult, wanted string, exact bool) (filtered []*model.MovieSearchResult) {
	for _, result := range results {
		if matchesNumber(result.Number, wanted, exact) {
			filtered = append(filtered, result)
		}
	}
	return filtered
}
