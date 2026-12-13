package main

import (
	"comicshelf/internal/db"
	"encoding/json"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"strings"
)

type classificationRule struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Keywords  []string `json:"keywords"`
	Exclude   []string `json:"exclude_words"`
	Dimension string   `json:"dimension"`
	Label     string   `json:"label"`
	Priority  int      `json:"priority"`
	Enabled   bool     `json:"enabled"`
	Revision  int64    `json:"revision"`
}

func validClassificationRule(r *classificationRule) bool {
	r.Name = strings.TrimSpace(r.Name)
	r.Label = strings.TrimSpace(r.Label)
	if len([]rune(r.Name)) < 1 || len([]rune(r.Name)) > 100 || len([]rune(r.Label)) < 1 || len([]rune(r.Label)) > 40 || r.Priority < -1000 || r.Priority > 1000 {
		return false
	}
	var ok bool
	r.Keywords, ok = metadataLabels(r.Keywords)
	if !ok || len(r.Keywords) == 0 {
		return false
	}
	r.Exclude, ok = metadataLabels(r.Exclude)
	if !ok {
		return false
	}
	switch r.Dimension {
	case "genre", "style", "work_type":
		return true
	case "rating":
		return validRating(r.Label)
	default:
		return false
	}
}
func (a api) classification(g *gin.RouterGroup) {
	g.GET("/classification/rules", func(c *gin.Context) {
		rows, e := a.pool.Query(c.Request.Context(), `SELECT id::text,name,keywords,exclude_words,dimension,label,priority,enabled,revision FROM classification_rules ORDER BY priority DESC,created_at`)
		if failed(c, e) {
			return
		}
		items, e := pgx.CollectRows(rows, pgx.RowToMap)
		if !failed(c, e) {
			c.JSON(200, items)
		}
	})
	save := func(c *gin.Context) {
		var in classificationRule
		if c.ShouldBindJSON(&in) != nil || !validClassificationRule(&in) || c.Param("id") != "" && (!validUUID(c.Param("id")) || in.Revision < 1) {
			fail(c, 400, "分类规则无效，至少填写一个匹配关键词")
			return
		}
		id := c.Param("id")
		if id == "" {
			e := a.pool.QueryRow(c.Request.Context(), `INSERT INTO classification_rules(name,keywords,exclude_words,dimension,label,priority,enabled) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id::text`, in.Name, in.Keywords, in.Exclude, in.Dimension, in.Label, in.Priority, in.Enabled).Scan(&id)
			if failed(c, e) {
				return
			}
		} else {
			tag, e := a.pool.Exec(c.Request.Context(), `UPDATE classification_rules SET name=$2,keywords=$3,exclude_words=$4,dimension=$5,label=$6,priority=$7,enabled=$8,revision=revision+1 WHERE id=$1::uuid AND revision=$9`, id, in.Name, in.Keywords, in.Exclude, in.Dimension, in.Label, in.Priority, in.Enabled, in.Revision)
			if failed(c, e) {
				return
			}
			if tag.RowsAffected() != 1 {
				fail(c, 409, "规则已变更，请重新加载")
				return
			}
		}
		_ = audit(c.Request.Context(), a.pool, c.MustGet("admin").(db.AdminRow).ID, "metadata.rule", id)
		c.JSON(200, gin.H{"id": id})
	}
	g.POST("/classification/rules", save)
	g.PUT("/classification/rules/:id", save)
	g.POST("/shelf/:id/classification-suggestions", func(c *gin.Context) {
		if !a.allowObject(c, "series", c.Param("id")) {
			return
		}
		var title string
		var manual bool
		e := a.pool.QueryRow(c.Request.Context(), `SELECT t.title||' '||t.chinese_title||' '||array_to_string(t.aliases,' '),coalesce(m.manual_confirmed,false) FROM shelf_series t LEFT JOIN series_metadata m ON m.series_id=t.id WHERE t.id=$1::uuid`, c.Param("id")).Scan(&title, &manual)
		if failed(c, e) {
			return
		}
		rows, e := a.pool.Query(c.Request.Context(), `SELECT id::text,name,keywords,exclude_words,dimension,label,priority,enabled,revision FROM classification_rules WHERE enabled ORDER BY priority DESC,created_at LIMIT 500`)
		if failed(c, e) {
			return
		}
		rules, e := pgx.CollectRows(rows, func(row pgx.CollectableRow) (classificationRule, error) {
			var r classificationRule
			e := row.Scan(&r.ID, &r.Name, &r.Keywords, &r.Exclude, &r.Dimension, &r.Label, &r.Priority, &r.Enabled, &r.Revision)
			return r, e
		})
		if failed(c, e) {
			return
		}
		suggestions := []gin.H{}
		for _, r := range rules {
			matched, _, _ := ptRuleDecision(ptRules{Include: r.Keywords, Exclude: r.Exclude}, ptEntry{Title: title})
			if matched {
				suggestions = append(suggestions, gin.H{"rule_id": r.ID, "rule_name": r.Name, "dimension": r.Dimension, "label": r.Label, "reason": "名称或已确认别名匹配规则关键词", "keywords": r.Keywords})
			}
		}
		if len(suggestions) > 0 {
			value, _ := json.Marshal(suggestions)
			_, e = a.pool.Exec(c.Request.Context(), `INSERT INTO metadata_suggestions(series_id,source,value) VALUES($1::uuid,'rule',$2::jsonb)`, c.Param("id"), value)
			if failed(c, e) {
				return
			}
		}
		c.JSON(200, gin.H{"suggestions": suggestions, "manual_confirmed": manual, "applied": false})
	})
}
