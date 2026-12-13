package main

import (
	"comicshelf/internal/db"
	"context"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"strings"
)

type ptRules struct {
	Include           []string `json:"include"`
	Exclude           []string `json:"exclude"`
	MinSize           int64    `json:"min_size"`
	MaxSize           int64    `json:"max_size"`
	Languages         []string `json:"languages"`
	PreferredLanguage string   `json:"preferred_language"`
	Automatic         bool     `json:"automatic"`
}

func validPTRules(r *ptRules) bool {
	var ok bool
	r.Include, ok = metadataLabels(r.Include)
	if !ok {
		return false
	}
	r.Exclude, ok = metadataLabels(r.Exclude)
	if !ok {
		return false
	}
	if r.MinSize < 0 || r.MaxSize < 0 || r.MaxSize > 0 && r.MaxSize < r.MinSize || len(r.Languages) > 6 {
		return false
	}
	for _, l := range r.Languages {
		if !validLanguage(l) {
			return false
		}
	}
	if r.PreferredLanguage != "" && !validLanguage(r.PreferredLanguage) {
		return false
	}
	if r.PreferredLanguage != "" && len(r.Languages) > 0 && !containsString(r.Languages, r.PreferredLanguage) {
		return false
	}
	return true
}
func containsString(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// Only explicit release labels are hints. A Japanese title alone proves nothing.
func ptLanguage(title string) string {
	normalized := strings.Join(searchVariants(title), " ")
	found := []string{}
	for _, entry := range []struct {
		language string
		tags     []string
	}{{"zh-Hans", []string{"[简体]", "【简体】", "[简中]", "[zh-hans]"}}, {"zh-Hant", []string{"[繁体]", "【繁体】", "[繁中]", "[zh-hant]"}}, {"ja", []string{"[日语]", "【日语】", "[日文]", "[ja]"}}} {
		for _, tag := range entry.tags {
			if strings.Contains(normalized, tag) {
				found = append(found, entry.language)
				break
			}
		}
	}
	if len(found) > 1 {
		return "multi"
	}
	if len(found) == 1 {
		return found[0]
	}
	return "unknown"
}
func ptRuleDecision(r ptRules, item ptEntry) (bool, string, string) {
	title := strings.Join(searchVariants(item.Title), " ")
	language := ptLanguage(item.Title)
	for _, word := range r.Include {
		match := false
		for _, v := range searchVariants(word) {
			if strings.Contains(title, v) {
				match = true
				break
			}
		}
		if !match {
			return false, language, "未包含全部必需关键词"
		}
	}
	for _, word := range r.Exclude {
		for _, v := range searchVariants(word) {
			if strings.Contains(title, v) {
				return false, language, "命中排除关键词"
			}
		}
	}
	if item.Size < r.MinSize || r.MaxSize > 0 && item.Size > r.MaxSize {
		return false, language, "文件大小不符合规则"
	}
	if len(r.Languages) > 0 && !containsString(r.Languages, language) {
		return false, language, "语言不在允许范围"
	}
	if language == "unknown" {
		return true, language, "正文语言未确认，需人工下载"
	}
	if r.PreferredLanguage != "" && language != r.PreferredLanguage {
		return true, language, "符合允许语言，但不是优先语言，需人工下载"
	}
	return true, language, "符合规则（语言来自资源标签，尚未人工核验正文）"
}
func (a api) ptRuleRoutes(g *gin.RouterGroup) {
	g.PUT("/pt/feeds/:id/rules", func(c *gin.Context) {
		var in struct {
			Rules    ptRules `json:"rules"`
			Revision int64   `json:"revision"`
		}
		if !validUUID(c.Param("id")) || c.ShouldBindJSON(&in) != nil || in.Revision < 1 || !validPTRules(&in.Rules) {
			fail(c, 400, "订阅规则无效，请核对关键词、大小和语言设置")
			return
		}
		a.ptGuard(c, false, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
			raw, _ := json.Marshal(in.Rules)
			tag, e := conn.Exec(ctx, `UPDATE pt_feeds SET rules=$2::jsonb,rules_user=$3,revision=revision+1 WHERE id=$1::uuid AND revision=$4`, c.Param("id"), raw, c.MustGet("admin").(db.AdminRow).ID, in.Revision)
			if failed(c, e) {
				return
			}
			if tag.RowsAffected() != 1 {
				fail(c, 409, "订阅已变更，请重新加载")
				return
			}
			ptAudit(ctx, conn, c, "pt.rules", c.Param("id"))
			c.Status(204)
		})
	})
	g.POST("/pt/feeds/:id/rules/preview", func(c *gin.Context) {
		var rules ptRules
		if !validUUID(c.Param("id")) || c.ShouldBindJSON(&rules) != nil || !validPTRules(&rules) {
			fail(c, 400, "规则无效")
			return
		}
		rows, e := a.pool.Query(c.Request.Context(), `SELECT id::text,title,size_bytes FROM pt_items WHERE feed_id=$1::uuid ORDER BY created_at DESC LIMIT 100`, c.Param("id"))
		if failed(c, e) {
			return
		}
		items, e := pgx.CollectRows(rows, func(row pgx.CollectableRow) (gin.H, error) {
			var id, title string
			var size int64
			e := row.Scan(&id, &title, &size)
			match, language, reason := ptRuleDecision(rules, ptEntry{Title: title, Size: size})
			return gin.H{"id": id, "title": title, "matched": match, "language": language, "reason": reason, "automatic": rules.Automatic && match && language != "unknown" && (rules.PreferredLanguage == "" || rules.PreferredLanguage == language)}, e
		})
		if !failed(c, e) {
			c.JSON(200, items)
		}
	})
}
