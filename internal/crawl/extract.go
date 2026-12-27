package crawl

import (
	"io"
	"net/url"
	"strings"

	"golang.org/x/net/html"

	"github.com/sinxy-sai/Vistrel/internal/index"
	"github.com/sinxy-sai/Vistrel/internal/weburl"
)

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
func compact(s string) string { return strings.Join(strings.Fields(s), " ") }
func follow(n *html.Node) bool {
	for _, rel := range strings.Fields(strings.ToLower(attr(n, "rel"))) {
		if rel == "nofollow" || rel == "sponsored" || rel == "ugc" {
			return false
		}
	}
	return true
}
func nodeText(n *html.Node) string {
	var b strings.Builder
	var visit func(*html.Node)
	visit = func(v *html.Node) {
		if b.Len() > 4096 {
			return
		}
		if v.Type == html.TextNode {
			b.WriteString(v.Data)
		}
		for c := v.FirstChild; c != nil; c = c.NextSibling {
			visit(c)
		}
	}
	visit(n)
	return compact(b.String())
}

type directives struct{ noindex, nofollow, nosnippet bool }

func (d *directives) apply(value string) {
	for _, v := range strings.Fields(strings.ReplaceAll(strings.ToLower(value), ",", " ")) {
		switch v {
		case "none":
			d.noindex, d.nofollow = true, true
		case "noindex":
			d.noindex = true
		case "nofollow":
			d.nofollow = true
		case "nosnippet", "max-snippet:0":
			d.nosnippet = true
		}
	}
}

func extract(reader io.Reader, u *url.URL, headers []string) (index.Page, directives, error) {
	root, err := html.Parse(reader)
	p := index.Page{URL: u.String()}
	var d directives
	if err != nil {
		return p, d, err
	}
	for _, h := range headers {
		d.apply(h)
	}
	var body strings.Builder
	var heading, lead string
	base := u
	seen := make(map[string]bool)
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, hidden bool) {
		if n.Type == html.TextNode && !hidden && body.Len() < 300000 {
			body.WriteString(n.Data)
		}
		if n.Type == html.ElementNode {
			switch n.Data {
			case "script", "style", "template", "svg", "noscript", "iframe", "canvas", "form":
				return
			case "head", "nav", "footer", "aside", "header":
				hidden = true
			case "title":
				if p.Title == "" {
					p.Title = nodeText(n)
				}
				return
			case "h1":
				if heading == "" {
					heading = nodeText(n)
				}
			case "p":
				if !hidden && lead == "" {
					t := nodeText(n)
					if len(t) > 45 {
						lead = t
					}
				}
			case "meta":
				name := strings.ToLower(attr(n, "name"))
				content := compact(attr(n, "content"))
				if name == "robots" || name == "vistrelbot" {
					d.apply(content)
				}
				if name == "description" || p.Summary == "" && attr(n, "property") == "og:description" {
					p.Summary = content
				}
			case "base":
				if b, err := weburl.Parse(attr(n, "href"), u); err == nil && base == u {
					base = b
				}
			case "a":
				if len(p.Links) >= 300 || !follow(n) {
					break
				}
				if link, err := weburl.Parse(attr(n, "href"), base); err == nil && weburl.HTMLCandidate(link) {
					key := link.String()
					if !seen[key] && key != p.URL {
						seen[key] = true
						p.Links = append(p.Links, index.Link{URL: key, Text: index.Clip(nodeText(n), 120)})
					}
				}
			}
			switch n.Data {
			case "p", "br", "div", "article", "main", "section", "td", "li", "h1", "h2", "h3", "h4", "pre", "tr":
				if !hidden {
					body.WriteByte(' ')
					defer body.WriteByte(' ')
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, hidden)
		}
	}
	walk(root, false)
	if p.Title == "" {
		p.Title = heading
	}
	if p.Title == "" {
		p.Title = u.Hostname()
	}
	if p.Summary == "" {
		p.Summary = lead
	}
	p.Body = compact(body.String())
	p.NoSnippet = d.nosnippet
	if d.nofollow {
		p.Links = nil
	}
	return p, d, nil
}
