package main

import (
	"comicshelf/internal/db"
	"context"
	"encoding/json"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"strings"
	"time"
)

func (a api) aiSettings(ctx context.Context) (aiConfig, error) {
	var s aiConfig
	e := a.pool.QueryRow(ctx, `SELECT enabled,auto_check,auto_adult,endpoint,model,search_url,sealed_key,revision,last_error FROM ai_settings`).Scan(&s.Enabled, &s.Auto, &s.AutoAdult, &s.Endpoint, &s.Model, &s.Search, &s.Secret, &s.Revision, &s.LastError)
	s.HasKey = s.Secret != ""
	return s, e
}
func (a api) aiCheck(ctx context.Context, s aiConfig, id string) error {
	var b aiBook
	var version int64
	e := a.pool.QueryRow(ctx, `SELECT title,chinese_title,author,aliases,coalesce(m.revision,0) FROM shelf_series t LEFT JOIN series_metadata m ON m.series_id=t.id WHERE t.id=$1::uuid AND merged_into IS NULL`, id).Scan(&b.Title, &b.Chinese, &b.Author, &b.Aliases, &version)
	if e != nil {
		return errors.New("作品不可用")
	}
	r, refs, e := s.identify(ctx, b)
	if e != nil {
		return e
	}
	r.Version = version
	value, _ := json.Marshal(r)
	sources, _ := json.Marshal(refs)
	failure := errors.New("配置已更新或结果无法保存，请重新检查")
	tx, e := a.pool.Begin(ctx)
	if e != nil {
		return failure
	}
	defer tx.Rollback(ctx)
	if shelfLock(ctx, tx) != nil {
		return failure
	}
	var apply bool
	if tx.QueryRow(ctx, `SELECT auto_adult FROM ai_settings WHERE enabled AND revision=$1 FOR SHARE`, s.Revision).Scan(&apply) != nil {
		return failure
	}
	state := "pending"
	if apply && r.Rating == "adult" && explicitAdultEvidence(b, refs) {
		tag, err := tx.Exec(ctx, `INSERT INTO series_metadata(series_id,rating)
		 SELECT t.id,'adult' FROM shelf_series t LEFT JOIN series_metadata m ON m.series_id=t.id
		 WHERE t.id=$1::uuid AND t.merged_into IS NULL AND t.title=$3 AND t.chinese_title=$4 AND t.author=$5 AND t.aliases=$6
		 AND coalesce(m.revision,0)=$2 AND NOT coalesce(m.manual_confirmed,false) AND coalesce(m.rating,'unknown')='unknown'
		 ON CONFLICT(series_id) DO UPDATE SET rating='adult',revision=series_metadata.revision+1,updated_at=now(),updated_by=NULL
		 WHERE NOT series_metadata.manual_confirmed AND series_metadata.rating='unknown' AND series_metadata.revision=$2`, id, version, b.Title, b.Chinese, b.Author, b.Aliases)
		if err != nil {
			return failure
		}
		if tag.RowsAffected() == 1 {
			state = "auto_adult"
		}
	}
	_, e = tx.Exec(ctx, `INSERT INTO metadata_suggestions(series_id,source,value,evidence,state,reviewed_at) VALUES($1::uuid,'ai',$2::jsonb,$3::jsonb,$4,CASE WHEN $4='auto_adult' THEN now() END)`, id, value, sources, state)
	if e != nil || tx.Commit(ctx) != nil {
		return failure
	}
	return nil
}
func (a api) aiRoutes(g *gin.RouterGroup) {
	g.GET("/ai/settings", func(c *gin.Context) {
		s, e := a.aiSettings(c.Request.Context())
		if !failed(c, e) {
			c.JSON(200, s)
		}
	})
	g.PUT("/ai/settings", func(c *gin.Context) {
		var in struct {
			aiConfig
			Key   string `json:"key"`
			Clear bool   `json:"clear_key"`
		}
		if c.ShouldBindJSON(&in) != nil {
			fail(c, 400, "配置格式无效")
			return
		}
		ctx := c.Request.Context()
		old, e := a.aiSettings(ctx)
		if failed(c, e) {
			return
		}
		in.Endpoint = strings.TrimRight(strings.TrimSpace(in.Endpoint), "/")
		in.Search = strings.TrimSpace(in.Search)
		in.Model = strings.TrimSpace(in.Model)
		in.Key = strings.TrimSpace(in.Key)
		if in.Endpoint != "" && !aiURL(in.Endpoint) || in.Search != "" && !aiURL(in.Search) || len(in.Model) > 200 || len(in.Key) > 4096 || in.Enabled && (in.Endpoint == "" || in.Search == "" || in.Model == "") {
			fail(c, 400, "请填写模型地址、模型名及检索地址，地址不要带查询参数或凭据")
			return
		}
		secret := old.Secret
		if in.Clear {
			secret = ""
		} else if in.Key != "" {
			secret, e = sealAIKey(in.Endpoint, in.Key)
			if failed(c, e) {
				return
			}
		} else if in.Endpoint != old.Endpoint && secret != "" {
			fail(c, 400, "更换模型地址时请重新输入或清除原密钥")
			return
		}
		tag, e := a.pool.Exec(ctx, `UPDATE ai_settings SET enabled=$1,auto_check=$2,endpoint=$3,model=$4,search_url=$5,sealed_key=$6,auto_adult=$8,revision=revision+1,last_error='',next_run=now(),enabled_since=CASE WHEN $1 AND $2 THEN coalesce(enabled_since,now()) END WHERE revision=$7`, in.Enabled, in.Auto, in.Endpoint, in.Model, in.Search, secret, in.Revision, in.AutoAdult)
		if failed(c, e) {
			return
		}
		if tag.RowsAffected() != 1 {
			fail(c, 409, "配置已更新，请刷新")
			return
		}
		_ = audit(ctx, a.pool, c.MustGet("admin").(db.AdminRow).ID, "ai.configure", "settings")
		c.Status(204)
	})
	g.POST("/ai/model-test", a.modelProbe(true))
	g.POST("/ai/models", a.modelProbe(false))
	g.POST("/ai/test", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
		defer cancel()
		s, e := a.aiSettings(ctx)
		if failed(c, e) {
			return
		}
		if !s.Enabled {
			fail(c, 409, "请先保存并开启 AI 识别")
			return
		}
		if _, e = s.sources(ctx, aiBook{Title: "ComicShelf"}); e == nil {
			_, e = s.chat(ctx, "只回复 OK", "connection test")
		}
		if e != nil {
			fail(c, 502, e.Error())
			return
		}
		c.Status(204)
	})
	g.POST("/ai/check/:id", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 12*time.Second)
		defer cancel()
		s, e := a.aiSettings(ctx)
		if failed(c, e) {
			return
		}
		if !s.Enabled {
			fail(c, 409, "AI 识别已关闭")
			return
		}
		if !validUUID(c.Param("id")) {
			fail(c, 400, "作品编号无效")
			return
		}
		if e = a.aiCheck(ctx, s, c.Param("id")); e != nil {
			fail(c, 502, e.Error())
			return
		}
		c.Status(204)
	})
	g.GET("/ai/reviews", func(c *gin.Context) {
		rows, e := a.pool.Query(c.Request.Context(), `SELECT s.id::text,s.series_id::text,coalesce(nullif(t.chinese_title,''),t.title) AS title,s.value,s.evidence,s.state,s.checked_at,s.reviewed_at,coalesce(m.rating,'unknown') AS current_rating,coalesce(m.manual_confirmed,false) AS manual FROM metadata_suggestions s JOIN shelf_series t ON t.id=s.series_id LEFT JOIN series_metadata m ON m.series_id=s.series_id WHERE s.source='ai' ORDER BY (s.state='pending') DESC,s.checked_at DESC LIMIT 100`)
		if failed(c, e) {
			return
		}
		items, e := pgx.CollectRows(rows, pgx.RowToMap)
		if !failed(c, e) {
			c.JSON(200, items)
		}
	})
	g.PUT("/ai/reviews/:id", func(c *gin.Context) {
		var in struct {
			State string `json:"state"`
		}
		if !validUUID(c.Param("id")) || c.ShouldBindJSON(&in) != nil || in.State != "accepted" && in.State != "rejected" {
			fail(c, 400, "复核操作无效")
			return
		}
		ctx := c.Request.Context()
		tx, e := a.pool.Begin(ctx)
		if failed(c, e) {
			return
		}
		defer tx.Rollback(ctx)
		if failed(c, shelfLock(ctx, tx)) {
			return
		}
		user := c.MustGet("admin").(db.AdminRow).ID
		var series, rating string
		var version int64
		e = tx.QueryRow(ctx, `UPDATE metadata_suggestions SET reviewed_by=$2,reviewed_at=now(),state=$3 WHERE id=$1::uuid AND source='ai' AND state='pending' RETURNING series_id::text,value->>'rating',(value->>'version')::bigint`, c.Param("id"), user, in.State).Scan(&series, &rating, &version)
		if e == pgx.ErrNoRows {
			fail(c, 409, "建议已复核")
			return
		}
		if failed(c, e) {
			return
		}
		if in.State == "accepted" {
			if rating == "unknown" {
				fail(c, 409, "证据不足，无法采纳")
				return
			}
			tag, e := tx.Exec(ctx, `INSERT INTO series_metadata(series_id,rating,manual_confirmed,updated_by) SELECT t.id,$2,true,$3 FROM shelf_series t LEFT JOIN series_metadata m ON m.series_id=t.id WHERE t.id=$1::uuid AND t.merged_into IS NULL AND coalesce(m.revision,0)=$4 AND NOT coalesce(m.manual_confirmed,false) AND coalesce(m.rating,'unknown')<>'adult' ON CONFLICT(series_id) DO UPDATE SET rating=$2,manual_confirmed=true,updated_by=$3,updated_at=now(),revision=series_metadata.revision+1`, series, rating, user, version)
			if failed(c, e) {
				return
			}
			if tag.RowsAffected() != 1 {
				fail(c, 409, "作品已修改或分级受保护，请到作品详情人工核对")
				return
			}
		}
		if failed(c, audit(ctx, tx, user, "ai."+in.State, series)) || failed(c, tx.Commit(ctx)) {
			return
		}
		c.Status(204)
	})
}
func (a api) aiTick(ctx context.Context) {
	var id string
	e := a.pool.QueryRow(ctx, `UPDATE ai_settings SET next_run=now()+interval '1 minute' WHERE enabled AND auto_check AND next_run<=now() RETURNING coalesce((SELECT t.id::text FROM shelf_series t LEFT JOIN series_metadata m ON m.series_id=t.id WHERE t.created_at>=ai_settings.enabled_since AND t.merged_into IS NULL AND coalesce(m.rating,'unknown')='unknown' AND NOT coalesce(m.manual_confirmed,false) AND NOT EXISTS(SELECT FROM metadata_suggestions s WHERE s.series_id=t.id AND source='ai') AND NOT EXISTS (SELECT FROM ai_retries r WHERE r.series_id=t.id AND r.retry_at>now()) ORDER BY t.created_at,t.id LIMIT 1),'')`).Scan(&id)
	if e != nil || id == "" {
		return
	}
	s, e := a.aiSettings(ctx)
	if e != nil || !s.Enabled || !s.Auto {
		return
	}
	budget, cancel := context.WithTimeout(ctx, 24*time.Second)
	defer cancel()
	note := ""
	if a.aiCheck(budget, s, id) != nil {
		recordEvent("AI", "WARN", "自动识别失败，等待重试")
		note = "自动识别未成功，将在十分钟后重试该作品"
		_, _ = a.pool.Exec(ctx, `INSERT INTO ai_retries(series_id,retry_at) SELECT $1::uuid,now()+interval '10 minutes' FROM ai_settings WHERE revision=$2 ON CONFLICT(series_id) DO UPDATE SET retry_at=excluded.retry_at`, id, s.Revision)
	} else {
		recordEvent("AI", "INFO", "自动识别完成")
		_, _ = a.pool.Exec(ctx, `DELETE FROM ai_retries WHERE series_id=$1::uuid`, id)
	}
	_, _ = a.pool.Exec(ctx, `UPDATE ai_settings SET last_error=$1 WHERE revision=$2`, note, s.Revision)
}
