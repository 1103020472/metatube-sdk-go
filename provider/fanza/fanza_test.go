package fanza

import (
	"strings"
	"testing"

	"github.com/antchfx/htmlquery"
	"github.com/stretchr/testify/assert"
	"golang.org/x/net/html"

	"github.com/1103020472/metatube-sdk-go/model"
	"github.com/1103020472/metatube-sdk-go/provider"
	"github.com/1103020472/metatube-sdk-go/provider/internal/testkit"
)

func TestParseActorsFromWikiArticles(t *testing.T) {
	const page = `<html><body>
<article class="archive-list">
  <header class="archive-header">
    <ul class="post-meta clearfix">
      <li class="actress-name"><a href="/a">天使もえ</a></li>
      <li><i class="fa fa-clone"></i><a href="/m">FALENO star</a></li>
      <li><i class="fa fa-circle-o"></i>FSDSS-172</li>
    </ul>
  </header>
</article>
<article class="archive-list">
  <header class="archive-header">
    <ul class="post-meta clearfix">
      <li class="actress-name"><a href="/b">素人A</a></li>
      <li class="actress-name"><a href="/c">素人B</a></li>
      <li><i class="fa fa-circle-o"></i>DSS-172</li>
    </ul>
  </header>
</article>
</body></html>`
	doc, err := html.Parse(strings.NewReader(page))
	assert.NoError(t, err)

	articles := htmlquery.Find(doc, `//article[contains(@class,'archive-list')]`)
	assert.Equal(t, []string{"素人A", "素人B"}, parseActorsFromWikiArticles(articles, "DSS-172"))
	assert.Equal(t, []string{"天使もえ"}, parseActorsFromWikiArticles(articles, "FSDSS-172"))
	assert.Nil(t, parseActorsFromWikiArticles(articles, "DSS-173"))
}

func TestParseActorsPerformerMarkup(t *testing.T) {
	t.Run("MainPage", func(t *testing.T) {
		const page = `<span id="performer">
<a href="/mono/dvd/-/list/=/article=actress/id=1087743/">夏夜える</a>
<a href="/mono/dvd/-/list/=/article=actress/id=1084341/">上田紗奈</a>
<a href="#" class="tx10 nw" id="a_performer">▼すべて表示する</a>
</span>`
		doc, err := html.Parse(strings.NewReader(page))
		assert.NoError(t, err)

		var actors []string
		parseActors(doc, &actors)
		assert.Equal(t, []string{"夏夜える", "上田紗奈"}, actors)
	})

	t.Run("AjaxWithPopupAd", func(t *testing.T) {
		const page = `<a href="/mono/dvd/-/list/=/article=actress/id=1087743/">夏夜える</a>
<a href="/mono/dvd/-/list/=/article=actress/id=1084341/">上田紗奈</a>
<div class="fn-popup popup-mono">
  <p>＼最大70%OFF！お得なクーポンも！／<span>2026/12/18(金)まで</span></p>
  <a class="btn-campaign-more">セール会場へ</a>
  <p>閉じる</p>
</div>
<script>
$(document).ready(function () {
  console.log('popup');
});
</script>`
		doc, err := html.Parse(strings.NewReader(page))
		assert.NoError(t, err)

		var actors []string
		parseActors(doc, &actors)
		assert.Equal(t, []string{"夏夜える", "上田紗奈"}, actors)
	})

	t.Run("PlaceholderOnly", func(t *testing.T) {
		doc, err := html.Parse(strings.NewReader(`<span id="performer">----</span>`))
		assert.NoError(t, err)

		var actors []string
		parseActors(doc, &actors)
		assert.Empty(t, actors)
	})
}

func TestSameMovieNumber(t *testing.T) {
	assert.True(t, sameMovieNumber("DSS-172", "DSS00172"))
	assert.True(t, sameMovieNumber("dss-172", "DSS-172"))
	assert.False(t, sameMovieNumber("DSS-172", "FSDSS-172"))
	assert.False(t, sameMovieNumber("", "DSS-172"))
}

func TestFANZA_CandidateIDs(t *testing.T) {
	fz := New()
	assert.Equal(t, []string{"ap282so", "ap282"}, fz.candidateIDs("ap282so"))
	assert.Equal(t, []string{"1ap00282"}, fz.candidateIDs("1ap00282"))
	assert.Equal(t, []string{"so"}, fz.candidateIDs("so"))
}

func TestFANZA_GetMovieInfoByID(t *testing.T) {
	testkit.Test(t, New, []string{
		"prst00022",
		"196glod00359",
		"smub037",
		"1silk00113",
		"adn00306",
		"okax841",
		"zuko00122",
		"118chn064",
		"midv00047",
		"403jdxa57676",
		"pkpd00170",
		"mism00238",
		"1msfh00007",
		"1stars00141",
		"118abp906",
		"196glod0325t",
		"403jdxa057424",
		"xvsr00845",
	},
		testkit.FieldsNotEmpty("preview_images"),
		testkit.FieldsNotEmptyAny("maker", "label", "series"),
		testkit.FieldsNotEmptyAny("preview_video_url", "preview_video_hls_url"),
	)
}

func TestFANZA_GetMovieInfoByURL(t *testing.T) {
	t.Run("Legacy/Mono", func(t *testing.T) {
		testkit.Test(t, New, []string{
			"https://www.dmm.co.jp/digital/videoa/-/detail/=/cid=1start00190/",
			"https://www.dmm.co.jp/digital/videoa/-/detail/=/cid=mdvr00346/",
			"https://www.dmm.co.jp/digital/videoc/-/detail/=/cid=neki004/",
			"https://www.dmm.co.jp/digital/videoa/-/detail/=/cid=mdvr00344/",
			"https://www.dmm.co.jp/mono/dvd/-/detail/=/cid=k9sone740/",
			"https://www.dmm.co.jp/digital/videoa/-/detail/=/cid=ebwh00164/",
			"https://www.dmm.co.jp/digital/videoa/-/detail/=/cid=fpre00106/",
			"https://www.dmm.co.jp/mono/dvd/-/detail/=/cid=41hodv21810/",
			"https://www.dmm.co.jp/mono/dvd/-/detail/=/cid=h_346rebd655/",
			"https://www.dmm.co.jp/digital/videoa/-/detail/=/cid=ipvr00231/",
			"https://www.dmm.co.jp/mono/anime/-/detail/=/cid=196glod0323t/",
			"https://www.dmm.co.jp/digital/videoc/-/detail/=/cid=fuyu079/",
		},
			testkit.FieldsNotEmpty("preview_images", "actors", "genres"),
			testkit.FieldsNotEmptyAny("maker", "label", "series"),
			testkit.FieldsNotEmptyAny("preview_video_url", "preview_video_hls_url"),
		)
	})

	t.Run("Video:AV/VR", func(t *testing.T) {
		testkit.Test(t, New, []string{
			"https://video.dmm.co.jp/av/content/?id=ipvr00357",
		},
			testkit.FieldsNotEmpty("preview_images", "actors", "genres"),
			testkit.FieldsNotEmptyAny("maker", "label", "series"),
			testkit.FieldsNotEmptyAny("preview_video_url", "preview_video_hls_url"),
		)
	})

	t.Run("Video:Anime/Amateur", func(t *testing.T) {
		testkit.Test(t, New, []string{
			"https://video.dmm.co.jp/anime/content/?id=196glod00359",
			"https://video.dmm.co.jp/amateur/content/?id=smjx065",
		},
			testkit.FieldsNotEmpty("preview_images", "genres"),
			testkit.FieldsNotEmptyAny("maker", "label", "series"),
			testkit.FieldsNotEmptyAny("preview_video_url", "preview_video_hls_url"),
		)
	})

	t.Run("Video:Cinema", func(t *testing.T) {
		testkit.Test(t, New, []string{
			"https://video.dmm.co.jp/cinema/content/?id=5421ksd00051",
			"https://video.dmm.co.jp/cinema/content/?id=141nkt086",
		},
			testkit.FieldsNotEmpty("actors", "genres"),
			testkit.FieldsNotEmptyAny("maker", "label", "series"),
		)
	})

	t.Run("BigThumbURL", func(t *testing.T) {
		testkit.Test(t, New, []string{
			"https://video.dmm.co.jp/av/content/?id=sivr00361",
			"https://video.dmm.co.jp/av/content/?id=fcvr00042",
			"https://video.dmm.co.jp/av/content/?id=1stars00273",
			"https://video.dmm.co.jp/av/content/?id=13dsvr00157",
			"https://video.dmm.co.jp/av/content/?id=13dsvr00211",
		},
			testkit.FieldsNotEmpty("big_thumb_url", "preview_images"),
			testkit.FieldsNotEmptyAny("maker", "label", "series"),
		)
	})
}

func TestFANZA_SearchMovie(t *testing.T) {
	testkit.Test(t, New, []string{
		"PRST-022",
		"OREC-062",
		"T-28621",
		"midv-003",
		"blk-052",
		"mogi044",
		"SSNI-379",
		"SSIS-122",
		"MIDV-047",
		"abw",
		"HMN-686",
		"START-285",
	})
}

func TestFANZA_GetMovieReviewsByURL(t *testing.T) {
	testkit.Test(t, New, []string{
		"https://www.dmm.co.jp/digital/videoa/-/detail/=/cid=dass00256/",
		"https://www.dmm.co.jp/mono/dvd/-/detail/=/cid=1fsdss301/",
		"https://www.dmm.co.jp/digital/videoa/-/detail/=/cid=ssis00964/",
		"https://www.dmm.co.jp/digital/videoc/-/detail/=/cid=smus029/",
		"https://www.dmm.co.jp/digital/nikkatsu/-/detail/=/cid=5421ksd00051/",
		"https://www.dmm.co.jp/digital/anime/-/detail/=/cid=h_402mjad00329/",
		"https://www.dmm.co.jp/mono/anime/-/detail/=/cid=196glod0154/",
	})
}

func TestParseNumber(t *testing.T) {
	for _, unit := range []struct {
		id, want string
	}{
		{"ssis00123", "SSIS-123"},
		{"48midv00123", "MIDV-123"},
		{"48midv00003", "MIDV-003"},
		{"24ped00020", "PED-020"},
		{"abc00120", "ABC-120"},
		{"abc00120l", "ABC-120"},
		{"19abc00120l", "ABC-120"},
		{"abc00001", "ABC-001"},
		{"h_001fcp00006", "FCP-006"},
		{"001fcp06", "FCP-006"},
		{"h_001fcp06", "FCP-006"},
		{"scute1192", "SCUTE-1192"},
		{"h_198need00094r18", "NEED-094"},
		{"1fsdss00131re01", "FSDSS-131"},
		{"h_068mxgs1184bod", "MXGS-1184"},
		{"h_093r1800258", "R-1800258"},
		{"55t28621tk", "T-28621"},
		{"mbr-ab041", "MBR-AB041"},
	} {
		assert.Equal(t, unit.want, ParseNumber(unit.id))
	}
}

func TestPreviewSrc(t *testing.T) {
	for _, unit := range []struct {
		src, want string
	}{
		{
			"https://pics.dmm.co.jp/digital/video/pppd00990/pppd00990ps.jpg",
			"https://pics.dmm.co.jp/digital/video/pppd00990/pppd00990pl.jpg",
		},
		{
			"https://pics.dmm.co.jp/digital/consumer_game/pppd00990/pppd00990js-1.jpg",
			"https://pics.dmm.co.jp/digital/consumer_game/pppd00990/pppd00990-1.jpg",
		},
		{
			"https://pics.dmm.co.jp/digital/video/pppd00990/pppd00990js-1.jpg",
			"https://pics.dmm.co.jp/digital/video/pppd00990/pppd00990jp-1.jpg",
		},
		{
			"https://pics.dmm.co.jp/digital/video/pppd00990/pppd00990ts-1.jpg",
			"https://pics.dmm.co.jp/digital/video/pppd00990/pppd00990tl-1.jpg",
		},
		{
			"https://pics.dmm.co.jp/digital/video/pppd00990/pppd00990-1.jpg",
			"https://pics.dmm.co.jp/digital/video/pppd00990/pppd00990jp-1.jpg",
		},
		{
			"https://pics.dmm.co.jp/digital/video/pppd00990/pppd00990-23.jpg",
			"https://pics.dmm.co.jp/digital/video/pppd00990/pppd00990jp-23.jpg",
		},
	} {
		assert.Equal(t, unit.want, PreviewSrc(unit.src))
	}
}

// fakeNumberProvider 模拟兜底数据源（JavDB），避免单元测试访问网络。
type fakeNumberProvider struct {
	info *model.MovieInfo
	err  error
	got  string
}

func (f *fakeNumberProvider) GetMovieInfoByNumber(number string) (*model.MovieInfo, error) {
	f.got = number
	return f.info, f.err
}

func TestFANZA_getActorsFromJavDB(t *testing.T) {
	t.Run("NoFallbackProvider", func(t *testing.T) {
		_, err := New().getActorsFromJavDB("SSIS-001")
		assert.Error(t, err)
	})

	t.Run("Actors", func(t *testing.T) {
		fallback := &fakeNumberProvider{
			info: &model.MovieInfo{Actors: []string{"三上悠亜", "三上悠亜", " "}},
		}
		fz := New()
		fz.SetActorFallbackProvider(fallback)

		actors, err := fz.getActorsFromJavDB("SSIS-001")
		assert.NoError(t, err)
		assert.Equal(t, []string{"三上悠亜"}, actors)
		assert.Equal(t, "SSIS-001", fallback.got)
	})

	t.Run("PlaceholderActors", func(t *testing.T) {
		// JavDB 没有演员时给的是 N/A，这种不能被当成演员。
		for _, placeholder := range []string{"N/A", "n/a", " N/A ", "N／A", "NA", "未知", "-"} {
			fz := New()
			fz.SetActorFallbackProvider(&fakeNumberProvider{
				info: &model.MovieInfo{Actors: []string{placeholder}},
			})

			actors, err := fz.getActorsFromJavDB("SSIS-001")
			assert.NoError(t, err, placeholder)
			assert.Empty(t, actors, placeholder)
		}
	})

	t.Run("NotFound", func(t *testing.T) {
		fz := New()
		fz.SetActorFallbackProvider(&fakeNumberProvider{err: provider.ErrInfoNotFound})

		actors, err := fz.getActorsFromJavDB("SSIS-001")
		assert.ErrorIs(t, err, provider.ErrInfoNotFound)
		assert.Empty(t, actors)
	})
}

func TestFANZA_fillActorsFromFallback(t *testing.T) {
	t.Run("SkipWhenActorsExist", func(t *testing.T) {
		fallback := &fakeNumberProvider{info: &model.MovieInfo{Actors: []string{"JavDB演员"}}}
		fz := New()
		fz.SetActorFallbackProvider(fallback)

		info := &model.MovieInfo{Number: "SSIS-001", Actors: []string{"FANZA演员"}}
		fz.fillActorsFromFallback(info)
		assert.Equal(t, []string{"FANZA演员"}, []string(info.Actors))
		assert.Empty(t, fallback.got, "已有演员时不应触发兜底")
	})

	t.Run("SkipWhenNumberEmpty", func(t *testing.T) {
		fallback := &fakeNumberProvider{info: &model.MovieInfo{Actors: []string{"JavDB演员"}}}
		fz := New()
		fz.SetActorFallbackProvider(fallback)

		info := &model.MovieInfo{}
		fz.fillActorsFromFallback(info)
		assert.Empty(t, info.Actors)
		assert.Empty(t, fallback.got, "没有番号时不应触发兜底")
	})

	t.Run("FallbackWhenOnlyPlaceholderActors", func(t *testing.T) {
		// FANZA 在「这部片没有演员」时会给 ＊＊＊ / (≥o≤) / ??? 这类占位值，
		// 它们等同为空，必须继续走 av-wiki / JavDB 兜底。
		old := getActorsFromWikiFn
		getActorsFromWikiFn = func(string) ([]string, error) { return nil, provider.ErrInfoNotFound }
		defer func() { getActorsFromWikiFn = old }()

		for _, placeholder := range []string{"＊＊＊", "(≥o≤)", "???", "？？？", "***"} {
			fallback := &fakeNumberProvider{info: &model.MovieInfo{Actors: []string{"JavDB演员"}}}
			fz := New()
			fz.SetActorFallbackProvider(fallback)

			info := &model.MovieInfo{Number: "SSIS-001", Actors: []string{placeholder}}
			fz.fillActorsFromFallback(info)
			assert.Equal(t, []string{"JavDB演员"}, []string(info.Actors), placeholder)
			assert.Equal(t, "SSIS-001", fallback.got, placeholder)
		}
	})

	t.Run("KeepRealActorsMixedWithPlaceholder", func(t *testing.T) {
		old := getActorsFromWikiFn
		getActorsFromWikiFn = func(string) ([]string, error) { return nil, provider.ErrInfoNotFound }
		defer func() { getActorsFromWikiFn = old }()

		fallback := &fakeNumberProvider{info: &model.MovieInfo{Actors: []string{"JavDB演员"}}}
		fz := New()
		fz.SetActorFallbackProvider(fallback)

		info := &model.MovieInfo{Number: "SSIS-001", Actors: []string{"FANZA演员", "＊＊＊"}}
		fz.fillActorsFromFallback(info)
		assert.Equal(t, []string{"FANZA演员"}, []string(info.Actors))
		assert.Empty(t, fallback.got, "有真实演员时不应触发兜底")
	})
}
