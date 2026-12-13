package main

import (
	"comicshelf/internal/db"
	"context"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

type downloadLimits struct {
	Daily   int   `json:"daily"`
	MiB     int64 `json:"mib"`
	Active  int   `json:"active"`
	Seconds int   `json:"seconds"`
}

func (l downloadLimits) valid() bool {
	return l.Daily >= 0 && l.Daily <= 100000 && l.MiB >= 0 && l.MiB <= 1000000000 && l.Active >= 0 && l.Active <= 10000 && l.Seconds >= 0 && l.Seconds <= 86400
}

// Caller holds ptGuard's database-wide PT lock until the request is recorded.
func (l downloadLimits) allow(ctx context.Context, conn *pgxpool.Conn, c *gin.Context) bool {
	if c.GetString("role") == "admin" || l == (downloadLimits{}) {
		return true
	}
	var duplicate, tooSoon bool
	var count, active int
	var used, size int64
	err := conn.QueryRow(ctx, `WITH requests AS (
 SELECT r.created_at,r.charged_bytes,d.state,d.item_id,r.created_at>=date_trunc('day',now(),'Asia/Shanghai') AS today
 FROM pt_download_requests r JOIN pt_downloads d ON d.id=r.download_id WHERE r.user_id=$1)
 SELECT coalesce(bool_or(item_id=$2::uuid),false),count(*) FILTER(WHERE today),coalesce(sum(charged_bytes) FILTER(WHERE today),0),count(*) FILTER(WHERE state IN ('pending','submitted','uncertain')),coalesce(max(created_at)>now()-make_interval(secs=>$3),false),(SELECT size_bytes FROM pt_items WHERE id=$2::uuid) FROM requests`, c.MustGet("admin").(db.AdminRow).ID, c.Param("id"), l.Seconds).Scan(&duplicate, &count, &used, &active, &tooSoon, &size)
	if failed(c, err) {
		return false
	}
	if duplicate {
		return true
	}
	var reason string
	switch {
	case l.Daily > 0 && count >= l.Daily:
		reason = "今日下载次数已用完，北京时间零点重置"
	case l.MiB > 0 && size <= 0:
		reason = "资源大小未知，无法核算下载额度，请联系管理员"
	case l.MiB > 0 && size > l.MiB*1048576-used:
		reason = "超过今日剩余下载容量，北京时间零点重置"
	case l.Active > 0 && active >= l.Active:
		reason = "进行中的任务已达上限，请等待已有下载完成"
	case l.Seconds > 0 && tooSoon:
		reason = "申请过于频繁，请稍后重试"
	default:
		return true
	}
	ptAudit(ctx, conn, c, "pt.download.limited", c.Param("id"))
	fail(c, 429, reason)
	return false
}
