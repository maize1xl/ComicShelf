package main

import (
	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"sort"
	"strings"
)

func (a api) collectionPreference(c *gin.Context) {
	if c.GetBool("token") {
		fail(c, 403, "请使用账号登录")
		return
	}
	id := c.Param("id")
	if !a.allowObject(c, "series", id) {
		return
	}
	user := c.MustGet("admin").(db.AdminRow).ID
	sql := `INSERT INTO collection_preferences(user_id,series_id) VALUES($1,$2::uuid) ON CONFLICT DO NOTHING`
	if c.Request.Method == "DELETE" {
		sql = `DELETE FROM collection_preferences WHERE user_id=$1 AND series_id=$2::uuid`
	}
	if _, err := a.pool.Exec(c.Request.Context(), sql, user, id); !failed(c, err) {
		c.Status(204)
	}
}

type collectionEntry struct {
	id, kind string
	bounds   span
	pages    int64
}

// Recompute links on each detail read. Losing a readable collection immediately restores originals.
func shelfCoverage(books []map[string]any) ([]string, map[string]string) {
	groups := map[string]map[string]collectionEntry{}
	labels := map[string]string{}
	var order []string
	for _, b := range books {
		if b["readable"] != true {
			continue
		}
		ed, id := b["edition_id"].(string), b["id"].(string)
		r := releaseNumber{b["kind"].(string), b["number"].(string)}
		bounds, ok := r.interval()
		if !ok {
			continue
		}
		if groups[ed] == nil {
			groups[ed] = map[string]collectionEntry{}
			order = append(order, ed)
			labels[ed] = strings.TrimSpace(strings.Join([]string{b["edition"].(string), b["publisher"].(string), b["language"].(string)}, " "))
			if labels[ed] == "" {
				labels[ed] = "默认版本"
			}
		}
		pages := int64(b["pages"].(int32))
		groups[ed][id] = collectionEntry{id, r.Kind, bounds, max(pages, groups[ed][id].pages)}
	}
	links := map[string]string{}
	gaps := []string{}
	for _, ed := range order {
		var owned []releaseNumber
		var packs, singles []collectionEntry
		for _, v := range groups[ed] {
			owned = append(owned, releaseNumber{v.kind, v.bounds.String()})
			if v.bounds.lo < v.bounds.hi {
				packs = append(packs, v)
			} else {
				singles = append(singles, v)
			}
		}
		for _, gap := range missingNumbers(owned).labels() {
			gaps = append(gaps, labels[ed]+" 缺"+gap)
		}
		// Wider eligible collections win, with deterministic tie breaking. Keep overlapping packs visible.
		sort.Slice(packs, func(i, j int) bool {
			a, b := packs[i], packs[j]
			if a.bounds.hi-a.bounds.lo != b.bounds.hi-b.bounds.lo {
				return a.bounds.hi-a.bounds.lo > b.bounds.hi-b.bounds.lo
			}
			if a.pages != b.pages {
				return a.pages > b.pages
			}
			return a.id < b.id
		})
		for _, p := range packs {
			var ids []string
			var pages int64
			unknown := false
			for _, s := range singles {
				if s.kind == p.kind && s.bounds.lo >= p.bounds.lo && s.bounds.hi <= p.bounds.hi {
					ids = append(ids, s.id)
					pages += s.pages
					unknown = unknown || s.pages == 0
				}
			}
			if unknown || p.pages == 0 || p.pages*int64(len(ids)) < pages*int64(p.bounds.hi-p.bounds.lo+1) {
				continue
			}
			for _, id := range ids {
				if links[id] == "" {
					links[id] = p.id
				}
			}
		}
	}
	return gaps, links
}
