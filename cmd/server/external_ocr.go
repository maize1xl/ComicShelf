package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image/jpeg"
	"net/http"
	"regexp"
	"strings"
	"time"

	"comicshelf/internal/db"
	"github.com/gin-gonic/gin"
	"golang.org/x/image/webp"
)

const externalLang = "external_alnum"

type ocrConfig struct {
	Enabled  bool   `json:"enabled"`
	Adult    bool   `json:"allow_adult"`
	Endpoint string `json:"endpoint"`
	Revision int64  `json:"revision"`
}

func (a api) ocrSettings(c *gin.Context) {
	if c.GetBool("token") || c.GetString("role") != "admin" {
		fail(c, 403, "需要管理员登录")
		return
	}
	ctx := c.Request.Context()
	var s ocrConfig
	if c.Request.Method == http.MethodGet {
		if !failed(c, a.pool.QueryRow(ctx, `SELECT enabled,allow_adult,endpoint,revision FROM external_ocr`).Scan(&s.Enabled, &s.Adult, &s.Endpoint, &s.Revision)) {
			c.JSON(200, s)
		}
		return
	}
	if c.ShouldBindJSON(&s) != nil {
		fail(c, 400, "配置无效")
		return
	}
	s.Endpoint = strings.TrimSpace(s.Endpoint)
	if (s.Enabled || s.Endpoint != "") && !aiURL(s.Endpoint) {
		fail(c, 400, "请填写完整 OCR 接口地址，不带凭据或查询参数")
		return
	}
	tag, err := a.pool.Exec(ctx, `UPDATE external_ocr SET enabled=$1,allow_adult=$2,endpoint=$3,revision=revision+1 WHERE revision=$4`, s.Enabled, s.Adult, s.Endpoint, s.Revision)
	if failed(c, err) {
		return
	}
	if tag.RowsAffected() != 1 {
		fail(c, 409, "配置已变化，请刷新后重试")
		return
	}
	audit(ctx, a.pool, c.MustGet("admin").(db.AdminRow).ID, "ocr.configure", "settings")
	s.Revision++
	c.JSON(200, s)
}

// Reuse the same default-deny policy at display, enqueue and dispatch.
const allowedOCR = ` FROM external_ocr o CROSS JOIN sources s
 JOIN shelf_books b ON b.id=s.book_id JOIN shelf_editions e ON e.id=b.edition_id
 JOIN shelf_series t ON t.id=e.series_id JOIN series_metadata m ON m.series_id=t.id
 WHERE s.id=$1::uuid AND s.media_version=$2 AND NOT s.missing AND s.issue='' AND t.merged_into IS NULL
 AND o.enabled AND (m.rating='general' OR (m.rating='adult' AND o.allow_adult))`

func (a api) externalOption(ctx context.Context, id string, version int64) (int64, string) {
	var rev int64
	var rating string
	if a.pool.QueryRow(ctx, `SELECT o.revision,m.rating`+allowedOCR, id, version).Scan(&rev, &rating) != nil {
		return 0, ""
	}
	return rev, rating
}

var ocrLetters = regexp.MustCompile(`^[A-Za-z0-9]*$`)

func (a api) sendOCR(ctx context.Context, source string, version int64, job, lease string, data []byte) (string, error) {
	denied := errors.New("外部 OCR 配置、分级或授权已变化，已停止发送")
	unavailable := errors.New("外部 OCR 请求失败，请检查服务地址与额度")
	img, err := webp.Decode(bytes.NewReader(data))
	if err != nil {
		return "", errors.New("页面转换失败")
	}
	var buf bytes.Buffer
	if jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}) != nil || buf.Len() > 4<<20 {
		return "", errors.New("页面过大或转换失败")
	}
	payload, err := json.Marshal(map[string][]byte{"base64_img": buf.Bytes()})
	if err != nil {
		return "", unavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return "", denied
	}
	defer tx.Rollback(context.Background())
	// Hold shared locks until the outgoing request finishes to serialize policy changes.
	var endpoint string
	err = tx.QueryRow(ctx, `SELECT o.endpoint`+allowedOCR+` AND EXISTS(SELECT FROM book_text_jobs j JOIN users u ON u.id=j.requested_by
 WHERE j.id=$3::uuid AND j.lease=$4::uuid AND j.state='running' AND j.source_id=s.id AND j.media_version=s.media_version
 AND j.ocr_revision=o.revision AND j.lang='external_alnum' AND u.enabled AND (u.is_admin OR u.role='admin') FOR SHARE OF j,u)
 FOR SHARE OF o,s,b,e,t,m`, source, version, job, lease).Scan(&endpoint)
	if err != nil || !aiURL(endpoint) {
		return "", denied
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", unavailable
	}
	req.Header.Set("Content-Type", "application/json")
	var result struct {
		Result *string `json:"result"`
	}
	if aiJSON(req, &result) != nil || result.Result == nil || len(*result.Result) > 64000 || !ocrLetters.MatchString(*result.Result) {
		return "", unavailable
	}
	return *result.Result, nil
}
