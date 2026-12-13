package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Administrators may explicitly configure LAN services. Metadata, link-local,
// unspecified and multicast addresses are never valid integration targets.
func ptURL(raw string) (*url.URL, error) {
	u, e := url.Parse(strings.TrimSpace(raw))
	if e != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil || u.Fragment != "" || len(raw) > 4096 {
		return nil, errors.New("请输入有效的HTTP/HTTPS地址，不使用URL用户名或密码")
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !ptIPAllowed(ip) {
		return nil, errors.New("不允许访问此网络地址")
	}
	return u, nil
}
func ptIPAllowed(ip net.IP) bool {
	return !ip.IsUnspecified() && !ip.IsMulticast() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast()
}
func ptClient() *http.Client {
	jar, _ := cookiejar.New(nil)
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := &http.Transport{Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		host, port, e := net.SplitHostPort(address)
		if e != nil {
			return nil, e
		}
		ips, e := net.DefaultResolver.LookupIPAddr(ctx, host)
		if e != nil {
			return nil, errors.New("地址解析失败")
		}
		for _, ip := range ips {
			if !ptIPAllowed(ip.IP) {
				return nil, errors.New("网络地址不可用")
			}
		}
		for _, ip := range ips {
			conn, e := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if e == nil {
				return conn, nil
			}
		}
		return nil, errors.New("连接失败")
	}}
	return &http.Client{Timeout: 15 * time.Second, Jar: jar, Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func ptHTTP(ctx context.Context, client *http.Client, method, raw string, form url.Values) ([]byte, error) {
	if _, e := ptURL(raw); e != nil {
		return nil, e
	}
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, e := http.NewRequestWithContext(ctx, method, raw, body)
	if e != nil {
		return nil, errors.New("请求地址无效")
	}
	req.Header.Set("User-Agent", "ComicShelf/"+appVersion)
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	u, _ := url.Parse(raw)
	req.Header.Set("Referer", u.Scheme+"://"+u.Host+"/")
	resp, e := client.Do(req)
	if e != nil {
		return nil, errors.New("外部服务连接失败或超时")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("外部服务返回HTTP %d（不跟随重定向）", resp.StatusCode)
	}
	b, e := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024+1))
	if e != nil || len(b) > 4*1024*1024 {
		return nil, errors.New("外部响应过大或读取失败")
	}
	return b, nil
}

type ptEntry struct {
	Key, Title, URL, Published string
	Size                       int64
}
type ptXMLItem struct {
	Title     string `xml:"title"`
	GUID      string `xml:"guid"`
	Link      string `xml:"link"`
	Date      string `xml:"pubDate"`
	Enclosure struct {
		URL    string `xml:"url,attr"`
		Length int64  `xml:"length,attr"`
	} `xml:"enclosure"`
	Attrs []struct {
		Name  string `xml:"name,attr"`
		Value string `xml:"value,attr"`
	} `xml:"attr"`
}

func ptParseFeed(b []byte, base *url.URL, keyword string) ([]ptEntry, error) {
	var feed struct {
		XMLName xml.Name
		Items   []ptXMLItem `xml:"channel>item"`
	}
	if xml.Unmarshal(b, &feed) != nil || feed.XMLName.Local != "rss" {
		return nil, errors.New("站点未返回有效RSS/Torznab数据")
	}
	if len(feed.Items) > 1000 {
		return nil, errors.New("单次订阅超过1000条，请缩小站点查询范围")
	}
	result := []ptEntry{}
	seen := map[string]bool{}
	for _, item := range feed.Items {
		title := strings.TrimSpace(item.Title)
		if title == "" || len([]rune(title)) > 500 || keyword != "" && !strings.Contains(strings.ToLower(title), strings.ToLower(keyword)) {
			continue
		}
		raw := strings.TrimSpace(item.Enclosure.URL)
		if raw == "" {
			raw = strings.TrimSpace(item.Link)
		}
		u, e := url.Parse(raw)
		if e != nil || raw == "" {
			continue
		}
		u = base.ResolveReference(u)
		if u.Scheme == "magnet" {
			if !strings.HasPrefix(u.Query().Get("xt"), "urn:btih:") {
				continue
			}
		} else {
			if _, e = ptURL(u.String()); e != nil || !strings.EqualFold(u.Host, base.Host) || u.Scheme != base.Scheme {
				continue
			}
		}
		key := item.GUID
		if key == "" {
			key = u.String()
		}
		sum := sha256.Sum256([]byte(key))
		key = hex.EncodeToString(sum[:])
		if seen[key] {
			continue
		}
		seen[key] = true
		size := item.Enclosure.Length
		for _, a := range item.Attrs {
			if a.Name == "size" {
				if n, e := strconv.ParseInt(a.Value, 10, 64); e == nil {
					size = n
				}
			}
		}
		if size < 0 {
			size = 0
		}
		result = append(result, ptEntry{key, title, u.String(), item.Date, size})
	}
	return result, nil
}
func ptFetch(ctx context.Context, raw, kind, keyword string) ([]ptEntry, error) {
	return ptFetchWithClient(ctx, ptClient(), raw, kind, keyword)
}
func ptFetchWithClient(ctx context.Context, client *http.Client, raw, kind, keyword string) ([]ptEntry, error) {
	u, e := ptURL(raw)
	if e != nil {
		return nil, e
	}
	if kind == "torznab" {
		q := u.Query()
		q.Set("t", "search")
		q.Set("limit", "100")
		if keyword != "" {
			q.Set("q", keyword)
		}
		u.RawQuery = q.Encode()
	}
	b, e := ptHTTP(ctx, client, "GET", u.String(), nil)
	if e != nil {
		return nil, e
	}
	return ptParseFeed(b, u, keyword)
}

type ptQB struct {
	client *http.Client
	base   string
}

func ptLogin(ctx context.Context, raw, user, password string) (*ptQB, error) {
	u, e := ptURL(raw)
	if e != nil || u.RawQuery != "" {
		return nil, errors.New("下载器地址无效")
	}
	q := &ptQB{ptClient(), strings.TrimRight(raw, "/")}
	b, e := ptHTTP(ctx, q.client, "POST", q.base+"/api/v2/auth/login", url.Values{"username": {user}, "password": {password}})
	if e != nil {
		return nil, e
	}
	if strings.TrimSpace(string(b)) != "Ok." && strings.TrimSpace(string(b)) != "" {
		return nil, errors.New("下载器登录失败")
	}
	return q, nil
}
func (q *ptQB) add(ctx context.Context, raw, path, tag string) error {
	b, e := ptHTTP(ctx, q.client, "POST", q.base+"/api/v2/torrents/add", url.Values{"urls": {raw}, "savepath": {path}, "tags": {tag}, "autoTMM": {"false"}})
	if e != nil {
		return e
	}
	if strings.TrimSpace(string(b)) != "Ok." && strings.TrimSpace(string(b)) != "" {
		return errors.New("下载器未确认接收任务")
	}
	return nil
}

type ptTorrent struct {
	Hash          string  `json:"hash"`
	Progress      float64 `json:"progress"`
	State         string  `json:"state"`
	ContentPath   string  `json:"content_path"`
	Tags          string  `json:"tags"`
	DownloadSpeed int64   `json:"dlspeed"`
	UploadSpeed   int64   `json:"upspeed"`
	ETA           int64   `json:"eta"`
	Category      string  `json:"category"`
}

func (q *ptQB) list(ctx context.Context, tag string) ([]ptTorrent, error) {
	b, e := ptHTTP(ctx, q.client, "GET", q.base+"/api/v2/torrents/info?tag="+url.QueryEscape(tag), nil)
	if e != nil {
		return nil, e
	}
	var all []ptTorrent
	if json.Unmarshal(b, &all) != nil {
		return nil, errors.New("下载器状态响应无效")
	}
	items := []ptTorrent{}
	for _, v := range all {
		for _, t := range strings.Split(v.Tags, ",") {
			if strings.TrimSpace(t) == tag {
				items = append(items, v)
				break
			}
		}
	}
	return items, nil
}
