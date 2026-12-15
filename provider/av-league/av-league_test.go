package avleague

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/1103020472/metatube-sdk-go/model"
	"github.com/1103020472/metatube-sdk-go/provider/internal/testkit"
)

// TestParseWikiSize av-wiki「サイズ」的解析（含只有部分演员公布的罩杯）。
func TestParseWikiSize(t *testing.T) {
	cases := []struct {
		size         string
		height       int
		measurements string
		cup          string
	}{
		{"T159-B83-W57-H88", 159, "B:83 / W:57 / H:88", ""},
		{"T160cm B84cm(Dカップ) W56cm H88cm", 160, "B:84 / W:56 / H:88", "D"},
		{"T173 / B87(Gカップ) / W60 / H94", 173, "B:87 / W:60 / H:94", "G"},
		{"T160-B88(F)-W54-H92", 160, "B:88 / W:54 / H:92", "F"},
		{"T153 B95(G) W65 H90", 153, "B:95 / W:65 / H:90", "G"},
		{"T161 / B110(Oカップ) / W65 / H92", 161, "B:110 / W:65 / H:92", "O"},
		{"T155 / B92（ｆカップ） / W59 / H89", 155, "B:92 / W:59 / H:89", "F"},
		{"T〇-B〇-W〇-H〇", 0, "", ""}, // 占位符不解析。
		{"", 0, "", ""},
	}

	for _, c := range cases {
		info := &model.ActorInfo{}
		parseWikiSize(c.size, info)
		assert.Equalf(t, c.height, info.Height, "height of %q", c.size)
		assert.Equalf(t, c.measurements, info.Measurements, "measurements of %q", c.size)
		assert.Equalf(t, c.cup, info.CupSize, "cup of %q", c.size)
	}
}

func TestAVLeague_GetActorInfoByID(t *testing.T) {
	testkit.Test(t, New, []string{
		"8301",
		"14005",
		"36672",
		"32759",
		"36736",
		"39289",
	})
}

func TestAVLeague_GetActorInfoByURL(t *testing.T) {
	testkit.Test(t, New, []string{
		// av-league 演员页：Twitter / Instagram 取自超链接，
		// 并合并 av-wiki 的简介（summary）。
		"https://www.av-league.com/actress/8301.html",
		// av-wiki 演员页（av-league 没有的演员）。
		"https://av-wiki.net/av-actress/minaduki-hikaru/",
	})
}

func TestAVLeague_SearchActor(t *testing.T) {
	testkit.Test(t, New, []string{
		"白川ゆず",
		"美竹すず",
		"宇流木さら",
		"桃尻うらら",
	})
}

func TestSearchActorCurrentMarkup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<main id="contents" class="search-results">
<h1>「桃尻うらら」の検索結果（1人）</h1>
<div class="l"><article class="l-box">
<a class="l-pic" href="/actress/39289.html" aria-label="桃尻うららの詳細"><img src="/image/act/39289/39289-0.jpg" loading="eager" alt="桃尻うらら"></a>
<div class="l-name"><a href="/actress/39289.html">桃尻うらら</a></div>
</article></div>
</main>`))
	}))
	defer server.Close()

	original := searchURL
	searchURL = server.URL + "/search/search.php?k=%s"
	defer func() { searchURL = original }()

	results, err := New().SearchActor("桃尻うらら")
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "39289", results[0].ID)
	assert.Equal(t, "桃尻うらら", results[0].Name)
	assert.Equal(t, "AV-LEAGUE", results[0].Provider)
	assert.Equal(t, server.URL+"/actress/39289.html", results[0].Homepage)
	assert.Equal(t, []string{server.URL + "/image/act/39289/39289-0.jpg"}, []string(results[0].Images))
}

func TestParseAvLeagueActorDetailCurrentMarkup(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head>
<title>桃尻うららの最新作・無料動画・プロフィール｜AVリーグ</title>
<meta property="og:image" content="https://www.av-league.com/image/act/39289/39289-0.webp">
</head><body>
<div id="pan"><span>桃尻うらら</span></div>
<main id="contents">
<h1 id="j-prof">桃尻うらら（ももじりうらら）</h1>
<div class="i-pic-box"><div class="i-pic"><img src="/image/act/39289/39289-0.webp" alt="桃尻うらら"></div></div>
<div class="info"><table class="info-tbl">
<tr><th scope="row">3サイズ</th><td>B:99（I） / W:59 / H:89</td></tr>
<tr><th scope="row">身長</th><td>165cm</td></tr>
<tr><th scope="row">血液型</th><td>-</td></tr>
<tr><th scope="row">生年月日</th><td>2004年11月11日（22歳）</td></tr>
<tr><th scope="row">出身</th><td><a href="/pref">神奈川県</a></td></tr>
<tr><th scope="row">デビュー</th><td>2026年5月15日</td></tr>
<tr><th scope="row">Twitter</th><td>-</td></tr>
<tr><th scope="row">タグ</th><td><a href="/ctag/50">20代</a>、<a href="/ctag/27">巨乳</a></td></tr>
</table></div>
</main></body></html>`))
	}))
	defer server.Close()

	info, err := New().parseAvLeagueActorDetail(server.URL+"/actress/39289.html", "39289")
	require.NoError(t, err)
	assert.Equal(t, "39289", info.ID)
	assert.Equal(t, "桃尻うらら", info.Name)
	assert.Equal(t, "B:99 / W:59 / H:89", info.Measurements)
	assert.Equal(t, "I", info.CupSize)
	assert.Equal(t, 165, info.Height)
	assert.Equal(t, "", info.BloodType)
	assert.Equal(t, 2004, time.Time(info.Birthday).Year())
	assert.Equal(t, []string{server.URL + "/image/act/39289/39289-0.webp"}, []string(info.Images))
	assert.Equal(t, []string{"20代", "巨乳"}, []string(info.Tags))
}

// TestIsCloudflareChallengeTitle Cloudflare 挑战页标题识别。
// 这类页面返回 200 但没有演员数据，必须当成「取不到资料」（404），
// 不能返回空资料 —— 否则 engine 会转成 500，客户端会无限重试。
func TestIsCloudflareChallengeTitle(t *testing.T) {
	cases := map[string]bool{
		"One moment, please...":     true,
		"  one moment, please...  ": true,
		"少々お待ちください…":                true,
		"Loader":                    true,
		"三上悠亜 | AV女優名鑑":             false,
		"":                          false,
	}

	for title, want := range cases {
		assert.Equalf(t, want, isCloudflareChallengeTitle(title), "title %q", title)
	}
}
