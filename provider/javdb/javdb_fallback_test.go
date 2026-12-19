package javdb

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/datatypes"

	"github.com/1103020472/metatube-sdk-go/model"
	"github.com/1103020472/metatube-sdk-go/provider"
)

type fakeNumberProvider struct {
	info  *model.MovieInfo
	err   error
	calls int
	got   string
}

func (f *fakeNumberProvider) GetMovieInfoByNumber(number string) (*model.MovieInfo, error) {
	f.calls++
	f.got = number
	return f.info, f.err
}

func javdbDetailHTML(number, title, maker string) string {
	return javdbDetailHTMLWithActors(number, title, maker, "")
}

func javdbDetailHTMLWithActors(number, title, maker, actorMarkup string) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html><body>
<h2 class="title"><strong class="current-title">标题</strong><span class="origin-title">%s</span></h2>
<div class="column-video-cover"><img class="video-cover" src="/cover.jpg"></div>
<nav class="panel movie-panel-info">
  <div class="panel-block"><strong>番號:</strong> <span class="value">%s</span></div>
  <div class="panel-block"><strong>日期:</strong> <span class="value">2024-01-02</span></div>
  <div class="panel-block"><strong>時長:</strong> <span class="value">120 分鐘</span></div>
  <div class="panel-block"><strong>評分:</strong> <span class="value">4.2分, 由10人評價</span></div>
  <div class="panel-block"><a href="/makers/abc">%s</a></div>
  <div class="panel-block"><strong>演員:</strong> <span class="value">%s</span></div>
</nav>
</body></html>`, title, number, maker, actorMarkup)
}

func TestJavDBMergeMissingInfo(t *testing.T) {
	jav := New()
	fallback := &fakeNumberProvider{info: &model.MovieInfo{
		Summary:         "JAV321简介",
		PreviewVideoURL: "https://example.com/pv.mp4",
		Maker:           "JAV321 Maker",
		Series:          "JAV321 Series",
		Actors:          []string{"演员A", "N/A"},
		Genres:          []string{"类型1"},
		PreviewImages:   []string{"https://example.com/321-1.jpg"},
		Score:           4.5,
		Runtime:         120,
		ReleaseDate:     datatypes.Date(time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)),
	}}
	jav.SetInfoFallbackProvider(fallback)

	dst := &model.MovieInfo{
		ID:            "XGry1",
		Provider:      "JavDB",
		Number:        "ARA-014",
		Title:         "JavDB标题",
		Maker:         "ARA",
		PreviewImages: []string{"https://example.com/javdb-1.jpg"},
	}
	got := jav.fillMissingInfo(dst)

	assert.Equal(t, 1, fallback.calls)
	assert.Equal(t, "ARA-014", fallback.got)
	assert.Equal(t, "JAV321简介", got.Summary)
	assert.Equal(t, "https://example.com/pv.mp4", got.PreviewVideoURL)
	assert.Equal(t, "ARA", got.Maker, "existing JavDB maker must not be overwritten")
	assert.Equal(t, "JAV321 Series", got.Series)
	assert.Equal(t, []string{"演员A"}, []string(got.Actors))
	assert.Equal(t, []string{"类型1"}, []string(got.Genres))
	assert.Equal(t, []string{"https://example.com/javdb-1.jpg"}, []string(got.PreviewImages),
		"existing JavDB images must not be overwritten")
	assert.Equal(t, 4.5, got.Score)
	assert.Equal(t, 120, got.Runtime)
	assert.Equal(t, datatypes.Date(time.Date(2024, 1, 2, 0, 0, 0, 0, time.UTC)), got.ReleaseDate)
	assert.Equal(t, "JavDB", got.Provider)
	assert.Equal(t, "XGry1", got.ID)
}

func TestJavDBFillMissingInfoIgnoresNotFound(t *testing.T) {
	jav := New()
	jav.SetInfoFallbackProvider(&fakeNumberProvider{err: provider.ErrInfoNotFound})
	dst := &model.MovieInfo{ID: "id", Provider: "JavDB", Number: "SSIS-001", Title: "标题"}

	got := jav.fillMissingInfo(dst)
	assert.Same(t, dst, got)
	assert.Empty(t, got.Summary)
}

func TestJavDBGetMovieInfoByURLFillsMissingInfo(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(javdbDetailHTML("ARA-014", "JavDB标题", "ARA")))
	}))
	defer server.Close()

	jav := New()
	fallback := &fakeNumberProvider{info: &model.MovieInfo{Summary: "补全简介"}}
	jav.SetInfoFallbackProvider(fallback)

	info, err := jav.GetMovieInfoByURL(server.URL + "/v/XGry1")
	require.NoError(t, err)
	assert.Equal(t, "ARA-014", info.Number)
	assert.Equal(t, "JavDB标题", info.Title)
	assert.Equal(t, "补全简介", info.Summary)
	assert.Equal(t, 1, fallback.calls)
	assert.Equal(t, "ARA-014", fallback.got)
}

func TestJavDBGetMovieInfoByURLLeepsOnlyFemaleActors(t *testing.T) {
	actorMarkup := `
	<a class="actor-female" href="/actors/female-current">当前女演员</a>
	<a class="highlight actor-female" href="/actors/female-multiclass">多类名女演员</a>
	<a href="/actors/female-legacy"><strong class="symbol female"></strong>旧版女演员</a>
	<a href="/actors/male-current">当前男演员</a>
	<a class="not-actor-female" href="/actors/male-substring">近似类名男演员</a>
	<a href="/actors/male-legacy"><strong class="symbol male"></strong>旧版男演员</a>
	<a class="actor-female" href="/actors/placeholder">N/A</a>
	`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(javdbDetailHTMLWithActors("ARA-014", "JavDB标题", "ARA", actorMarkup)))
	}))
	defer server.Close()

	jav := New()
	fallback := &fakeNumberProvider{info: &model.MovieInfo{
		Actors: []string{"JAV321演员"},
	}}
	jav.SetInfoFallbackProvider(fallback)

	info, err := jav.GetMovieInfoByURL(server.URL + "/v/XGry1")
	require.NoError(t, err)
	assert.Equal(
		t,
		[]string{"当前女演员", "多类名女演员", "旧版女演员"},
		[]string(info.Actors),
	)
	assert.Equal(t, 1, fallback.calls)
}

func TestJavDBGetMovieInfoByURLActorFallbackWhenNoFemaleActors(t *testing.T) {
	actorMarkup := `
	<a href="/actors/male-current">当前男演员</a>
	<a href="/actors/male-legacy"><strong class="symbol male"></strong>旧版男演员</a>
	`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(javdbDetailHTMLWithActors("ARA-014", "JavDB标题", "ARA", actorMarkup)))
	}))
	defer server.Close()

	jav := New()
	fallback := &fakeNumberProvider{info: &model.MovieInfo{
		Actors: []string{"JAV321兜底演员"},
	}}
	jav.SetInfoFallbackProvider(fallback)

	info, err := jav.GetMovieInfoByURL(server.URL + "/v/XGry1")
	require.NoError(t, err)
	assert.Equal(t, []string{"JAV321兜底演员"}, []string(info.Actors))
	assert.Equal(t, 1, fallback.calls)
	assert.Equal(t, "ARA-014", fallback.got)
}

func TestJavDBGetMovieInfoByNumberSkipsInfoFallback(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if strings.HasPrefix(r.URL.Path, "/search") {
			_, _ = w.Write([]byte(`<html><body>
<div class="movie-list"><div class="item">
  <a class="box" href="/v/XGry1" title="JavDB标题">
    <div class="video-title"><strong>ARA-014</strong></div>
    <div class="cover"><img src="/thumb.jpg"></div>
    <div class="score"><span class="value">4.2分</span></div>
    <div class="meta">2024-01-02</div>
  </a>
</div></div>
</body></html>`))
			return
		}
		_, _ = w.Write([]byte(javdbDetailHTML("ARA-014", "JavDB标题", "ARA")))
	}))
	defer server.Close()

	original := searchURL
	searchURL = server.URL + "/search?q=%s&f=all"
	defer func() { searchURL = original }()

	jav := New()
	fallback := &fakeNumberProvider{info: &model.MovieInfo{Summary: "补全简介"}}
	jav.SetInfoFallbackProvider(fallback)

	info, err := jav.GetMovieInfoByNumber("ARA-014")
	require.NoError(t, err)
	assert.Equal(t, "ARA-014", info.Number)
	assert.Empty(t, info.Summary, "actor fallback path must not query JAV321")
	assert.Zero(t, fallback.calls)

	// The public detail entry point still enriches when the ID is a number.
	info, err = jav.GetMovieInfoByID("ARA-014")
	require.NoError(t, err)
	assert.Equal(t, "补全简介", info.Summary)
	assert.Equal(t, 1, fallback.calls)
}

func TestJavDBGetMovieInfoByIDHashNotFoundDoesNotSearch(t *testing.T) {
	var searchCalls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/search") {
			searchCalls++
			_, _ = w.Write([]byte(`<html><body></body></html>`))
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	originalMovieURL := movieURL
	originalSearchURL := searchURL
	movieURL = server.URL + "/v/%s"
	searchURL = server.URL + "/search?q=%s&f=all"
	defer func() {
		movieURL = originalMovieURL
		searchURL = originalSearchURL
	}()

	jav := New()
	_, err := jav.GetMovieInfoByID("K4aDP")
	require.ErrorIs(t, err, provider.ErrInfoNotFound)
	assert.Zero(t, searchCalls, "a stale hash must not trigger a search")
}
