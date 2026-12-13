package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPushDestinations(t *testing.T) {
	for _, s := range []string{"http://example.org/x", "https://localhost/", "https://127.0.0.1/", "https://[::ffff:127.0.0.1]/", "https://169.254.169.254/", "https://10.0.0.1/", "https://100.64.0.1/", "https://[fc00::1]/", "https://[::1]/", "https://example.org:8443/", "https://name@example.org/"} {
		if validPushURL(s, false) {
			t.Errorf("unexpected destination %q", s)
		}
	}
	if _, err := dialPush(context.Background(), "tcp", "127.0.0.1:443"); err == nil || !strings.Contains(err.Error(), "公网") {
		t.Fatal("missing connect-time filter")
	}
	if robotKey("https://example.org/cgi-bin/webhook/send?key=fixture") != "" || robotKey("https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=fixture") != "fixture" {
		t.Fatal("robot URL validation")
	}
	if (pushSecret{Corp: "demo", Agent: "100001", Key: "fixture", Chat: "@all"}).valid("wecom") {
		t.Fatal("broadcast accepted")
	}
}
func testJSONChannels(t *testing.T, check func(string, string, string, int) *httptest.ResponseRecorder, exec func(string), drain func()) {
	path := "/api/v1/notices/channels/"
	oldPublic, oldClient := publicPushTransport, pushClient
	defer func() { publicPushTransport = oldPublic; pushClient = oldClient }()
	appTokens.Lock()
	clear(appTokens.values)
	appTokens.Unlock()
	calls := map[string]int{}
	mock := pushMock(func(r *http.Request) (*http.Response, error) {
		calls[r.URL.Path]++
		out := `{"errcode":0}`
		code := 200
		if r.URL.Scheme != "https" {
			t.Fatal("non TLS")
		}
		if r.URL.Path == "/cgi-bin/gettoken" {
			if r.Method != "GET" || r.URL.Query().Get("corpid") != "democorp" || r.URL.Query().Get("corpsecret") != "fixtureKey" {
				t.Fatal("invalid token call")
			}
			out = `{"errcode":0,"access_token":"fixtureSession","expires_in":7200}`
		} else {
			var v map[string]any
			if r.Method != "POST" || json.NewDecoder(r.Body).Decode(&v) != nil {
				t.Fatal("invalid JSON")
			}
			encoded, _ := json.Marshal(v)
			if strings.Contains(string(encoded), "private-data") {
				t.Fatal("notice leaked")
			}
			switch r.URL.Path {
			case "/cgi-bin/message/send":
				if r.URL.Host != "qyapi.weixin.qq.com" || v["agentid"] != float64(10001) || v["touser"] != "reader1" || r.URL.Query().Get("access_token") != "fixtureSession" {
					t.Fatal("invalid application message")
				}
			case "/cgi-bin/webhook/send":
				if r.URL.Query().Get("key") != "robotFixture" || v["msgtype"] != "text" {
					t.Fatal("invalid robot message")
				}
			case "/push", "/mobile/push":
				if v["device_key"] != "deviceFixture" {
					t.Fatal("invalid Bark device")
				}
				out = `{"code":200}`
			case "/notify":
				if r.Header.Get("Authorization") != "Bearer fixtureBearer" || v["source"] != "ComicShelf" || (v["event"] != "test" && v["event"] != "pt.download") {
					t.Fatal("invalid webhook")
				}
				code = 204
				out = ""
			default:
				t.Fatal("unexpected request")
			}
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(out))}, nil
	})
	publicPushTransport = mock
	pushClient = &http.Client{Transport: mock}
	check("PUT", path+"webhook", `{"events":["follow"],"endpoint":"https://127.0.0.1/"}`, 400)
	for ch, fields := range map[string]string{"wecom": `"corp":"democorp","agent":"10001","chat":"reader1","key":"fixtureKey"`, "wecom_bot": `"key":"robotFixture"`, "bark": `"key":"deviceFixture"`, "webhook": `"endpoint":"https://hooks.example.org/notify","key":"fixtureBearer"`} {
		check("PUT", path+ch, `{"events":["pt.download"],"enabled":true,`+fields+`}`, 204)
		check("POST", path+ch+"/test", `{}`, 204)
	}
	body := check("GET", strings.TrimSuffix(path, "/"), "", 200).Body.String()
	if strings.Contains(strings.ToLower(body), "fixture") || strings.Contains(body, "reader1") || strings.Contains(body, "hooks.example") {
		t.Fatal("exposed config")
	}
	check("PUT", path+"bark", `{"enabled":true,"events":["pt.download"],"key":"deviceFixture","endpoint":"https://bark.example.org/mobile/"}`, 204)
	exec(`INSERT INTO user_notices(user_id,kind,title,message,event_key) SELECT user_id,'pt.download','private-data','private-data','push-test-extra' FROM notice_channels WHERE channel='webhook'`)
	drain()
	for route, want := range map[string]int{"/cgi-bin/gettoken": 1, "/cgi-bin/message/send": 2, "/cgi-bin/webhook/send": 2, "/push": 1, "/mobile/push": 1, "/notify": 2} {
		if calls[route] != want {
			t.Errorf("%s requests %d, want %d", route, calls[route], want)
		}
	}
}
