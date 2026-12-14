package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

var pushClient = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
var wechatKey = regexp.MustCompile(`^SCT[A-Za-z0-9_-]{8,180}$`)
var telegramKey = regexp.MustCompile(`^[0-9]{4,20}:[A-Za-z0-9_-]{20,100}$`)
var telegramChat = regexp.MustCompile(`^(-?[1-9][0-9]{0,18}|@[a-zA-Z][a-zA-Z0-9_]{4,31})$`)

type pushSecret struct {
	Key      string `json:"key"`
	Chat     string `json:"chat"`
	Corp     string `json:"corp"`
	Agent    string `json:"agent"`
	Endpoint string `json:"endpoint"`
}

func (s pushSecret) valid(channel string) bool {
	switch channel {
	case "wechat":
		return wechatKey.MatchString(s.Key) && s.Chat == ""
	case "telegram":
		return telegramKey.MatchString(s.Key) && telegramChat.MatchString(s.Chat)
	case "wecom":
		return appIDPattern.MatchString(s.Corp) && agentPattern.MatchString(s.Agent) && memberPattern.MatchString(s.Chat) && devicePattern.MatchString(s.Key)
	case "wecom_bot":
		return robotKey(s.Key) != ""
	case "bark":
		return devicePattern.MatchString(s.Key) && (s.Endpoint == "" || validPushURL(s.Endpoint, true))
	case "webhook":
		return validPushURL(s.Endpoint, false) && (s.Key == "" || len(s.Key) <= 1024 && bearerPattern.MatchString(s.Key))
	}
	return false
}
func pushBinding(user, channel string) string { return "notice:" + user + ":" + channel }

// Never forward provider errors, which may include credentials or URLs.
func deliverPush(ctx context.Context, client *http.Client, user, channel, ciphertext, text string) (string, bool) {
	raw, err := openIntegrationSecret(pushBinding(user, channel), ciphertext)
	var s pushSecret
	if err != nil || json.Unmarshal([]byte(raw), &s) != nil || !s.valid(channel) {
		return "凭据不可用，请重新配置", false
	}
	if channel != "wechat" && channel != "telegram" {
		return deliverJSON(ctx, client, channel, s, text)
	}
	endpoint := "https://sctapi.ftqq.com/" + s.Key + ".send"
	form := url.Values{"title": {"ComicShelf · " + text}, "desp": {"请打开 ComicShelf 查看详情。"}}
	if channel == "telegram" {
		endpoint = "https://api.telegram.org/bot" + s.Key + "/sendMessage"
		form = url.Values{"chat_id": {s.Chat}, "text": {"ComicShelf · " + text + "\n请打开 ComicShelf 查看详情。"}}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return "渠道配置无效", false
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := client.Do(req)
	if err != nil {
		return "网络异常，送达情况未知", false
	}
	defer res.Body.Close()
	if res.StatusCode == 429 || res.StatusCode >= 500 {
		return "渠道限流或暂不可用", true
	}
	var out struct {
		Code      *int `json:"code"`
		OK        bool `json:"ok"`
		ErrorCode int  `json:"error_code"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&out) != nil {
		return "渠道未确认，请检查凭据及网络", false
	}
	if channel == "wechat" && out.Code != nil && *out.Code == 0 || channel == "telegram" && out.OK {
		return "", false
	}
	return "渠道拒绝，请检查凭据、接收方及额度", out.ErrorCode == 429
}
func (a api) pushRoutes(g *gin.RouterGroup) {
	g.GET("/notices/channels", a.pushSettings)
	g.PUT("/notices/channels/:channel", a.pushSettings)
	g.DELETE("/notices/channels/:channel", a.pushSettings)
	g.POST("/notices/channels/:channel/test", a.pushSettings)
}
func (a api) pushSettings(c *gin.Context) {
	if c.GetBool("token") {
		fail(c, 403, "请使用账号登录")
		return
	}
	user := uidText(c.MustGet("admin").(db.AdminRow).ID)
	ch := c.Param("channel")
	ctx := c.Request.Context()
	if c.Request.Method == "GET" {
		rows, err := a.pool.Query(ctx, `SELECT channel,enabled,events,last_at,last_status FROM notice_channels WHERE user_id=$1::uuid`, user)
		if failed(c, err) {
			return
		}
		out, err := pgx.CollectRows(rows, pgx.RowToMap)
		if !failed(c, err) {
			c.JSON(200, out)
		}
		return
	}
	switch ch {
	case "wechat", "telegram", "wecom", "wecom_bot", "bark", "webhook":
	default:
		fail(c, 400, "未知通知渠道")
		return
	}
	switch c.Request.Method {
	case "DELETE":
		_, err := a.pool.Exec(ctx, `DELETE FROM notice_channels WHERE user_id=$1::uuid AND channel=$2`, user, ch)
		if !failed(c, err) {
			c.Status(204)
		}
	case "POST":
		var secret, rev string
		err := a.pool.QueryRow(ctx, `UPDATE notice_channels SET tested_at=now() WHERE user_id=$1::uuid AND channel=$2 AND (tested_at IS NULL OR tested_at<now()-interval '30 seconds') RETURNING secret,revision::text`, user, ch).Scan(&secret, &rev)
		if err == pgx.ErrNoRows {
			fail(c, 429, "请先保存渠道，两次测试至少间隔 30 秒")
			return
		}
		if failed(c, err) {
			return
		}
		msg, _ := deliverPush(ctx, pushClient, user, ch, secret, "测试通知")
		status := "测试已被渠道接受"
		if msg != "" {
			status = msg
		}
		_, err = a.pool.Exec(ctx, `UPDATE notice_channels SET last_at=now(),last_status=$4 WHERE user_id=$1::uuid AND channel=$2 AND revision=$3::uuid`, user, ch, rev, status)
		if failed(c, err) {
			return
		}
		if msg != "" {
			fail(c, 502, msg)
			return
		}
		c.Status(204)
	case "PUT":
		var in struct {
			pushSecret
			Enabled bool
			Events  []string
		}
		if c.ShouldBindJSON(&in) != nil || len(in.Events) == 0 || len(in.Events) > 6 {
			fail(c, 400, "请至少选择一种通知")
			return
		}
		for _, v := range in.Events {
			if v != "follow" && v != "pt.download" && v != "pt.import" && v != "library.new" && v != "library.update" && v != "scan.issue" {
				fail(c, 400, "通知类型无效")
				return
			}
		}
		var secret string
		if in.pushSecret != (pushSecret{}) {
			if !in.valid(ch) {
				fail(c, 400, "请检查渠道地址、密钥和接收方，修改凭据时需完整填写")
				return
			}
			raw, _ := json.Marshal(in.pushSecret)
			var err error
			secret, err = sealAIKey(pushBinding(user, ch), string(raw))
			if err != nil {
				fail(c, 500, "无法加密通知凭据")
				return
			}
		}
		tag, err := a.pool.Exec(ctx, `INSERT INTO notice_channels(user_id,channel,secret,enabled,events)
 SELECT $1::uuid,$2,$3,$4,$5::text[] WHERE $3<>'' OR EXISTS(SELECT FROM notice_channels WHERE user_id=$1::uuid AND channel=$2)
 ON CONFLICT(user_id,channel) DO UPDATE SET enabled=excluded.enabled,events=excluded.events,
 secret=coalesce(nullif(excluded.secret,''),notice_channels.secret),
 revision=CASE WHEN excluded.secret<>'' OR NOT excluded.enabled OR notice_channels.events<>excluded.events THEN gen_random_uuid() ELSE notice_channels.revision END,
 last_status=CASE WHEN excluded.secret<>'' THEN '' ELSE notice_channels.last_status END,
 last_at=CASE WHEN excluded.secret<>'' THEN NULL ELSE notice_channels.last_at END`, user, ch, secret, in.Enabled, in.Events)
		if failed(c, err) {
			return
		}
		if tag.RowsAffected() == 0 {
			fail(c, 400, "首次保存需要填写凭据")
			return
		}
		c.Status(204)
	}
}

func (a api) runPush(ctx context.Context) {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			for range 20 {
				ok, err := a.pushNext(ctx, pushClient)
				if err != nil || !ok {
					break
				}
			}
		}
	}
}

// Lock the channel during dispatch so disabling it or changing credentials cannot reroute queued events.
func (a api) pushNext(ctx context.Context, client *http.Client) (bool, error) {
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var id, user, ch, secret, kind, title string
	var attempts int
	var allowed bool
	err = tx.QueryRow(ctx, `SELECT o.notice_id::text,o.user_id::text,o.channel,c.secret,n.kind,n.title,o.attempts,
 c.enabled AND c.revision=o.revision AND u.enabled AND n.kind=ANY(c.events) AND CASE WHEN n.kind IN ('follow','pt.download','pt.import') THEN (SELECT enabled FROM pt_settings)
 ELSE `+libraryNoticeAccess+` END
 FROM notice_outbox o JOIN notice_channels c USING(user_id,channel) JOIN users u ON u.id=o.user_id
 JOIN user_notices n ON n.id=o.notice_id AND n.user_id=o.user_id
 WHERE o.due<=now() ORDER BY o.due,o.notice_id LIMIT 1 FOR UPDATE OF c,o SKIP LOCKED`).Scan(&id, &user, &ch, &secret, &kind, &title, &attempts, &allowed)
	if err == pgx.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	text := ""
	switch kind {
	case "library.new":
		text = "新作品已入库"
	case "library.update":
		text = "书架作品有更新"
	case "scan.issue":
		text = "资源库扫描异常"
	case "follow":
		text = "追更发现新资源"
	case "pt.download":
		text = "下载完成"
	case "pt.import":
		text = "漫画入库需要处理"
		if title == "漫画已入库" {
			text = title
		}
	}
	retry := false
	if allowed && text != "" {
		msg, temporary := deliverPush(ctx, client, user, ch, secret, text)
		retry = temporary && attempts < 2
		if msg == "" {
			recordEvent("通知", "INFO", "渠道已接受通知")
		} else if retry {
			recordEvent("通知", "WARN", "发送失败，稍后重试")
		} else {
			recordEvent("通知", "ERROR", "通知发送失败")
		}
		if msg == "" {
			msg = "渠道已接受"
		} else if retry {
			msg += "，稍后重试"
		}
		_, err = tx.Exec(ctx, `UPDATE notice_channels SET last_status=$3,last_at=clock_timestamp() WHERE user_id=$1::uuid AND channel=$2`, user, ch, msg)
		if err != nil {
			return false, err
		}
	}
	if retry {
		_, err = tx.Exec(ctx, `UPDATE notice_outbox SET attempts=attempts+1,due=now()+CASE WHEN attempts=0 THEN interval '1 minute' ELSE interval '5 minutes' END WHERE notice_id=$1::uuid AND channel=$2`, id, ch)
	} else {
		_, err = tx.Exec(ctx, `DELETE FROM notice_outbox WHERE notice_id=$1::uuid AND channel=$2`, id, ch)
	}
	if err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
