package jawikipedia

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/1103020472/metatube-sdk-go/provider"
)

const hanedaInfobox = `{{半保護}}
{{性的}}
{{AV女優
|名前=羽田 あい
|ふりがな=はねだ あい
|別名=
|愛称=あいちゃん
|生年=1989
|生月=9
|生日=22
|出身地={{JPN}}・[[東京都]]
|血液型=[[ABO式血液型|O型]]
|身長=170
|バスト=87
|ウエスト=55
|ヒップ=85
|カップ=D
|身体備考=<ref name="prime">{{Cite web|和書|url=https://example.com/?a=1|title=公式}}</ref>
|デビュー=2008年
}}
'''羽田 あい'''（はねだ あい、[[1989年]][[9月22日]] - ）は、[[日本]]の女優。元[[AV女優]]、元[[グラビアアイドル]]。
`

func TestBuildActorInfoInfobox(t *testing.T) {
	page := mustPage(t, map[string]any{
		"pageid":  1985812,
		"ns":      0,
		"title":   "羽田あい",
		"fullurl": "https://ja.wikipedia.org/wiki/%E7%BE%BD%E7%94%B0%E3%81%82%E3%81%84",
		"revisions": []any{map[string]any{
			"slots": map[string]any{"main": map[string]any{"*": hanedaInfobox}},
		}},
	})

	info := buildActorInfo(page)
	require.NotNil(t, info)
	assert.Equal(t, "1985812", info.ID)
	assert.Equal(t, Name, info.Provider)
	assert.Equal(t, "羽田あい", info.Name)
	assert.Equal(t, "D", info.CupSize)
	assert.Equal(t, "B:87 / W:55 / H:85", info.Measurements)
	assert.Equal(t, 170, info.Height)
	assert.Equal(t, "O", info.BloodType)
	assert.Equal(t, "東京都", info.Nationality)
	assert.Equal(t, 1989, time.Time(info.Birthday).Year())
	assert.Equal(t, 9, int(time.Time(info.Birthday).Month()))
	assert.Equal(t, 22, time.Time(info.Birthday).Day())
	assert.Equal(t, 2008, time.Time(info.DebutDate).Year())
	assert.Equal(t, 2, int(time.Time(info.DebutDate).Month())) // 只有年份 → 2 月 2 日占位
	assert.Equal(t, "羽田 あい（はねだ あい、1989年9月22日 - ）は、日本の女優。元AV女優、元グラビアアイドル。", info.Summary)
	assert.Empty(t, info.Aliases)
}

func TestParseCupSize(t *testing.T) {
	cases := map[string]string{
		"D":                   "D",
		"Ｆ":                   "F",
		"E65":                 "E",
		"D65(2024年時)":         "D",
		"Fカップ":                "F",
		"AA":                  "AA",
		"Ｅカップ（2024年時）":        "E",
		"右がF、左がG<ref>x</ref>": "",
		"":                    "",
		"不明":                  "",
	}
	for in, want := range cases {
		assert.Equalf(t, want, parseCupSize(in), "cup of %q", in)
	}
}

func TestParseAliases(t *testing.T) {
	aliases := parseAliases(`伊東める<Br>伊藤梅尔（中国圏表記）<ref>{{Cite web|title=x}}</ref>`, "Nia")
	assert.Equal(t, []string{"伊東める", "伊藤梅尔"}, aliases)

	aliases = parseAliases(`坂道 みる（旧名）、みる`, "Miru")
	assert.Equal(t, []string{"坂道みる", "みる"}, aliases)

	assert.Empty(t, parseAliases("", "x"))
}

func TestParseBloodTypeAndMeasurements(t *testing.T) {
	fields := map[string]string{
		"血液型":  `[[ABO式血液型| A型]]<ref name="x"/>`,
		"バスト":  "87cm",
		"ウエスト": "",
		"ヒップ":  "85",
		"生年":   "1989",
		"出身地":  "{{ROC-TW}}",
	}
	assert.Equal(t, "A", parseBloodType(fields["血液型"]))
	assert.Equal(t, "B:87 / W:- / H:85", formatMeasurements(fields))
	assert.Equal(t, "", parseCupSize(""))
}

func TestParseActorIDFromURL(t *testing.T) {
	p := New()
	id, err := p.ParseActorIDFromURL("https://ja.wikipedia.org/wiki/%E7%BE%BD%E7%94%B0%E3%81%82%E3%81%84")
	require.NoError(t, err)
	assert.Equal(t, "羽田あい", id)

	id, err = p.ParseActorIDFromURL("https://ja.wikipedia.org/?curid=1985812")
	require.NoError(t, err)
	assert.Equal(t, "1985812", id)

	id, err = p.ParseActorIDFromURL("https://ja.wikipedia.org/w/index.php?title=%E7%BE%BD%E7%94%B0%E3%81%82%E3%81%84")
	require.NoError(t, err)
	assert.Equal(t, "羽田あい", id)

	_, err = p.ParseActorIDFromURL("https://ja.wikipedia.org/")
	assert.Error(t, err)
}

func TestSearchActorExactTitle(t *testing.T) {
	server, requests := mockWikiServer(t, func(q map[string][]string) any {
		if q["titles"] == nil {
			t.Fatalf("unexpected request: %v", q)
		}
		return map[string]any{
			"query": map[string]any{
				"pages": map[string]any{
					"1985812": map[string]any{
						"pageid":  1985812,
						"ns":      0,
						"title":   "羽田あい",
						"fullurl": "https://ja.wikipedia.org/wiki/%E7%BE%BD%E7%94%B0%E3%81%82%E3%81%84",
						"revisions": []any{map[string]any{
							"slots": map[string]any{"main": map[string]any{"*": hanedaInfobox}},
						}},
					},
				},
			},
		}
	})
	defer server.Close()
	restore := useMockAPI(server.URL)
	defer restore()

	results, err := New().SearchActor("羽田あい")
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "1985812", results[0].ID)
	assert.Equal(t, "羽田あい", results[0].Name)
	assert.Equal(t, Name, results[0].Provider)
	assert.Equal(t, 1, *requests)
}

func TestSearchActorFallsBackToFullText(t *testing.T) {
	server, requests := mockWikiServer(t, func(q map[string][]string) any {
		switch {
		case q["titles"] != nil && len(q["titles"]) == 1 && q["titles"][0] == "三田真鈴":
			// 标题精确查询未命中。
			return map[string]any{
				"query": map[string]any{
					"pages": map[string]any{
						"-1": map[string]any{"ns": 0, "title": "三田真鈴", "missing": ""},
					},
				},
			}
		case q["list"] != nil && q["list"][0] == "search":
			return map[string]any{
				"query": map[string]any{
					"search": []any{
						map[string]any{"title": "三田真鈴", "pageid": 4913479},
						map[string]any{"title": "三田美吹", "pageid": 3649039},
					},
				},
			}
		case q["titles"] != nil:
			return map[string]any{
				"query": map[string]any{
					"pages": map[string]any{
						"4913479": map[string]any{
							"pageid":  4913479,
							"ns":      0,
							"title":   "三田真鈴",
							"fullurl": "https://ja.wikipedia.org/wiki/%E4%B8%89%E7%94%B0%E7%9C%9F%E9%88%B4",
							"revisions": []any{map[string]any{
								"slots": map[string]any{"main": map[string]any{"*": "{{AV女優\n|名前=三田 真鈴\n|カップ=F\n}}\n'''三田 真鈴'''は、日本のAV女優。"}},
							}},
						},
						"3649039": map[string]any{
							"pageid": 3649039, "ns": 0, "title": "三田美吹",
							"revisions": []any{map[string]any{
								"slots": map[string]any{"main": map[string]any{"*": "{{人物\n|名前=三田美吹\n}}"}},
							}},
						},
					},
				},
			}
		}
		t.Fatalf("unexpected request: %v", q)
		return nil
	})
	defer server.Close()
	restore := useMockAPI(server.URL)
	defer restore()

	results, err := New().SearchActor("三田真鈴")
	require.NoError(t, err)
	require.Len(t, results, 1)
	assert.Equal(t, "4913479", results[0].ID)
	assert.Equal(t, "三田真鈴", results[0].Name)
	assert.Equal(t, 3, *requests)
}

func TestGetActorInfoByID(t *testing.T) {
	server, _ := mockWikiServer(t, func(q map[string][]string) any {
		if q["pageids"] == nil || q["pageids"][0] != "1985812" {
			t.Fatalf("unexpected request: %v", q)
		}
		return map[string]any{
			"query": map[string]any{
				"pages": map[string]any{
					"1985812": map[string]any{
						"pageid":  1985812,
						"ns":      0,
						"title":   "羽田あい",
						"fullurl": "https://ja.wikipedia.org/wiki/%E7%BE%BD%E7%94%B0%E3%81%82%E3%81%84",
						"thumbnail": map[string]any{
							"source": "https://upload.wikimedia.org/thumb.jpg",
						},
						"revisions": []any{map[string]any{
							"slots": map[string]any{"main": map[string]any{"*": hanedaInfobox}},
						}},
					},
				},
			},
		}
	})
	defer server.Close()
	restore := useMockAPI(server.URL)
	defer restore()

	info, err := New().GetActorInfoByID("1985812")
	require.NoError(t, err)
	assert.Equal(t, "1985812", info.ID)
	assert.Equal(t, "羽田あい", info.Name)
	assert.Equal(t, "D", info.CupSize)
	assert.Equal(t, []string{"https://upload.wikimedia.org/thumb.jpg"}, []string(info.Images))
}

func TestGetActorInfoNotFound(t *testing.T) {
	server, _ := mockWikiServer(t, func(q map[string][]string) any {
		return map[string]any{
			"query": map[string]any{
				"pages": map[string]any{
					"-1": map[string]any{"ns": 0, "title": "不存在", "missing": ""},
				},
			},
		}
	})
	defer server.Close()
	restore := useMockAPI(server.URL)
	defer restore()

	_, err := New().GetActorInfoByID("不存在")
	assert.ErrorIs(t, err, provider.ErrInfoNotFound)
}

func mustPage(t *testing.T, v map[string]any) *wikiPage {
	t.Helper()
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	page := new(wikiPage)
	require.NoError(t, json.Unmarshal(raw, page))
	return page
}

func mockWikiServer(t *testing.T, respond func(q map[string][]string) any) (*httptest.Server, *int) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		q := r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(respond(q))
	}))
	return server, &requests
}

func useMockAPI(url string) func() {
	origURL, origInterval := apiURL, minRequestInterval
	apiURL, minRequestInterval = url, 0
	return func() {
		apiURL, minRequestInterval = origURL, origInterval
	}
}
