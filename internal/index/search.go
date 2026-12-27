package index

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

type Query struct {
	Text, Kind string
	Page, Size int
}
type Result struct {
	URL       string  `json:"url"`
	Title     string  `json:"title"`
	Host      string  `json:"host"`
	Kind      string  `json:"kind"`
	Source    string  `json:"source"`
	Snippet   string  `json:"snippet"`
	Updated   int64   `json:"updated"`
	Score     float64 `json:"score"`
	Authority float64 `json:"pagerank"`
}
type Results struct {
	Query      string   `json:"query"`
	Page       int      `json:"page"`
	Size       int      `json:"size"`
	Total      int      `json:"total"`
	Elapsed    float64  `json:"ms"`
	Highlights []string `json:"highlights"`
	Items      []Result `json:"items"`
}

var ErrQuery = errors.New("请输入有效关键词或 site:域名，最多 160 个字符，每页 1–30 条")
var parts = regexp.MustCompile(`-?"[^"]*"|[^\s"]+`)
var domains = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*$`)
var symbols = strings.NewReplacer("c++", "cplusplus", "c#", "csharp")

func normalize(s string) string { return strings.ToLower(norm.NFKC.String(s)) }

// One Han character per position preserves phrase boundaries without a
// dictionary. A contiguous query like 搜索引擎 compiles to "搜 索 引 擎".
func tokens(s string) string {
	var b strings.Builder
	start := true
	for _, r := range symbols.Replace(normalize(s)) {
		han := unicode.Is(unicode.Han, r)
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r) {
			start = true
			continue
		}
		if b.Len() != 0 && (start || han) {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
		start = han
	}
	return b.String()
}

type expression struct {
	match, site, plain string
	words              []string
	nav                bool
}

func parseQuery(raw string) (expression, error) {
	var e expression
	if utf8.RuneCountInString(raw) > 160 || !utf8.ValidString(raw) {
		return e, ErrQuery
	}
	raw = normalize(strings.TrimSpace(raw))
	raw = strings.NewReplacer("“", "\"", "”", "\"").Replace(raw)
	var positive, negative []string
	for _, piece := range parts.FindAllString(raw, -1) {
		if strings.HasPrefix(piece, "site:") {
			e.site = strings.TrimSuffix(strings.TrimPrefix(piece, "site:"), ".")
			if !domains.MatchString(e.site) {
				return e, ErrQuery
			}
			continue
		}
		exclude := strings.HasPrefix(piece, "-")
		piece = strings.TrimPrefix(piece, "-")
		if !exclude && !strings.HasPrefix(piece, `"`) {
			piece = strings.TrimSuffix(strings.TrimSuffix(piece, "?"), "。")
			piece = strings.TrimPrefix(piece, "什么是")
			piece = strings.TrimSuffix(piece, "是什么")
			piece = strings.TrimPrefix(piece, "谁是")
			piece = strings.TrimSuffix(piece, "是谁")
			for _, suffix := range []string{"官方网站", "官网"} {
				if strings.HasSuffix(piece, suffix) {
					e.nav = true
					piece = strings.TrimSuffix(piece, suffix)
					break
				}
			}
		}
		piece = strings.Trim(piece, `"`)
		t := tokens(piece)
		if t == "" {
			continue
		}
		clause := `"` + t + `"`
		if exclude {
			negative = append(negative, clause)
			continue
		}
		positive = append(positive, clause)
		e.words = append(e.words, piece)
	}
	if len(positive) == 0 && (e.site == "" || len(negative) > 0) {
		return e, ErrQuery
	}
	e.plain = strings.Join(e.words, " ")
	e.match = strings.Join(positive, " AND ")
	for _, v := range negative {
		e.match = "(" + e.match + ") NOT " + v
	}
	return e, nil
}

// The query only loads bodies for the requested page. Fingerprints collapse
// identical mirrors after scoring so the strongest representative survives.
func (s *Store) Search(ctx context.Context, q Query) (Results, error) {
	begin := time.Now()
	res := Results{Query: q.Text, Page: q.Page, Size: q.Size, Items: []Result{}}
	if q.Page < 1 || q.Page > 100000 || q.Size < 1 || q.Size > 30 {
		return res, ErrQuery
	}
	e, err := parseQuery(q.Text)
	if err != nil {
		return res, err
	}
	res.Highlights = e.words
	from, score := "pages p", "0.0"
	var args []any
	var clauses []string
	if e.match != "" {
		from = "terms JOIN pages p ON p.id=terms.rowid"
		score = "-bm25(terms,10.0,5.0,3.0,1.0,4.0)"
		clauses = append(clauses, "terms MATCH ?")
		args = append(args, e.match)
	}
	if e.site != "" {
		clauses = append(clauses, "(host=? OR host LIKE ?)")
		args = append(args, e.site, "%."+e.site)
	}
	switch q.Kind {
	case "", "all":
	case "knowledge", "site", "web":
		clauses = append(clauses, "kind=?")
		args = append(args, q.Kind)
	default:
		return res, ErrQuery
	}
	tx, err := s.DB.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return res, err
	}
	defer tx.Rollback()
	var n int
	if err = tx.QueryRow("SELECT count(*) FROM pages").Scan(&n); err != nil {
		return res, err
	}
	rows, err := tx.Query("SELECT p.id,p.url,p.title,p.host,p.kind,p.source,p.updated,p.authority,p.fingerprint,"+score+" FROM "+from+" WHERE "+strings.Join(clauses, " AND "), args...)
	if err != nil {
		return res, err
	}
	type match struct {
		id int64
		r  Result
	}
	best := map[string]match{}
	for rows.Next() {
		var m match
		var digest string
		var bm float64
		r := &m.r
		if err = rows.Scan(&m.id, &r.URL, &r.Title, &r.Host, &r.Kind, &r.Source, &r.Updated, &r.Authority, &digest, &bm); err != nil {
			return res, err
		}
		title := normalize(r.Title)
		host := strings.TrimPrefix(r.Host, "www.")
		name, _, _ := strings.Cut(host, ".")
		// BM25 determines topical relevance. Bound the graph signal so a
		// popular homepage cannot win every query with a marginal match.
		r.Score = bm + math.Min(1.6, 0.55*math.Log1p(r.Authority*float64(n)))
		if e.plain != "" {
			switch {
			case title == e.plain:
				r.Score += 7
			case strings.HasPrefix(title, e.plain):
				r.Score += 3.5
			case strings.Contains(title, e.plain):
				r.Score += 2
			}
			if r.Kind == "site" && (host == e.plain || r.Host == e.plain || name == e.plain) {
				r.Score += 9
			}
			if e.nav && r.Kind == "site" {
				r.Score += 6
			}
		}
		if old, ok := best[digest]; !ok || r.Score > old.r.Score || r.Score == old.r.Score && r.URL < old.r.URL {
			best[digest] = m
		}
	}
	if err = rows.Err(); err != nil {
		return res, err
	}
	matches := make([]match, 0, len(best))
	for _, m := range best {
		matches = append(matches, m)
	}
	sort.Slice(matches, func(i, j int) bool {
		a, b := matches[i].r, matches[j].r
		if a.Score == b.Score {
			return a.URL < b.URL
		}
		return a.Score > b.Score
	})
	res.Total = len(matches)
	start := (q.Page - 1) * q.Size
	for i := start; i < min(start+q.Size, res.Total); i++ {
		m := matches[i]
		var summary, body string
		var hidden bool
		if err = tx.QueryRow("SELECT summary,body,nosnippet FROM pages WHERE id=?", m.id).Scan(&summary, &body, &hidden); err != nil {
			return res, err
		}
		if !hidden {
			m.r.Snippet = snippet(summary, body, e.words)
		}
		res.Items = append(res.Items, m.r)
	}
	res.Elapsed = float64(time.Since(begin).Microseconds()) / 1000
	return res, nil
}

func snippet(summary, body string, words []string) string {
	s := summary
	if s == "" {
		s = body
	}
	offset := 0
outer:
	for _, candidate := range []string{summary, body} {
		lower := strings.ToLower(candidate)
		for _, w := range words {
			if i := strings.Index(lower, w); i >= 0 {
				s = candidate
				offset = max(0, utf8.RuneCountInString(lower[:i])-42)
				break outer
			}
		}
	}
	r := []rune(s)
	offset = min(offset, max(len(r)-170, 0))
	end := min(len(r), offset+170)
	out := string(r[offset:end])
	if offset > 0 {
		out = "…" + out
	}
	if end < len(r) {
		out += "…"
	}
	return out
}

func (s *Store) Suggest(ctx context.Context, raw string) ([]string, error) {
	word := strings.TrimSpace(normalize(raw))
	out := []string{}
	if word == "" || utf8.RuneCountInString(word) > 80 {
		return out, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT title FROM pages
	WHERE length(title)<=160 AND (instr(lower(title),?) OR instr(lower(keywords),?))
	ORDER BY (lower(title)=?) DESC,(instr(lower(title),?)=1) DESC, authority DESC,length(title),title LIMIT 6`, word, word, word, word)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var title string
		if err = rows.Scan(&title); err != nil {
			return nil, err
		}
		out = append(out, title)
	}
	return out, rows.Err()
}
