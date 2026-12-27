package index

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"testing"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "带 空格#1.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.DB.Close() })
	return s
}
func find(t *testing.T, s *Store, text string) Results {
	t.Helper()
	res, err := s.Search(context.Background(), Query{Text: text, Page: 1, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	return res
}
func TestQueryModes(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	pages := []Page{
		{URL: "https://zh.example.org/wiki/人工智能", Title: "人工智能", Kind: "knowledge", Summary: "人工智能与机器学习", Keywords: "machine learning"},
		{URL: "https://www.example.org/", Title: "Example", Body: "machine assisted learning 人工智能 搜索技术"},
		{URL: "https://otherexample.org/a", Title: "开发教程", Body: "C++ 机器学习 JavaScript", NoSnippet: true},
	}
	if err := s.Load(ctx, pages, false); err != nil {
		t.Fatal(err)
	}
	for q, n := range map[string]int{
		"什么是人工智能？": 2, "人工智能是什么": 2, "智能 人工": 2, "人工智商": 0,
		"site:example.org": 2, "site:zh.example.org 人工智能": 1,
		"机器学习 -开发": 1, "人工智能 -开发 -技术": 1, "C++": 1, "Ｃ＋＋": 1,
		`"machine learning"`: 1, "machine learning": 2, `"OR"`: 0, `"x" OR "*":`: 0,
	} {
		if r := find(t, s, q); r.Total != n {
			t.Errorf("query %q: %+v", q, r)
		}
	}
	if r := find(t, s, "C++"); r.Items[0].Snippet != "" {
		t.Error("nosnippet ignored")
	}
	for _, bad := range []string{"", "   ", "site:.*", "-only", "***", strings.Repeat("a", 161)} {
		if _, err := s.Search(ctx, Query{Text: bad, Page: 1, Size: 10}); !errors.Is(err, ErrQuery) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	res, err := s.Search(ctx, Query{Text: "人工智能", Kind: "site", Page: 1, Size: 1})
	if err != nil || res.Total != 1 || res.Items[0].Title != "Example" {
		t.Fatal(res, err)
	}
	res, err = s.Search(ctx, Query{Text: "人工智能", Page: 2, Size: 1})
	if err != nil || res.Total != 2 || len(res.Items) != 1 || res.Items[0].Title != "Example" {
		t.Fatal(res, err)
	}
}

func TestPageRankAndAnchors(t *testing.T) {
	r := pageRank([][]int{{1}, {}, {1}})
	if math.Abs(r[0]+r[1]+r[2]-1) > 1e-8 || r[1] <= r[0] || r[0] != r[2] {
		t.Fatal(r)
	}
	ctx := context.Background()
	s := testStore(t)
	p := []Page{
		{URL: "https://demo.test/from", Title: "Source", Links: []Link{{"/a", "天文知识"}}},
		{URL: "https://demo.test/a", Title: "Atlas", Body: "星系"},
		{URL: "https://demo.test/b", Title: "Volume", Body: "星系"},
	}
	if err := s.Load(ctx, p, false); err != nil {
		t.Fatal(err)
	}
	if r := find(t, s, "天文知识"); r.Total != 0 {
		t.Fatal(r)
	}
	if err := s.Rank(ctx); err != nil {
		t.Fatal(err)
	}
	if r := find(t, s, "天文知识"); r.Total != 1 || r.Items[0].Title != "Atlas" {
		t.Fatal(r)
	}
	if r := find(t, s, "星系"); r.Items[0].Authority <= r.Items[1].Authority {
		t.Fatal(r)
	}
	p[0].Links = nil
	if err := s.Load(ctx, p[:1], false); err != nil {
		t.Fatal(err)
	}
	if err := s.Rank(ctx); err != nil {
		t.Fatal(err)
	}
	if r := find(t, s, "天文知识"); r.Total != 0 {
		t.Fatal("stale anchor", r)
	}
}

func TestUpsertBootstrapAndMirrors(t *testing.T) {
	ctx := context.Background()
	s := testStore(t)
	seed := Page{URL: "https://demo.test/", Title: "旧名"}
	if err := s.Load(ctx, []Page{seed}, true); err != nil {
		t.Fatal(err)
	}
	dup := strings.Repeat("索引测试 ", 25) + "关键词" + strings.Repeat("测试 ", 25)
	all := []Page{
		{URL: seed.URL, Title: "新名", Body: dup},
		{URL: "https://mirror.test/", Title: "副本", Body: dup},
	}
	if err := s.Load(ctx, all, false); err != nil {
		t.Fatal(err)
	}
	if err := s.Load(ctx, []Page{seed}, true); err != nil {
		t.Fatal(err)
	}
	if r := find(t, s, "旧名"); r.Total != 0 {
		t.Fatal("stale posting", r)
	}
	if r := find(t, s, "关键词"); r.Total != 1 || !strings.Contains(r.Items[0].Snippet, "关键词") {
		t.Fatal(r)
	}
	if err := s.Load(ctx, []Page{seed, {URL: "file:///local", Title: "bad"}}, false); err == nil {
		t.Error("expected rollback")
	}
	if r := find(t, s, "新名"); r.Total != 1 {
		t.Fatal("partial commit", r)
	}
}
