package main

import (
	"net/http"
	"slices"
	"strings"
	"unicode"

	"github.com/gin-gonic/gin"
)

// Probe the draft without persisting credentials or depending on the search service.
func (a api) modelProbe(test bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		var in struct {
			Endpoint, Model, Key string
			Clear                bool `json:"clear_key"`
			Revision             int64
		}
		if c.ShouldBindJSON(&in) != nil {
			fail(c, 400, "模型参数无效")
			return
		}
		s := aiConfig{Endpoint: strings.TrimRight(strings.TrimSpace(in.Endpoint), "/"), Model: strings.TrimSpace(in.Model)}
		key := strings.TrimSpace(in.Key)
		if !aiURL(s.Endpoint) || len(key) > 4096 || strings.ContainsAny(key, "\r\n") {
			fail(c, 400, "请检查接口地址和密钥，地址不要带查询参数或凭据")
			return
		}
		if test && (s.Model == "" || len(s.Model) > 200) {
			fail(c, 400, "请填写有效的模型名称")
			return
		}
		ctx := c.Request.Context()
		if in.Clear {
			key = ""
		} else if key == "" {
			old, err := a.aiSettings(ctx)
			if failed(c, err) {
				return
			}
			if old.Revision != in.Revision {
				fail(c, 409, "设置已变更，请刷新后重试")
				return
			}
			if old.HasKey {
				if old.Endpoint != s.Endpoint {
					fail(c, 400, "更换模型地址后请重新输入密钥，免密服务请勾选清除原密钥")
					return
				}
				key, err = old.key()
				if err != nil {
					fail(c, 400, "请重新输入模型密钥")
					return
				}
			}
		}
		if test {
			if _, err := s.chatWithKey(ctx, key, "只回复 OK。", "ping"); err != nil {
				fail(c, 502, err.Error())
				return
			}
			c.Status(204)
			return
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.Endpoint+"/models", nil)
		if err != nil {
			fail(c, 400, "模型地址无效")
			return
		}
		if key != "" {
			req.Header.Set("Authorization", "Bearer "+key)
		}
		var result struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
		}
		if aiJSON(req, &result) != nil || result.Data == nil {
			fail(c, 502, "获取模型失败，请检查地址、密钥和服务是否支持 /models，也可手动填写模型名称")
			return
		}
		ids := []string{}
		for _, m := range result.Data {
			id := strings.TrimSpace(m.ID)
			if id != "" && len(id) <= 200 && strings.IndexFunc(id, unicode.IsControl) < 0 && (key == "" || !strings.Contains(id, key)) {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		c.JSON(200, slices.Compact(ids))
	}
}
