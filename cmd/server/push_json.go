package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const wecomAPI = "https://qyapi.weixin.qq.com/cgi-bin/"

var (
	appIDPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{4,64}$`)
	agentPattern  = regexp.MustCompile(`^[1-9][0-9]{0,8}$`)
	memberPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_@.\-]{0,63}$`)
	devicePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{6,256}$`)
	bearerPattern = regexp.MustCompile(`^[A-Za-z0-9._~+/=-]+$`)
)

func robotKey(raw string) string {
	if devicePattern.MatchString(raw) {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != "qyapi.weixin.qq.com" || u.Path != "/cgi-bin/webhook/send" || u.User != nil || u.Fragment != "" {
		return ""
	}
	k := u.Query().Get("key")
	if !devicePattern.MatchString(k) {
		return ""
	}
	return k
}

var excludedPushNets = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"), netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"), netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
}

func pushPublicIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" || ip.Is6() && ip.As16()[0]>>5 != 1 {
		return false
	}
	for _, n := range excludedPushNets {
		if n.Contains(ip) {
			return false
		}
	}
	return true
}
func validPushURL(raw string, bark bool) bool {
	if len(raw) > 2048 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.Port() != "" && u.Port() != "443" || bark && (u.RawQuery != "" || u.ForceQuery) {
		return false
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if ip, err := netip.ParseAddr(host); err == nil {
		return pushPublicIP(ip)
	}
	return strings.Contains(host, ".") && !strings.HasSuffix(host, ".localhost") && !strings.HasSuffix(host, ".local") && !strings.ContainsAny(host, "%\\")
}

// Resolve once, verify all answers and dial a literal address. TLS still verifies the original hostname.
func dialPush(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "443" {
		return nil, errors.New("无效的推送端口")
	}
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(ips) == 0 {
		return nil, errors.New("推送域名解析失败")
	}
	for _, ip := range ips {
		if !pushPublicIP(ip) {
			return nil, errors.New("推送地址必须为公网地址")
		}
	}
	d := net.Dialer{Timeout: 3 * time.Second}
	for _, ip := range ips {
		conn, err := d.DialContext(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
		if err == nil {
			return conn, nil
		}
	}
	return nil, errors.New("无法连接推送服务")
}

var publicPushTransport http.RoundTripper = &http.Transport{DialContext: dialPush, DisableKeepAlives: true, TLSHandshakeTimeout: 4 * time.Second}

type providerReply struct {
	Error      *int   `json:"errcode"`
	Code       *int   `json:"code"`
	Invalid    string `json:"invaliduser"`
	Unlicensed string `json:"unlicenseduser"`
	Token      string `json:"access_token"`
	TTL        int    `json:"expires_in"`
}

func requestPush(client *http.Client, req *http.Request, hook bool) (providerReply, string, bool) {
	var out providerReply
	res, err := client.Do(req)
	if err != nil {
		return out, "无法确认送达，请检查网络与公网地址", false
	}
	defer res.Body.Close()
	if res.StatusCode == 429 || res.StatusCode >= 500 {
		return out, "渠道限流或暂不可用", true
	}
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return out, "渠道拒绝请求，请检查地址与凭据", false
	}
	if !hook && json.NewDecoder(io.LimitReader(res.Body, 65536)).Decode(&out) != nil {
		return out, "渠道响应格式异常", false
	}
	return out, "", false
}

type wecomToken struct {
	value string
	until time.Time
}

var appTokens = struct {
	sync.Mutex
	values map[[32]byte]wecomToken
}{values: make(map[[32]byte]wecomToken)}

func appToken(ctx context.Context, client *http.Client, s pushSecret, id [32]byte) (string, string, bool) {
	appTokens.Lock()
	cached := appTokens.values[id]
	appTokens.Unlock()
	if time.Now().Before(cached.until) {
		return cached.value, "", false
	}
	q := url.Values{"corpid": {s.Corp}, "corpsecret": {s.Key}}
	req, err := http.NewRequestWithContext(ctx, "GET", wecomAPI+"gettoken?"+q.Encode(), nil)
	if err != nil {
		return "", "应用参数无效", false
	}
	out, msg, retry := requestPush(client, req, false)
	if msg != "" {
		return "", msg, retry
	}
	if out.Error == nil || *out.Error != 0 || out.Token == "" {
		return "", "应用认证失败，请检查企业 ID、应用密钥和可信 IP", out.Error != nil && (*out.Error == -1 || *out.Error == 45009)
	}
	if out.TTL > 120 {
		appTokens.Lock()
		if len(appTokens.values) >= 512 {
			clear(appTokens.values)
		}
		appTokens.values[id] = wecomToken{out.Token, time.Now().Add(time.Duration(min(out.TTL, 7200)-120) * time.Second)}
		appTokens.Unlock()
	}
	return out.Token, "", false
}
func deliverJSON(ctx context.Context, client *http.Client, ch string, s pushSecret, text string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	title := "ComicShelf · " + text
	body := "请打开 ComicShelf 查看详情。"
	var endpoint string
	var payload map[string]any
	var id [32]byte
	switch ch {
	case "wecom", "wecom_bot":
		payload = map[string]any{"msgtype": "text", "text": map[string]string{"content": title + "\n" + body}}
		if ch == "wecom_bot" {
			endpoint = wecomAPI + "webhook/send?key=" + url.QueryEscape(robotKey(s.Key))
		} else {
			id = sha256.Sum256([]byte(s.Corp + "\x00" + s.Agent + "\x00" + s.Key))
			token, msg, retry := appToken(ctx, client, s, id)
			if msg != "" {
				return msg, retry
			}
			endpoint = wecomAPI + "message/send?access_token=" + url.QueryEscape(token)
			agent, _ := strconv.Atoi(s.Agent)
			payload["agentid"] = agent
			payload["touser"] = s.Chat
		}
	case "bark":
		endpoint = "https://api.day.app/push"
		if s.Endpoint != "" {
			endpoint = strings.TrimRight(s.Endpoint, "/") + "/push"
		}
		payload = map[string]any{"title": title, "body": body, "device_key": s.Key, "group": "ComicShelf"}
	case "webhook":
		endpoint = s.Endpoint
		event := map[string]string{"新作品已入库": "library.new", "书架作品有更新": "library.update", "资源库扫描异常": "scan.issue", "测试通知": "test", "追更发现新资源": "follow", "下载完成": "pt.download", "漫画已入库": "pt.import.indexed", "漫画入库需要处理": "pt.import.issue"}[text]
		payload = map[string]any{"source": "ComicShelf", "event": event, "title": title, "message": body}
	default:
		return "未知渠道", false
	}
	if s.Endpoint != "" && (ch == "webhook" || ch == "bark") {
		client = &http.Client{Transport: publicPushTransport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "推送内容无效", false
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(data))
	if err != nil {
		return "推送地址无效", false
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	if ch == "webhook" && s.Key != "" {
		req.Header.Set("Authorization", "Bearer "+s.Key)
	}
	out, msg, retry := requestPush(client, req, ch == "webhook")
	if msg != "" {
		return msg, retry
	}
	switch ch {
	case "webhook":
		return "", false
	case "bark":
		if out.Code != nil && *out.Code == 200 {
			return "", false
		}
		return "Bark 拒绝，请检查设备密钥与服务地址", out.Code != nil && *out.Code == 429
	default:
		if out.Error == nil {
			return "企业微信未返回状态码", false
		}
		if *out.Error == 0 && out.Invalid == "" && out.Unlicensed == "" {
			return "", false
		}
		if ch == "wecom" && (*out.Error == 42001 || *out.Error == 40014) {
			appTokens.Lock()
			delete(appTokens.values, id)
			appTokens.Unlock()
			return "企业微信凭证过期", true
		}
		return "企业微信拒绝，请检查凭据、接收成员及可信 IP", *out.Error == -1 || *out.Error == 45009
	}
}
