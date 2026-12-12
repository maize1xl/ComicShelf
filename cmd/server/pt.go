package main

import (
	"comicshelf/internal/db"
	"context"
	"errors"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func pageNumber(c *gin.Context, key string) int {
	n, _ := strconv.Atoi(c.Query(key))
	if n < 1 {
		return 1
	}
	if n > 100000 {
		return 100000
	}
	return n
}

const ptLockID = 318704090

type ptConfig struct {
	Enabled     bool   `json:"enabled"`
	URL         string `json:"downloader_url"`
	Username    string `json:"username"`
	Password    string `json:"-"`
	HasPassword bool   `json:"has_password"`
	SavePath    string `json:"save_path"`
	Revision    int64  `json:"revision"`
}

func ptLoad(ctx context.Context, c *pgxpool.Conn) (ptConfig, error) {
	var s ptConfig
	e := c.QueryRow(ctx, `SELECT enabled,downloader_url,username,password,save_path,revision FROM pt_settings`).Scan(&s.Enabled, &s.URL, &s.Username, &s.Password, &s.SavePath, &s.Revision)
	s.HasPassword = s.Password != ""
	return s, e
}

// Session advisory lock spans short committed state updates and network calls.
// Disabling waits for previous requests to finish, then stops all future PT work.
func (a api) ptAcquire(ctx context.Context, wait bool) (*pgxpool.Conn, error) {
	c, e := a.pool.Acquire(ctx)
	if e != nil {
		return nil, e
	}
	if wait {
		_, e = c.Exec(ctx, `SELECT pg_advisory_lock($1)`, int64(ptLockID))
	} else {
		var ok bool
		e = c.QueryRow(ctx, `SELECT pg_try_advisory_lock($1)`, int64(ptLockID)).Scan(&ok)
		if e == nil && !ok {
			e = errors.New("PT正在处理另一项请求，请稍后重试")
		}
	}
	if e != nil {
		if wait || ctx.Err() != nil {
			clean, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			c.Conn().Close(clean)
			cancel()
		}
		c.Release()
		return nil, e
	}
	return c, nil
}
func ptRelease(c *pgxpool.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, e := c.Exec(ctx, `SELECT pg_advisory_unlock($1)`, int64(ptLockID)); e != nil {
		c.Conn().Close(ctx)
	}
	c.Release()
}
func (a api) ptGuard(c *gin.Context, enabled bool, fn func(context.Context, *pgxpool.Conn, ptConfig)) {
	ctx, cancel := context.WithTimeout(c.Request.Context(), 28*time.Second)
	defer cancel()
	conn, e := a.ptAcquire(ctx, c.Request.Method == "PUT" && c.FullPath() == "/api/v1/pt/settings")
	if e != nil {
		fail(c, 409, "PT正在处理请求，请稍后重试")
		return
	}
	defer ptRelease(conn)
	s, e := ptLoad(ctx, conn)
	if failed(c, e) {
		return
	}
	if enabled && !s.Enabled {
		fail(c, 403, "PT模块未启用")
		return
	}
	fn(ctx, conn, s)
}
func ptAudit(ctx context.Context, c *pgxpool.Conn, g *gin.Context, action, target string) {
	_ = audit(ctx, c, g.MustGet("admin").(db.AdminRow).ID, action, target)
}
func (a api) pt(g *gin.RouterGroup) {
	g.GET("/pt/settings", func(c *gin.Context) {
		a.ptGuard(c, false, func(_ context.Context, _ *pgxpool.Conn, s ptConfig) { c.JSON(200, s) })
	})
	g.PUT("/pt/settings", a.ptSaveSettings)
	g.GET("/pt/feeds", func(c *gin.Context) {
		rows, e := a.pool.Query(c.Request.Context(), `SELECT id::text,name,kind,keyword,enabled,interval_minutes,root_id::text,remote_path,next_run_at,last_run_at,last_error,revision FROM pt_feeds ORDER BY created_at`)
		if failed(c, e) {
			return
		}
		v, e := pgx.CollectRows(rows, pgx.RowToMap)
		if !failed(c, e) {
			c.JSON(200, v)
		}
	})
	g.POST("/pt/feeds", a.ptSaveFeed)
	g.PUT("/pt/feeds/:id", a.ptSaveFeed)
	g.POST("/pt/test", func(c *gin.Context) {
		a.ptGuard(c, true, func(ctx context.Context, conn *pgxpool.Conn, s ptConfig) {
			q, e := ptLogin(ctx, s.URL, s.Username, s.Password)
			if e == nil {
				_, e = ptHTTP(ctx, q.client, "GET", q.base+"/api/v2/app/version", nil)
			}
			if e != nil {
				fail(c, 502, e.Error())
				return
			}
			ptAudit(ctx, conn, c, "pt.test", "downloader")
			c.JSON(200, gin.H{"ok": true})
		})
	})
	g.POST("/pt/feeds/:id/refresh", func(c *gin.Context) {
		if !validUUID(c.Param("id")) {
			fail(c, 400, "订阅编号无效")
			return
		}
		a.ptGuard(c, true, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
			n, e := ptRefresh(ctx, conn, c.Param("id"))
			if e != nil {
				fail(c, 502, e.Error())
				return
			}
			ptAudit(ctx, conn, c, "pt.refresh", c.Param("id"))
			c.JSON(200, gin.H{"items": n})
		})
	})
	g.GET("/pt/items", func(c *gin.Context) {
		a.ptGuard(c, true, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
			page := pageNumber(c, "page")
			feed := c.Query("feed")
			if feed != "" && !validUUID(feed) {
				fail(c, 400, "订阅编号无效")
				return
			}
			rows, e := conn.Query(ctx, `SELECT i.id::text,i.title,i.size_bytes,i.published,i.created_at,f.name AS feed_name,f.id::text AS feed_id,d.id::text AS download_id,d.state AS download_state FROM pt_items i JOIN pt_feeds f ON f.id=i.feed_id LEFT JOIN pt_downloads d ON d.item_id=i.id WHERE `+scopeSQL(c, "f.root_id")+` AND ($1='' OR i.title ILIKE '%'||$1||'%') AND ($3='' OR i.feed_id=NULLIF($3,'')::uuid) ORDER BY i.created_at DESC,i.id LIMIT 31 OFFSET $2`, strings.TrimSpace(c.Query("q")), (page-1)*30, feed)
			if failed(c, e) {
				return
			}
			v, e := pgx.CollectRows(rows, pgx.RowToMap)
			if failed(c, e) {
				return
			}
			more := len(v) > 30
			if more {
				v = v[:30]
			}
			c.JSON(200, gin.H{"items": v, "page": page, "more": more})
		})
	})
	g.GET("/pt/downloads", func(c *gin.Context) {
		a.ptGuard(c, true, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
			page := pageNumber(c, "page")
			rows, e := conn.Query(ctx, `SELECT d.id::text,d.state,d.progress,d.note,d.scan_task_id::text,d.created_at,d.updated_at,i.title FROM pt_downloads d JOIN pt_items i ON i.id=d.item_id WHERE `+scopeSQL(c, "d.root_id")+` ORDER BY d.created_at DESC,d.id LIMIT 31 OFFSET $1`, (page-1)*30)
			if failed(c, e) {
				return
			}
			v, e := pgx.CollectRows(rows, pgx.RowToMap)
			if failed(c, e) {
				return
			}
			more := len(v) > 30
			if more {
				v = v[:30]
			}
			c.JSON(200, gin.H{"items": v, "page": page, "more": more})
		})
	})
	g.POST("/pt/items/:id/download", a.ptDownload)
	g.POST("/pt/downloads/:id/sync", func(c *gin.Context) {
		if !validUUID(c.Param("id")) {
			fail(c, 400, "任务编号无效")
			return
		}
		a.ptGuard(c, true, func(ctx context.Context, conn *pgxpool.Conn, s ptConfig) {
			if e := ptProcessDownload(ctx, conn, s, c.Param("id")); e != nil {
				fail(c, 502, e.Error())
				return
			}
			ptAudit(ctx, conn, c, "pt.sync", c.Param("id"))
			c.Status(204)
		})
	})
	g.POST("/pt/downloads/:id/ignore", func(c *gin.Context) {
		if !validUUID(c.Param("id")) {
			fail(c, 400, "任务编号无效")
			return
		}
		a.ptGuard(c, true, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
			tag, e := conn.Exec(ctx, `UPDATE pt_downloads SET state='ignored',note='已停止本地跟踪，外部下载与做种保持不变',updated_at=now() WHERE id=$1::uuid AND state<>'imported'`, c.Param("id"))
			if failed(c, e) {
				return
			}
			if tag.RowsAffected() == 0 {
				fail(c, 404, "任务不存在或已入库")
				return
			}
			ptAudit(ctx, conn, c, "pt.ignore", c.Param("id"))
			c.Status(204)
		})
	})
}
func (a api) ptSaveSettings(c *gin.Context) {
	var in struct {
		Enabled  bool    `json:"enabled"`
		URL      string  `json:"downloader_url"`
		Username string  `json:"username"`
		Password *string `json:"password"`
		SavePath string  `json:"save_path"`
		Revision int64   `json:"revision"`
	}
	if c.ShouldBindJSON(&in) != nil || in.Revision < 1 || len(in.Username) > 200 || len(in.SavePath) > 2048 || in.Password != nil && len(*in.Password) > 2048 {
		fail(c, 400, "配置格式无效")
		return
	}
	in.URL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
	if in.URL != "" {
		u, e := ptURL(in.URL)
		if e != nil || u.RawQuery != "" {
			fail(c, 400, "下载器地址不能包含查询参数或凭据")
			return
		}
	}
	a.ptGuard(c, false, func(ctx context.Context, conn *pgxpool.Conn, s ptConfig) {
		password := s.Password
		if in.Password != nil {
			password = *in.Password
		}
		tag, e := conn.Exec(ctx, `UPDATE pt_settings SET enabled=$1,downloader_url=$2,username=$3,password=$4,save_path=$5,revision=revision+1 WHERE revision=$6`, in.Enabled, in.URL, strings.TrimSpace(in.Username), password, strings.TrimSpace(in.SavePath), in.Revision)
		if failed(c, e) {
			return
		}
		if tag.RowsAffected() != 1 {
			fail(c, 409, "配置已变更，请重新加载")
			return
		}
		ptAudit(ctx, conn, c, "pt.configure", "settings")
		c.Status(204)
	})
}
func (a api) ptSaveFeed(c *gin.Context) {
	var in struct {
		Name, Kind, URL, Keyword string
		Enabled                  bool
		Minutes                  int    `json:"interval_minutes"`
		Root                     string `json:"root_id"`
		RemotePath               string `json:"remote_path"`
		Revision                 int64
	}
	if c.ShouldBindJSON(&in) != nil || len([]rune(strings.TrimSpace(in.Name))) < 1 || len([]rune(in.Name)) > 100 || len([]rune(in.Keyword)) > 200 || (in.Kind != "rss" && in.Kind != "torznab") || in.Minutes < 15 || in.Minutes > 10080 {
		fail(c, 400, "填写订阅名称、类型和15分钟至7天的周期")
		return
	}
	if in.URL != "" {
		if _, e := ptURL(in.URL); e != nil {
			fail(c, 400, e.Error())
			return
		}
	}
	if len(in.RemotePath) > 2048 || strings.Contains(in.RemotePath, "..") {
		fail(c, 400, "映射目录无效")
		return
	}
	if in.Root != "" && !a.allowObject(c, "root", in.Root) {
		return
	}
	id := c.Param("id")
	if id != "" && !validUUID(id) {
		fail(c, 400, "订阅编号无效")
		return
	}
	a.ptGuard(c, false, func(ctx context.Context, conn *pgxpool.Conn, _ ptConfig) {
		if id == "" {
			if in.URL == "" {
				fail(c, 400, "新订阅需要完整RSS/Torznab地址")
				return
			}
			var count int
			if failed(c, conn.QueryRow(ctx, `SELECT count(*) FROM pt_feeds`).Scan(&count)) {
				return
			}
			if count >= 100 {
				fail(c, 409, "最多100个订阅")
				return
			}
			e := conn.QueryRow(ctx, `INSERT INTO pt_feeds(name,kind,url,keyword,enabled,interval_minutes,root_id,remote_path) VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,'')::uuid,$8) RETURNING id::text`, strings.TrimSpace(in.Name), in.Kind, in.URL, strings.TrimSpace(in.Keyword), in.Enabled, in.Minutes, in.Root, strings.TrimSpace(in.RemotePath)).Scan(&id)
			if failed(c, e) {
				return
			}
		} else {
			tag, e := conn.Exec(ctx, `UPDATE pt_feeds SET name=$2,kind=$3,url=CASE WHEN $4='' THEN url ELSE $4 END,keyword=$5,enabled=$6,interval_minutes=$7,root_id=NULLIF($8,'')::uuid,revision=revision+1,remote_path=$10,next_run_at=now()+make_interval(mins=>$7) WHERE id=$1::uuid AND revision=$9`, id, strings.TrimSpace(in.Name), in.Kind, in.URL, strings.TrimSpace(in.Keyword), in.Enabled, in.Minutes, in.Root, in.Revision, strings.TrimSpace(in.RemotePath))
			if failed(c, e) {
				return
			}
			if tag.RowsAffected() != 1 {
				fail(c, 409, "订阅已变更，请重新加载")
				return
			}
		}
		ptAudit(ctx, conn, c, "pt.feed", id)
		c.JSON(200, gin.H{"id": id})
	})
}
func ptRefresh(ctx context.Context, conn *pgxpool.Conn, id string) (int, error) {
	var raw, kind, keyword string
	var minutes int
	e := conn.QueryRow(ctx, `SELECT url,kind,keyword,interval_minutes FROM pt_feeds WHERE id=$1::uuid`, id).Scan(&raw, &kind, &keyword, &minutes)
	if e != nil {
		return 0, errors.New("订阅不存在")
	}
	entries, fetchErr := ptFetch(ctx, raw, kind, keyword)
	note := ""
	if fetchErr != nil {
		note = fetchErr.Error()
	}
	_, e = conn.Exec(ctx, `UPDATE pt_feeds SET last_run_at=now(),next_run_at=now()+make_interval(mins=>$2),last_error=$3 WHERE id=$1::uuid`, id, minutes, note)
	if e != nil {
		return 0, e
	}
	if fetchErr != nil {
		return 0, fetchErr
	}
	tx, e := conn.Begin(ctx)
	if e != nil {
		return 0, e
	}
	defer tx.Rollback(ctx)
	for _, v := range entries {
		_, e = tx.Exec(ctx, `INSERT INTO pt_items(feed_id,external_key,title,download_url,size_bytes,published) VALUES($1::uuid,$2,$3,$4,$5,$6) ON CONFLICT(feed_id,external_key) DO UPDATE SET title=EXCLUDED.title,download_url=EXCLUDED.download_url,size_bytes=EXCLUDED.size_bytes`, id, v.Key, v.Title, v.URL, v.Size, v.Published)
		if e != nil {
			return 0, e
		}
	}
	return len(entries), tx.Commit(ctx)
}
func (a api) ptDownload(c *gin.Context) {
	if !validUUID(c.Param("id")) {
		fail(c, 400, "资源编号无效")
		return
	}
	var in struct{ Confirm bool }
	if c.ShouldBindJSON(&in) != nil {
		fail(c, 400, "请求格式无效")
		return
	}
	a.ptGuard(c, true, func(ctx context.Context, conn *pgxpool.Conn, s ptConfig) {
		var title, root, remotePath string
		e := conn.QueryRow(ctx, `SELECT i.title,coalesce(f.root_id::text,''),f.remote_path FROM pt_items i JOIN pt_feeds f ON f.id=i.feed_id WHERE i.id=$1::uuid`, c.Param("id")).Scan(&title, &root, &remotePath)
		if e != nil {
			fail(c, 404, "资源不存在")
			return
		}
		if !in.Confirm {
			c.JSON(200, gin.H{"preview": true, "title": title, "save_path": s.SavePath, "root_id": root, "requires_confirmation": true})
			return
		}
		if s.URL == "" || s.SavePath == "" {
			fail(c, 400, "请先配置下载器和下载保存目录")
			return
		}
		var id string
		e = conn.QueryRow(ctx, `INSERT INTO pt_downloads(item_id,root_id,downloader_url,requested_by,save_path,download_url,remote_path) SELECT id,NULLIF($2,'')::uuid,$3,$4,$5,download_url,$6 FROM pt_items WHERE id=$1::uuid ON CONFLICT(item_id) DO UPDATE SET item_id=EXCLUDED.item_id RETURNING id::text`, c.Param("id"), root, s.URL, c.MustGet("admin").(db.AdminRow).ID, s.SavePath, remotePath).Scan(&id)
		if failed(c, e) {
			return
		}
		ptAudit(ctx, conn, c, "pt.download", id)
		c.JSON(http.StatusAccepted, gin.H{"id": id})
	})
}
func ptProcessDownload(ctx context.Context, conn *pgxpool.Conn, s ptConfig, id string) error {
	var state, raw, target, root, savePath, remotePath string
	e := conn.QueryRow(ctx, `SELECT state,download_url,downloader_url,coalesce(root_id::text,''),save_path,remote_path FROM pt_downloads WHERE id=$1::uuid`, id).Scan(&state, &raw, &target, &root, &savePath, &remotePath)
	if e != nil {
		return errors.New("任务不存在")
	}
	if state == "imported" || state == "ignored" {
		return nil
	}
	if target != s.URL {
		return errors.New("下载器地址已更改，原任务仅在恢复原地址后同步")
	}
	q, e := ptLogin(ctx, s.URL, s.Username, s.Password)
	if e != nil {
		_, _ = conn.Exec(ctx, `UPDATE pt_downloads SET note=$2,updated_at=now() WHERE id=$1::uuid`, id, e.Error())
		return e
	}
	tag := "comicshelf_" + id
	if state == "pending" {
		_, e = conn.Exec(ctx, `UPDATE pt_downloads SET state='uncertain',note='发送结果待核对；不会自动重复发送',updated_at=now() WHERE id=$1::uuid`, id)
		if e != nil {
			return e
		}
		e = q.add(ctx, raw, savePath, tag)
		if e != nil {
			return e
		}
		_, e = conn.Exec(ctx, `UPDATE pt_downloads SET state='submitted',note='已提交，等待下载器状态',updated_at=now() WHERE id=$1::uuid`, id)
		return e
	}
	torrents, e := q.list(ctx, tag)
	if e != nil {
		return e
	}
	if len(torrents) != 1 {
		_, e = conn.Exec(ctx, `UPDATE pt_downloads SET note='未找到唯一标签任务，请在下载器核对；不自动重发',updated_at=now() WHERE id=$1::uuid`, id)
		return e
	}
	t := torrents[0]
	if t.Progress < 0 || t.Progress > 1 {
		return errors.New("下载器进度无效")
	}
	done := t.Progress >= 1 && !strings.Contains(strings.ToLower(t.State), "checking") && t.State != "moving" && t.State != "error" && t.State != "missingFiles"
	state = "submitted"
	note := "下载器状态：" + t.State
	if done {
		state = "completed"
		note = "下载完成；未配置入库目录"
	}
	_, e = conn.Exec(ctx, `UPDATE pt_downloads SET state=$2,torrent_hash=$3,progress=$4,note=$5,updated_at=now() WHERE id=$1::uuid`, id, state, t.Hash, t.Progress, note)
	if e != nil || !done || root == "" {
		return e
	}
	var rootPath string
	e = conn.QueryRow(ctx, `SELECT root_path FROM library_roots WHERE id=$1::uuid`, root).Scan(&rootPath)
	if e != nil {
		return errors.New("入库目录不可用")
	}
	if !ptMappedWithin(rootPath, remotePath, t.ContentPath) {
		_, e = conn.Exec(ctx, `UPDATE pt_downloads SET note='下载完成，但本机内容路径不在绑定资源目录内；请核对下载器路径映射',updated_at=now() WHERE id=$1::uuid`, id)
		return e
	}
	tx, e := conn.Begin(ctx)
	if e != nil {
		return e
	}
	defer tx.Rollback(ctx)
	if e = taskLock(ctx, tx); e != nil {
		return e
	}
	var rid pgtype.UUID
	if e = rid.Scan(root); e != nil {
		return e
	}
	task, _, e := enqueueTask(ctx, tx, root, "pt", pgtype.UUID{})
	if e != nil {
		return e
	}
	_, e = tx.Exec(ctx, `UPDATE pt_downloads SET state='imported',scan_task_id=$2::uuid,note='已创建或复用只读扫描任务；请在任务中心确认索引结果',updated_at=now() WHERE id=$1::uuid`, id, task)
	if e != nil {
		return e
	}
	return tx.Commit(ctx)
}
func ptMappedWithin(root, remote, content string) bool {
	if remote == "" {
		return ptWithin(root, content)
	}
	remote = strings.TrimRight(strings.ReplaceAll(remote, "\\", "/"), "/")
	content = strings.ReplaceAll(content, "\\", "/")
	if !strings.HasPrefix(content, remote+"/") {
		return false
	}
	rel := strings.TrimPrefix(content, remote+"/")
	for _, part := range strings.Split(rel, "/") {
		if part == ".." || part == "." || strings.Contains(part, ":") {
			return false
		}
	}
	return ptWithin(root, filepath.Join(root, filepath.FromSlash(rel)))
}
func ptWithin(root, path string) bool {
	if path == "" || !filepath.IsAbs(path) {
		return false
	}
	r, e := filepath.EvalSymlinks(root)
	if e != nil {
		return false
	}
	p, e := filepath.EvalSymlinks(path)
	if e != nil {
		return false
	}
	rel, e := filepath.Rel(r, p)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
func (a api) runPT(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			a.ptTick(ctx)
		}
	}
}
func (a api) ptTick(parent context.Context) {
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	conn, e := a.ptAcquire(ctx, false)
	if e != nil {
		return
	}
	defer ptRelease(conn)
	s, e := ptLoad(ctx, conn)
	if e != nil || !s.Enabled {
		return
	}
	var feed string
	e = conn.QueryRow(ctx, `SELECT id::text FROM pt_feeds WHERE enabled AND next_run_at<=now() ORDER BY next_run_at LIMIT 1`).Scan(&feed)
	if e == nil {
		_, _ = ptRefresh(ctx, conn, feed)
	}
	rows, e := conn.Query(ctx, `SELECT id::text FROM pt_downloads WHERE state IN('pending','submitted','uncertain','completed') ORDER BY updated_at LIMIT 5`)
	if e != nil {
		return
	}
	ids, e := pgx.CollectRows(rows, pgx.RowTo[string])
	if e != nil {
		return
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return
		}
		if e := ptProcessDownload(ctx, conn, s, id); e != nil && ctx.Err() == nil {
			_, _ = conn.Exec(ctx, `UPDATE pt_downloads SET note=$2,updated_at=now() WHERE id=$1::uuid`, id, "同步失败，请检查下载器连接与路径配置")
		}
	}
}
