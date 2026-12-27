package index

import (
	"context"
	"math"
	"strings"
)

// pageRank distributes dangling mass uniformly. Vertices are dense indices,
// not SQLite row IDs (which may have holes after deletes and redirects).
func pageRank(edges [][]int) []float64 {
	n := len(edges)
	if n == 0 {
		return nil
	}
	d := 0.85
	rank := make([]float64, n)
	next := make([]float64, n)
	for i := range rank {
		rank[i] = 1 / float64(n)
	}
	for step := 0; step < 60; step++ {
		clear(next)
		base := 1 - d
		for i, out := range edges {
			if len(out) == 0 {
				base += d * rank[i]
				continue
			}
			share := d * rank[i] / float64(len(out))
			for _, j := range out {
				next[j] += share
			}
		}
		delta := 0.0
		for i := range rank {
			next[i] += base / float64(n)
			delta += math.Abs(next[i] - rank[i])
		}
		rank, next = next, rank
		if delta < 1e-9 {
			break
		}
	}
	return rank
}

// Rank is an offline pass over local edges. New scores and incoming anchor
// postings become visible together. Readers keep the previous WAL snapshot.
func (s *Store) Rank(ctx context.Context) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT id FROM pages ORDER BY id")
	if err != nil {
		return err
	}
	var ids []int64
	pos := map[int64]int{}
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			return err
		}
		pos[id] = len(ids)
		ids = append(ids, id)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	edges := make([][]int, len(ids))
	anchors := make([]string, len(ids))
	rows, err = tx.Query(`SELECT l.src,p.id,l.anchor FROM links l LEFT JOIN redirects r ON r.url=l.dst
	JOIN pages p ON p.url=coalesce(r.target,l.dst) WHERE l.src!=p.id ORDER BY l.src,p.id,l.dst`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var from, to int64
		var text string
		if err = rows.Scan(&from, &to, &text); err != nil {
			return err
		}
		i, j := pos[from], pos[to]
		out := edges[i]
		if len(out) > 0 && out[len(out)-1] == j {
			continue
		}
		edges[i] = append(out, j)
		if text != "" && len(anchors[j]) < 2000 && !strings.Contains(anchors[j], text) {
			anchors[j] += text + " "
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for i, score := range pageRank(edges) {
		id := ids[i]
		result, err := tx.Exec("UPDATE pages SET anchors=?,authority=? WHERE id=? AND anchors<>?", anchors[i], score, id, anchors[i])
		if err != nil {
			return err
		}
		if changed, _ := result.RowsAffected(); changed == 0 {
			if _, err = tx.Exec("UPDATE pages SET authority=? WHERE id=?", score, id); err != nil {
				return err
			}
			continue
		}
		var p Page
		if err = tx.QueryRow("SELECT url,title,keywords,summary,body FROM pages WHERE id=?", id).Scan(&p.URL, &p.Title, &p.Keywords, &p.Summary, &p.Body); err != nil {
			return err
		}
		if err = writeTerms(tx, id, p, anchors[i]); err != nil {
			return err
		}
	}
	return tx.Commit()
}
