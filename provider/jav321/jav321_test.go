package jav321

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/1103020472/metatube-sdk-go/provider"
	"github.com/1103020472/metatube-sdk-go/provider/internal/testkit"
)

func TestJAV321_GetMovieInfoByID(t *testing.T) {
	testkit.Test(t, New, []string{
		"heyzo2818",
		"300maan-791",
		"sivr00215",
		"ebod00916",
		"118abp00559",
		"nima00011",
		"pred00402",
	})
}

func TestJAV321_SearchMovie(t *testing.T) {
	testkit.Test(t, New, []string{
		"SSIS-033",
		"MIDV-005",
	})
}

func jav321DetailHTML(number, title, summary string) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html><body>
<div class="panel-body">
  <div class="row">
    <div class="col-md-3"><img src="/img/thumb.jpg"></div>
    <div class="col-md-12">%s</div>
  </div>
</div>
<div class="panel-heading"><h3>%s</h3></div>
<div class="col-xs-12 col-md-12">
  <p><a href="/1"><img class="img-responsive" src="/img/1.jpg"></a></p>
  <p><a href="/2"><img class="img-responsive" src="/img/2.jpg"></a></p>
</div>
<div class="thumbnail"><a href="/star/one">演员A</a></div>
<b>品番</b>: %s
</body></html>`, summary, title, number)
}

func newJAV321TestServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/search":
			_ = r.ParseForm()
			switch r.FormValue("sn") {
			case "FCT-028":
				http.Redirect(w, r, "/video/fct0028", http.StatusMovedPermanently)
			case "WRONG-001":
				http.Redirect(w, r, "/video/fct0028", http.StatusMovedPermanently)
			default:
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				_, _ = w.Write([]byte(`<html><body>no result</body></html>`))
			}
		case r.URL.Path == "/video/fct0028":
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(jav321DetailHTML("FCT-028", "JAV321标题", "JAV321简介")))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestJAV321GetMovieInfoByNumber(t *testing.T) {
	server := newJAV321TestServer(t)
	original := searchURL
	searchURL = server.URL + "/search"
	t.Cleanup(func() { searchURL = original })

	jav := New()
	info, err := jav.GetMovieInfoByNumber("fct-028")
	require.NoError(t, err)
	require.NotNil(t, info)
	assert.Equal(t, "FCT-028", info.Number)
	assert.Equal(t, "JAV321标题", info.Title)
	assert.Equal(t, "JAV321简介", strings.TrimSpace(info.Summary))
	assert.Equal(t, server.URL+"/img/1.jpg", info.CoverURL)
	assert.Equal(t, []string{server.URL + "/img/2.jpg"}, []string(info.PreviewImages))
	assert.Equal(t, []string{"演员A"}, []string(info.Actors))
	assert.Equal(t, "JAV321", info.Provider)
}

func TestJAV321GetMovieInfoByNumberRejectsMismatch(t *testing.T) {
	server := newJAV321TestServer(t)
	original := searchURL
	searchURL = server.URL + "/search"
	t.Cleanup(func() { searchURL = original })

	jav := New()
	_, err := jav.GetMovieInfoByNumber("WRONG-001")
	assert.ErrorIs(t, err, provider.ErrInfoNotFound)

	_, err = jav.GetMovieInfoByNumber("ZZZZ-99999")
	assert.ErrorIs(t, err, provider.ErrInfoNotFound)
}

func TestJAV321SearchMovieWithLocalServer(t *testing.T) {
	server := newJAV321TestServer(t)
	original := searchURL
	searchURL = server.URL + "/search"
	t.Cleanup(func() { searchURL = original })

	jav := New()
	results, err := jav.SearchMovie("FCT-028")
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "fct0028", results[0].ID)
	assert.Equal(t, "FCT-028", results[0].Number)
	assert.Equal(t, "JAV321", results[0].Provider)
}
