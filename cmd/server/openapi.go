package main

import (
	"github.com/gin-gonic/gin"
	"strings"
)

// Derive the documented surface from the same allowlist used for Bearer requests.
func openAPISpec(routes gin.RoutesInfo) map[string]any {
	paths := map[string]any{}
	for _, r := range routes {
		if !strings.HasPrefix(r.Path, "/api/v1/") {
			continue
		}
		path := strings.TrimPrefix(r.Path, "/api/v1")
		scope := requiredTokenScope(path, r.Method)
		if scope == "" {
			continue
		}
		params := []any{}
		parts := strings.Split(path, "/")
		for i, p := range parts {
			if strings.HasPrefix(p, ":") {
				name := strings.TrimPrefix(p, ":")
				schema := map[string]any{"type": "string", "format": "uuid"}
				if name != "id" {
					schema = map[string]any{"type": "integer", "minimum": 1}
				}
				params = append(params, map[string]any{"name": name, "in": "path", "required": true, "schema": schema})
				parts[i] = "{" + name + "}"
			}
		}
		if kind := mediaKinds[path]; kind != "" && r.Method == "GET" {
			params = append(params, map[string]any{"name": "cs_static", "in": "query", "description": "资源类型提示，响应头 X-ComicShelf-Resource 以实际路由为准。受限资源禁止 CDN 共享缓存。", "schema": map[string]any{"type": "string", "enum": []string{kind}}})
		}
		queries := []string{}
		switch path {
		case "/opds":
			queries = []string{"q", "page"}
		case "/shelf":
			queries = []string{"q", "root", "author", "tag", "status", "format", "sort", "page", "size"}
		case "/pt/items":
			queries = []string{"q", "page", "feed"}
		case "/pt/downloads":
			queries = []string{"page"}
		case "/tasks":
			queries = []string{"state", "root", "page"}
		case "/personal/items":
			queries = []string{"kind", "q", "page", "list", "date"}
		case "/books/:id/reader":
			queries = []string{"source", "bookmark"}
		}
		for _, name := range queries {
			schema := map[string]any{"type": "string"}
			if name == "page" || name == "size" {
				schema = map[string]any{"type": "integer", "minimum": 1}
			}
			params = append(params, map[string]any{"name": name, "in": "query", "schema": schema})
		}
		mime := "application/json"
		schema := any(map[string]any{"description": "结构随接口变化；列表与阅读清单只包含授权对象"})
		if strings.Contains(path, "/cover") || strings.Contains(path, "/pages/") || strings.Contains(path, "/images/") {
			mime = "image/webp"
			schema = map[string]any{"type": "string", "format": "binary"}
		}
		if path == "/tasks/events" {
			mime = "text/event-stream"
			schema = map[string]any{"type": "string"}
		}
		if path == "/opds" || path == "/opds/search" {
			mime = opdsType
			if path == "/opds/search" {
				mime = "application/opensearchdescription+xml"
			}
			schema = map[string]any{"type": "string"}
		}
		content := map[string]any{mime: map[string]any{"schema": schema}}
		if path == "/opds/sources/:id/file" {
			content = map[string]any{}
			for _, format := range []string{"ZIP", "RAR4", "7Z", "PDF", "EPUB"} {
				content[opdsMIME(format)] = map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}}
			}
			params = append(params, map[string]any{"name": "Range", "in": "header", "schema": map[string]any{"type": "string"}})
		}
		if path == "/shelf/:id/cover" {
			// Shelf covers may reuse an existing JPEG or PNG cache entry.
			for _, typ := range []string{"image/jpeg", "image/png"} {
				content[typ] = map[string]any{"schema": schema}
			}
		}
		responses := map[string]any{"2XX": map[string]any{"description": "操作成功；扫描入队返回202和task_id，无内容返回204", "content": content}}
		for _, status := range []string{"400", "401", "403", "404", "409", "413", "503"} {
			responses[status] = map[string]any{"description": map[string]string{"400": "参数无效", "401": "令牌失效或账号停用", "403": "模块/写入关闭或范围不足", "404": "资源不存在或不在授权范围", "409": "版本冲突或状态不允许", "413": "请求体超过限制", "503": "服务暂不可用"}[status], "content": map[string]any{"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}}}}
		}
		op := map[string]any{"summary": r.Method + " " + path, "tags": []string{scope}, "x-required-scope": scope, "parameters": params, "responses": responses}
		if r.Method != "GET" {
			params = append(params, map[string]any{"name": "X-ComicShelf", "in": "header", "required": true, "schema": map[string]any{"type": "string", "enum": []string{"1"}}})
			op["parameters"] = params
			body := map[string]any{"type": "object"}
			example := map[string]any{}
			switch path {
			case "/personal/favorites/:id":
				body = map[string]any{"type": "object", "required": []string{"favorite"}, "properties": map[string]any{"favorite": map[string]any{"type": "boolean"}}}
				example["favorite"] = true
			case "/books/:id/progress":
				example = map[string]any{"source": "来源UUID", "media_version": 1, "revision": 0, "page": 1, "offset": 0, "locator": "", "completed": false, "mode": "single", "direction": "rtl", "fit": "width"}
			case "/personal/books/:id/state":
				example = map[string]any{"state": "completed", "revision": 0}
			case "/personal/preferences":
				example = map[string]any{"mode": "single", "direction": "rtl", "fit": "width", "zoom": 100, "revision": 0}
			case "/personal/lists":
				example = map[string]any{"name": "周末阅读"}
			case "/personal/lists/:id":
				example = map[string]any{"name": "周末阅读", "items": []string{}, "revision": 1, "delete": false}
			case "/personal/bookmarks":
				example = map[string]any{"book": "卷册UUID", "source": "来源UUID", "media_version": 1, "page": 1, "offset": 0, "note": "备注"}
			case "/personal/bookmarks/:id":
				example = map[string]any{"note": "修订备注", "delete": false}
			}
			op["requestBody"] = map[string]any{"required": true, "content": map[string]any{"application/json": map[string]any{"schema": body, "example": example}}}
		}
		normalized := strings.Join(parts, "/")
		if paths[normalized] == nil {
			paths[normalized] = map[string]any{}
		}
		paths[normalized].(map[string]any)[strings.ToLower(r.Method)] = op
	}
	return map[string]any{"openapi": "3.1.0", "info": map[string]any{"title": "ComicShelf 开放API", "version": appVersion, "description": "仅描述支持Bearer令牌的业务接口。管理员先启用开放API；写入另需全局写入开关和对应scope。用户当前角色、资源库授权和令牌库范围取交集。HTTP仅允许本机，远程需HTTPS（或由本机反向代理终止TLS）。不开放账号管理、服务器目录或系统配置。OPDS下载原文件须单独download:read范围，支持Range；OPDS也可用Basic认证，密码填写个人令牌。MCP单独使用/mcp Streamable HTTP，不使用REST的X-ComicShelf头。"}, "servers": []any{map[string]string{"url": "/api/v1"}}, "security": []any{map[string]any{"bearerAuth": []string{}}}, "components": map[string]any{"securitySchemes": map[string]any{"bearerAuth": map[string]any{"type": "http", "scheme": "bearer", "bearerFormat": "ComicShelf access token"}}, "schemas": map[string]any{"Error": map[string]any{"type": "object", "required": []string{"error"}, "properties": map[string]any{"error": map[string]any{"type": "string"}}}}}, "paths": paths}
}
