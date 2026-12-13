package main

import (
	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

func (a api) notices(g *gin.RouterGroup) {
	g.GET("/notices/unread", func(c *gin.Context) {
		user := c.MustGet("admin").(db.AdminRow).ID
		var unread int64
		err := a.pool.QueryRow(c.Request.Context(), `SELECT count(*) FROM user_notices n WHERE (user_id=$1 OR user_id IS NULL) AND NOT EXISTS (SELECT FROM user_notice_reads r WHERE r.notice_id=n.id AND r.user_id=$1)`, user).Scan(&unread)
		if !failed(c, err) {
			c.JSON(200, gin.H{"unread": unread})
		}
	})
	g.PUT("/notices/read-all", func(c *gin.Context) {
		user := c.MustGet("admin").(db.AdminRow).ID
		_, err := a.pool.Exec(c.Request.Context(), `INSERT INTO user_notice_reads(notice_id,user_id) SELECT id,$1 FROM user_notices WHERE user_id=$1 OR user_id IS NULL ON CONFLICT DO NOTHING`, user)
		if !failed(c, err) {
			c.Status(204)
		}
	})
	g.GET("/notices", func(c *gin.Context) {
		user := c.MustGet("admin").(db.AdminRow).ID
		rows, e := a.pool.Query(c.Request.Context(), `SELECT n.id::text,n.kind,n.title,n.message,n.target_id::text,n.created_at,(r.notice_id IS NOT NULL) AS read FROM user_notices n LEFT JOIN user_notice_reads r ON r.notice_id=n.id AND r.user_id=$1 WHERE n.user_id=$1 OR n.user_id IS NULL ORDER BY n.created_at DESC,n.id LIMIT 100`, user)
		if failed(c, e) {
			return
		}
		items, e := pgx.CollectRows(rows, pgx.RowToMap)
		if !failed(c, e) {
			c.JSON(200, items)
		}
	})
	g.PUT("/notices/:id/read", func(c *gin.Context) {
		if !validUUID(c.Param("id")) {
			fail(c, 400, "通知编号无效")
			return
		}
		user := c.MustGet("admin").(db.AdminRow).ID
		tag, e := a.pool.Exec(c.Request.Context(), `INSERT INTO user_notice_reads(notice_id,user_id) SELECT id,$2 FROM user_notices WHERE id=$1::uuid AND (user_id=$2 OR user_id IS NULL) ON CONFLICT(notice_id,user_id) DO UPDATE SET read_at=now()`, c.Param("id"), user)
		if failed(c, e) {
			return
		}
		if tag.RowsAffected() == 0 {
			fail(c, 404, "通知不存在")
			return
		}
		c.Status(204)
	})
}
