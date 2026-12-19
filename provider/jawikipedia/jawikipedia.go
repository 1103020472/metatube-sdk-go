package jawikipedia

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/text/language"
	"golang.org/x/text/unicode/norm"
	dt "gorm.io/datatypes"

	"github.com/1103020472/metatube-sdk-go/common/fetch"
	"github.com/1103020472/metatube-sdk-go/common/parser"
	"github.com/1103020472/metatube-sdk-go/model"
	"github.com/1103020472/metatube-sdk-go/provider"
	"github.com/1103020472/metatube-sdk-go/provider/internal/scraper"
)

var (
	_ provider.ActorProvider = (*JWikipedia)(nil)
	_ provider.ActorSearcher = (*JWikipedia)(nil)
)

const (
	Name     = "JA-Wikipedia"
	Priority = 1000 - 0.5
)

const (
	baseURL     = "https://ja.wikipedia.org/"
	userAgent   = "MetaTube/1.0 (https://github.com/1103020472/metatube-sdk-go)"
	searchLimit = 5
)

// 维基媒体 API 建议串行请求；保持最小间隔，429 交给 fetch 的重试逻辑（尊重 Retry-After）。
var minRequestInterval = time.Second

// apiURL 为变量便于离线测试替换为 httptest 服务。
var apiURL = "https://ja.wikipedia.org/w/api.php"

type JWikipedia struct {
	*fetch.Fetcher
	*scraper.Scraper

	mu          sync.Mutex
	lastRequest time.Time
}

func New() *JWikipedia {
	return &JWikipedia{
		Fetcher: fetch.Default(&fetch.Config{
			UserAgent: userAgent,
			Timeout:   30 * time.Second,
		}),
		Scraper: scraper.NewDefaultScraper(
			Name, baseURL, Priority, language.Japanese,
			scraper.WithDisableCookies(),
		),
	}
}

func (w *JWikipedia) NormalizeActorID(id string) string {
	return strings.TrimSpace(id)
}

// ParseActorIDFromURL 从维基条目 URL 提取 ID：优先 curid/title 参数，其次 /wiki/<title>。
func (w *JWikipedia) ParseActorIDFromURL(rawURL string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return "", err
	}
	if id := strings.TrimSpace(u.Query().Get("curid")); id != "" {
		return id, nil
	}
	if title := strings.TrimSpace(u.Query().Get("title")); title != "" {
		return title, nil
	}
	const wikiPrefix = "/wiki/"
	if i := strings.Index(u.Path, wikiPrefix); i >= 0 {
		title := u.Path[i+len(wikiPrefix):]
		if decoded, err := url.PathUnescape(title); err == nil {
			title = decoded
		}
		if title = strings.TrimSpace(title); title != "" {
			return title, nil
		}
	}
	return "", provider.ErrInvalidURL
}

func (w *JWikipedia) GetActorInfoByURL(rawURL string) (*model.ActorInfo, error) {
	id, err := w.ParseActorIDFromURL(rawURL)
	if err != nil {
		return nil, err
	}
	return w.GetActorInfoByID(id)
}

// GetActorInfoByID 支持页面 ID（纯数字）或条目标题。
func (w *JWikipedia) GetActorInfoByID(id string) (*model.ActorInfo, error) {
	id = w.NormalizeActorID(id)
	if id == "" {
		return nil, provider.ErrInvalidID
	}
	var (
		resp *apiResponse
		err  error
	)
	if isPageID(id) {
		resp, err = w.fetchPages([]string{id}, nil)
	} else {
		resp, err = w.fetchPages(nil, []string{id})
	}
	if err != nil {
		return nil, err
	}
	for _, page := range resp.pages() {
		if page.PageID == 0 || page.NS != 0 {
			continue
		}
		return buildActorInfo(&page), nil
	}
	return nil, provider.ErrInfoNotFound
}

func (w *JWikipedia) SearchActor(keyword string) (results []*model.ActorSearchResult, err error) {
	keyword = strings.TrimSpace(keyword)
	if keyword == "" {
		return nil, nil
	}

	// 1. 先按标题精确匹配（含重定向），命中只需 1 次请求。
	resp, err := w.fetchPages(nil, []string{keyword})
	if err != nil {
		return nil, err
	}
	results = collectSearchResults(resp.pages(), keyword)
	if len(results) > 0 {
		return results, nil
	}

	// 2. 标题没命中再用全文搜索（如别名、消歧义后缀），取候选条目的首段校验。
	hits, err := w.searchTitles(keyword)
	if err != nil {
		return nil, err
	}
	titles := make([]string, 0, len(hits))
	for _, hit := range hits {
		if t := strings.TrimSpace(hit.Title); t != "" {
			titles = append(titles, t)
		}
	}
	if len(titles) == 0 {
		return nil, nil
	}
	resp, err = w.fetchPages(nil, titles)
	if err != nil {
		return nil, err
	}
	return collectSearchResults(resp.pages(), keyword), nil
}

func collectSearchResults(pages []wikiPage, keyword string) []*model.ActorSearchResult {
	results := make([]*model.ActorSearchResult, 0, len(pages))
	for i := range pages {
		page := &pages[i]
		if page.PageID == 0 || page.NS != 0 {
			continue
		}
		// 只接受带{{AV女優}}信息框的条目，避免同名非演员条目混进搜索结果。
		if _, ok := extractActorInfobox(page.content()); !ok {
			continue
		}
		info := buildActorInfo(page)
		if info == nil || info.Name == "" || !matchesKeyword(info, page.Title, keyword) {
			continue
		}
		results = append(results, &model.ActorSearchResult{
			ID:       info.ID,
			Name:     info.Name,
			Provider: Name,
			Homepage: info.Homepage,
			Aliases:  info.Aliases,
			Images:   info.Images,
		})
	}
	return results
}

func matchesKeyword(info *model.ActorInfo, title, keyword string) bool {
	key := normalizeForMatch(keyword)
	if key == "" {
		return false
	}
	if normalizeForMatch(info.Name) == key {
		return true
	}
	if normalizeForMatch(title) == key || normalizeForMatch(stripDisambiguator(title)) == key {
		return true
	}
	for _, alias := range info.Aliases {
		if normalizeForMatch(alias) == key {
			return true
		}
	}
	return false
}

func normalizeForMatch(s string) string {
	s = norm.NFKC.String(s)
	s = strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
	return strings.ToLower(s)
}

func isPageID(id string) bool {
	if id == "" {
		return false
	}
	for _, r := range id {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// ===========================================================
// MediaWiki API

type apiResponse struct {
	Query struct {
		Pages  map[string]wikiPage `json:"pages"`
		Search []wikiSearchHit     `json:"search"`
	} `json:"query"`
}

func (r *apiResponse) pages() []wikiPage {
	out := make([]wikiPage, 0, len(r.Query.Pages))
	for _, p := range r.Query.Pages {
		out = append(out, p)
	}
	return out
}

type wikiPage struct {
	PageID    int    `json:"pageid"`
	NS        int    `json:"ns"`
	Title     string `json:"title"`
	FullURL   string `json:"fullurl"`
	Thumbnail *struct {
		Source string `json:"source"`
	} `json:"thumbnail"`
	Revisions []struct {
		Slots struct {
			Main struct {
				Content string `json:"*"`
			} `json:"main"`
		} `json:"slots"`
	} `json:"revisions"`
}

func (p *wikiPage) content() string {
	if len(p.Revisions) == 0 {
		return ""
	}
	return p.Revisions[0].Slots.Main.Content
}

type wikiSearchHit struct {
	Title  string `json:"title"`
	PageID int    `json:"pageid"`
}

func (w *JWikipedia) throttle() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.lastRequest.IsZero() {
		if wait := minRequestInterval - time.Since(w.lastRequest); wait > 0 {
			time.Sleep(wait)
		}
	}
	w.lastRequest = time.Now()
}

func (w *JWikipedia) apiQuery(params url.Values) (*apiResponse, error) {
	params.Set("action", "query")
	params.Set("format", "json")
	w.throttle()
	resp, err := w.Get(apiURL + "?" + params.Encode())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data := new(apiResponse)
	if err := json.NewDecoder(resp.Body).Decode(data); err != nil {
		return nil, err
	}
	return data, nil
}

// fetchPages 批量取条目首页（含信息框），支持按 pageids 或 titles 查询。
func (w *JWikipedia) fetchPages(ids, titles []string) (*apiResponse, error) {
	params := url.Values{}
	params.Set("prop", "pageimages|revisions|info")
	params.Set("inprop", "url")
	params.Set("piprop", "thumbnail")
	params.Set("pithumbsize", "500")
	params.Set("rvprop", "content")
	params.Set("rvslots", "main")
	params.Set("rvsection", "0")
	params.Set("redirects", "1")
	if len(ids) > 0 {
		params.Set("pageids", strings.Join(ids, "|"))
	} else if len(titles) > 0 {
		params.Set("titles", strings.Join(titles, "|"))
	} else {
		return nil, provider.ErrInvalidID
	}
	return w.apiQuery(params)
}

func (w *JWikipedia) searchTitles(keyword string) ([]wikiSearchHit, error) {
	params := url.Values{}
	params.Set("list", "search")
	params.Set("srsearch", keyword)
	params.Set("srlimit", strconv.Itoa(searchLimit))
	params.Set("srnamespace", "0")
	resp, err := w.apiQuery(params)
	if err != nil {
		return nil, err
	}
	return resp.Query.Search, nil
}

// ===========================================================
// 信息框解析

var (
	reActorInfobox    = regexp.MustCompile(`\{\{\s*AV女優\s*[|\n}]`)
	reHTMLComment     = regexp.MustCompile(`(?s)<!--.*?-->`)
	reRefTag          = regexp.MustCompile(`(?is)<ref\b[^>]*/>|<ref\b[^>]*>.*?</ref>`)
	reBrTag           = regexp.MustCompile(`(?i)<br\s*/?>`)
	reHTMLTag         = regexp.MustCompile(`<[^>]+>`)
	reWikiLink        = regexp.MustCompile(`\[\[([^\[\]]+)\]\]`)
	reExternalLink    = regexp.MustCompile(`\[(?:https?:)?//[^\s\]]+\s*([^\]]*)\]`)
	reWhitespaceRun   = regexp.MustCompile(`\s+`)
	reTrailingParen   = regexp.MustCompile(`[（(][^（）()]*[）)]\s*$`)
	reWikiDate        = regexp.MustCompile(`(\d{4})\s*年(?:\s*(\d{1,2})\s*月(?:\s*(\d{1,2})\s*日)?)?`)
	reFirstInt        = regexp.MustCompile(`\d+`)
	reAliasSeparators = regexp.MustCompile(`[\n、,，/／]`)
	reCupLetters      = regexp.MustCompile(`^([A-Za-zＡ-Ｚａ-ｚ]{1,2})`)
)

// extractActorInfobox 截取 {{AV女優 ...}} 模板（按括号深度配对）。
func extractActorInfobox(content string) (string, bool) {
	loc := reActorInfobox.FindStringIndex(content)
	if loc == nil {
		return "", false
	}
	start := strings.Index(content[loc[0]:], "{{") + loc[0]
	return extractBalancedTemplate(content, start), true
}

func extractBalancedTemplate(s string, start int) string {
	depth := 0
	for i := start; i < len(s)-1; i++ {
		switch {
		case s[i] == '{' && s[i+1] == '{':
			depth++
			i++
		case s[i] == '}' && s[i+1] == '}':
			depth--
			i++
			if depth <= 0 {
				return s[start : i+1]
			}
		}
	}
	return s[start:]
}

func parseTemplateFields(tpl string) map[string]string {
	fields := make(map[string]string)
	tpl = reHTMLComment.ReplaceAllString(tpl, "")
	tpl = reRefTag.ReplaceAllString(tpl, "")
	body := strings.TrimSpace(tpl)
	body = strings.TrimPrefix(body, "{{")
	body = strings.TrimSuffix(body, "}}")
	parts := splitTopLevelParams(body)
	for _, part := range parts[1:] {
		key, value, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" {
			continue
		}
		if existing, found := fields[key]; !found || strings.TrimSpace(existing) == "" {
			fields[key] = value
		}
	}
	return fields
}

// splitTopLevelParams 按顶层 | 切分模板参数，忽略嵌套模板/链接内部的 |。
func splitTopLevelParams(s string) []string {
	var (
		parts []string
		start int
		tpl   int
		link  int
	)
	for i := 0; i < len(s); i++ {
		switch {
		case i+1 < len(s) && s[i] == '{' && s[i+1] == '{':
			tpl++
			i++
		case i+1 < len(s) && s[i] == '}' && s[i+1] == '}':
			if tpl > 0 {
				tpl--
			}
			i++
		case i+1 < len(s) && s[i] == '[' && s[i+1] == '[':
			link++
			i++
		case i+1 < len(s) && s[i] == ']' && s[i+1] == ']':
			if link > 0 {
				link--
			}
			i++
		case s[i] == '|' && tpl == 0 && link == 0:
			parts = append(parts, s[start:i])
			start = i + 1
		}
	}
	parts = append(parts, s[start:])
	return parts
}

func stripTemplates(s string) string {
	for {
		start := strings.Index(s, "{{")
		if start < 0 {
			return s
		}
		tpl := extractBalancedTemplate(s, start)
		if tpl == "" {
			return s
		}
		s = s[:start] + s[start+len(tpl):]
	}
}

func replaceWikiLink(m string) string {
	inner := m[2 : len(m)-2]
	lower := strings.ToLower(strings.TrimSpace(inner))
	for _, prefix := range []string{"file:", "ファイル:", "画像:", "category:", "カテゴリ:"} {
		if strings.HasPrefix(lower, prefix) {
			return ""
		}
	}
	if i := strings.Index(inner, "|"); i >= 0 {
		return inner[i+1:]
	}
	if i := strings.Index(inner, "#"); i >= 0 {
		return inner[:i]
	}
	return inner
}

// cleanWikiText 把信息框/正文里的 wiki markup 清洗成纯文本。
func cleanWikiText(s string) string {
	s = reHTMLComment.ReplaceAllString(s, "")
	s = reRefTag.ReplaceAllString(s, "")
	s = reBrTag.ReplaceAllString(s, "\n")
	s = stripTemplates(s)
	s = reWikiLink.ReplaceAllStringFunc(s, replaceWikiLink)
	s = reExternalLink.ReplaceAllString(s, "$1")
	s = strings.ReplaceAll(s, "'''", "")
	s = strings.ReplaceAll(s, "''", "")
	s = reHTMLTag.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "&nbsp;", " ")
	s = strings.ReplaceAll(s, "&amp;", "&")
	return s
}

func cleanField(s string) string {
	s = cleanWikiText(s)
	s = reWhitespaceRun.ReplaceAllString(s, " ")
	return strings.TrimSpace(s)
}

func removeWhitespace(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s)
}

func stripDisambiguator(title string) string {
	return strings.TrimSpace(reTrailingParen.ReplaceAllString(title, ""))
}

func firstInt(s string) int {
	n, _ := strconv.Atoi(reFirstInt.FindString(s))
	return n
}

func buildActorInfo(page *wikiPage) *model.ActorInfo {
	if page.PageID == 0 {
		return nil
	}
	content := page.content()
	var fields map[string]string
	if tpl, ok := extractActorInfobox(content); ok {
		fields = parseTemplateFields(tpl)
	}
	info := &model.ActorInfo{
		ID:       strconv.Itoa(page.PageID),
		Provider: Name,
		Homepage: page.FullURL,
		Aliases:  []string{},
		Images:   []string{},
	}
	if info.Homepage == "" {
		title := strings.ReplaceAll(page.Title, " ", "_")
		info.Homepage = baseURL + "wiki/" + url.PathEscape(title)
	}
	name := removeWhitespace(cleanField(fields["名前"]))
	if name == "" {
		name = removeWhitespace(stripDisambiguator(page.Title))
	}
	if name == "" {
		name = page.Title
	}
	info.Name = name

	if len(fields) > 0 {
		info.Birthday = parseBirthday(fields)
		info.DebutDate = parseDebutDate(fields["デビュー"])
		info.Height = firstInt(cleanField(fields["身長"]))
		info.BloodType = parseBloodType(fields["血液型"])
		info.Nationality = strings.Trim(cleanField(fields["出身地"]), "・ ")
		info.CupSize = parseCupSize(fields["カップ"])
		info.Measurements = formatMeasurements(fields)
		info.Aliases = parseAliases(fields["別名"], name)
	}
	if page.Thumbnail != nil && strings.TrimSpace(page.Thumbnail.Source) != "" {
		info.Images = append(info.Images, strings.TrimSpace(page.Thumbnail.Source))
	}
	info.Summary = extractLeadSummary(content)
	return info
}

func composeDate(year, month, day int) dt.Date {
	if year <= 0 {
		return dt.Date{}
	}
	// 只有年份（或年月）时沿用 av-league 的占位约定：月/日未知记 2 月 2 日，
	// 插件端 GetRealBirthday 会把它当「只公布年份」处理。
	if month < 1 || month > 12 {
		month, day = 2, 2
	}
	if day < 1 || day > 31 {
		day = 2
	}
	return dt.Date(time.Date(year, time.Month(month), day, 0, 0, 0, 0, time.UTC))
}

func parseBirthday(fields map[string]string) dt.Date {
	return composeDate(
		firstInt(cleanField(fields["生年"])),
		firstInt(cleanField(fields["生月"])),
		firstInt(cleanField(fields["生日"])),
	)
}

func parseDebutDate(value string) dt.Date {
	s := cleanField(value)
	if s == "" {
		return dt.Date{}
	}
	if m := reWikiDate.FindStringSubmatch(s); m != nil {
		return composeDate(firstInt(m[1]), firstInt(m[2]), firstInt(m[3]))
	}
	if t := parser.ParseTime(s); !t.IsZero() {
		return dt.Date(t)
	}
	return dt.Date{}
}

func parseBloodType(value string) string {
	s := cleanField(value)
	s = strings.TrimSpace(strings.TrimSuffix(s, "型"))
	switch s {
	case "", "不明", "なし", "-":
		return ""
	}
	return s
}

// parseCupSize 只取开头的罩杯字母（半角大写，1~2 个字母）。
// "D" / "Ｆ" / "E65" / "D65(2024年時)" → "D"/"F"/"E"/"D"；
// 左右不一致（如「右がF、左がG」）等无法确定的值返回空，不能猜。
func parseCupSize(value string) string {
	s := strings.TrimSpace(cleanField(value))
	if s == "" {
		return ""
	}
	m := reCupLetters.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	return strings.ToUpper(norm.NFKC.String(m[1]))
}

func formatMeasurements(fields map[string]string) string {
	bust := firstInt(cleanField(fields["バスト"]))
	waist := firstInt(cleanField(fields["ウエスト"]))
	hip := firstInt(cleanField(fields["ヒップ"]))
	if bust == 0 && waist == 0 && hip == 0 {
		return ""
	}
	f := func(v int) interface{} {
		if v == 0 {
			return "-"
		}
		return v
	}
	return fmt.Sprintf("B:%v / W:%v / H:%v", f(bust), f(waist), f(hip))
}

func parseAliases(value, name string) []string {
	s := cleanWikiText(value)
	if strings.TrimSpace(s) == "" {
		return []string{}
	}
	out := make([]string, 0, 4)
	seen := make(map[string]struct{}, 4)
	for _, part := range reAliasSeparators.Split(s, -1) {
		alias := strings.TrimSpace(part)
		for {
			trimmed := strings.TrimSpace(reTrailingParen.ReplaceAllString(alias, ""))
			if trimmed == alias {
				break
			}
			alias = trimmed
		}
		alias = removeWhitespace(alias)
		if alias == "" || alias == name {
			continue
		}
		if _, dup := seen[alias]; dup {
			continue
		}
		seen[alias] = struct{}{}
		out = append(out, alias)
	}
	return out
}

func extractLeadSummary(content string) string {
	if tpl, ok := extractActorInfobox(content); ok {
		content = strings.Replace(content, tpl, "", 1)
	}
	s := cleanWikiText(content)
	lines := strings.Split(s, "\n")
	out := make([]string, 0, 4)
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "==") || strings.HasPrefix(line, "{|") || strings.HasPrefix(line, "|}") {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

func init() {
	provider.Register(Name, New)
}
