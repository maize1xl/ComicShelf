package main

import (
	"context"
	"fmt"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type pushMock func(*http.Request) (*http.Response, error)

func (f pushMock) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func testPersonalPush(t *testing.T, p *pgxpool.Pool, check func(string, string, string, int) *httptest.ResponseRecorder) {
	t.Chdir(t.TempDir())
	ctx := context.Background()
	a := api{pool: p}
	exec := func(sql string) {
		t.Helper()
		if _, err := p.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec(`UPDATE pt_settings SET enabled=true`)
	defer exec(`UPDATE pt_settings SET enabled=false;DELETE FROM user_notices WHERE event_key LIKE 'push-test-%';DELETE FROM notice_channels`)
	path := "/api/v1/notices/channels"
	key := "SCT" + strings.Repeat("x", 25)
	bot := "123456:" + strings.Repeat("z", 32)
	check("PUT", path+"/wechat", `{"enabled":true,"key":"bad","events":["follow"]}`, 400)
	check("PUT", path+"/wechat", fmt.Sprintf(`{"enabled":true,"key":%q,"events":["follow"]}`, key), 204)
	check("PUT", path+"/telegram", fmt.Sprintf(`{"enabled":true,"key":%q,"chat":"-12345678","events":["follow","pt.import"]}`, bot), 204)
	body := check("GET", path, "", 200).Body.String()
	if strings.Contains(body, key) || strings.Contains(body, bot) || strings.Contains(body, "12345678") || strings.Contains(body, "secret") {
		t.Fatal("credentials disclosed")
	}
	var calls int
	code := 200
	client := &http.Client{Transport: pushMock(func(r *http.Request) (*http.Response, error) {
		calls++
		if err := r.ParseForm(); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(r.Form.Encode(), "sensitive") || r.Method != "POST" || r.URL.Scheme != "https" {
			t.Fatal("unsafe payload")
		}
		response := `{"code":0}`
		switch r.URL.Host {
		case "api.telegram.org":
			if r.Form.Get("chat_id") != "-12345678" || r.URL.Path != "/bot"+bot+"/sendMessage" || r.Form.Get("text") == "" {
				t.Fatal("bad Telegram request")
			}
			response = `{"ok":true}`
		case "sctapi.ftqq.com":
			if r.URL.Path != "/"+key+".send" || r.Form.Get("title") == "" {
				t.Fatal("bad WeChat request")
			}
		default:
			t.Fatal("unexpected endpoint")
		}
		return &http.Response{StatusCode: code, Body: io.NopCloser(strings.NewReader(response))}, nil
	})}
	emit := func(kind, id string) {
		t.Helper()
		_, err := p.Exec(ctx, `INSERT INTO user_notices(user_id,kind,title,message,event_key) SELECT user_id,$1,'sensitive','sensitive',$2 FROM notice_channels WHERE channel='wechat' ON CONFLICT DO NOTHING`, kind, "push-test-"+id)
		if err != nil {
			t.Fatal(err)
		}
	}
	original := pushClient
	pushClient = client
	defer func() { pushClient = original }()
	check("POST", path+"/wechat/test", `{}`, 204)
	check("POST", path+"/wechat/test", `{}`, 429)
	check("POST", path+"/telegram/test", `{}`, 204)
	if calls != 2 {
		t.Fatal("test delivery rate limit")
	}
	calls = 0
	exec(`INSERT INTO user_notices(user_id,kind,title,event_key) SELECT id,'follow','private','push-test-other' FROM users WHERE id NOT IN(SELECT user_id FROM notice_channels) LIMIT 1`)
	drain := func() {
		t.Helper()
		for range 8 {
			ok, err := a.pushNext(ctx, pushClient)
			if err != nil {
				t.Fatal(err)
			}
			if !ok {
				return
			}
		}
		t.Fatal("queue loop")
	}
	emit("follow", "1")
	emit("follow", "1")
	emit("pt.download", "2")
	drain()
	if calls != 2 {
		t.Fatalf("expected two deliveries, got %d", calls)
	}
	code = 429
	emit("pt.import", "3")
	drain()
	if calls != 3 {
		t.Fatal("wrong retry delay")
	}
	code = 200
	exec(`UPDATE notice_outbox SET due=now()`)
	drain()
	if calls != 4 {
		t.Fatal("missing retry")
	}
	emit("follow", "4")
	check("PUT", path+"/wechat", `{"enabled":false,"events":["follow"]}`, 204)
	check("DELETE", path+"/telegram", "", 204)
	drain()
	if calls != 4 {
		t.Fatal("disabled destination sent")
	}
	check("PUT", path+"/wechat", `{"enabled":true,"events":["follow"]}`, 204)
	emit("follow", "5")
	exec(`UPDATE pt_settings SET enabled=false`)
	drain()
	if calls != 4 {
		t.Fatal("PT disabled")
	}
	check("PUT", path+"/wechat", `{"enabled":true,"events":["library.new","library.update","scan.issue","follow","pt.download","pt.import"]}`, 204)
	for _, kind := range []string{"library.new", "library.update", "scan.issue", "pt.download", "pt.import", "follow"} {
		emit(kind, "independent-"+kind)
		drain()
	}
	if calls != 7 {
		t.Fatalf("expected three independent pushes with PT off, calls=%d", calls)
	}
	check("PUT", path+"/wechat", `{"enabled":true,"events":["follow"]}`, 204)
	exec(`UPDATE pt_settings SET enabled=true`)
	testJSONChannels(t, check, exec, drain)
}
