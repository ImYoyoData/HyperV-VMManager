package main

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// testProxy 启动一个临时代理，返回代理地址。
func testProxy(t *testing.T, target string) string {
	t.Helper()
	p, err := newProxyServerOnPort(target, 0)
	if err != nil {
		t.Fatalf("启动代理失败: %v", err)
	}
	t.Cleanup(p.close)
	return p.baseURL()
}

func TestProxyAcceptsSelfSignedTLS(t *testing.T) {
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok:"+r.URL.Path)
	}))
	defer backend.Close()

	base := testProxy(t, backend.URL)
	client := &http.Client{Timeout: 10 * time.Second}
	response, err := client.Get(base + "api/v1/ping")
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if string(body) != "ok:/api/v1/ping" {
		t.Fatalf("响应内容不对: %q", body)
	}
}

func TestProxyRewritesCookiesAndLocation(t *testing.T) {
	var backend *httptest.Server
	backend = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{
			Name:     "hvvm_session",
			Value:    "abc",
			Path:     "/",
			Secure:   true,
			HttpOnly: true,
			SameSite: http.SameSiteNoneMode,
		})
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, backend.URL+"/login", http.StatusFound)
			return
		}
		_, _ = io.WriteString(w, "ok")
	}))
	defer backend.Close()

	base := testProxy(t, backend.URL)
	client := &http.Client{
		Timeout: 10 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	response, err := client.Get(base + "login")
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	response.Body.Close()

	cookies := response.Header.Values("Set-Cookie")
	if len(cookies) != 1 {
		t.Fatalf("Set-Cookie 数量不对: %v", cookies)
	}
	cookie := cookies[0]
	if strings.Contains(cookie, "Secure") || strings.Contains(strings.ToLower(cookie), "samesite=none") {
		t.Fatalf("Cookie 没有被降级: %s", cookie)
	}

	redirectResponse, err := client.Get(base + "redirect")
	if err != nil {
		t.Fatalf("重定向请求失败: %v", err)
	}
	redirectResponse.Body.Close()
	location := redirectResponse.Header.Get("Location")
	if location != "/login" {
		t.Fatalf("重定向地址没有改写: %q", location)
	}
}

func TestProxyForwardsWebSocket(t *testing.T) {
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer conn.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		messageType, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		_ = conn.Write(ctx, messageType, append([]byte("echo:"), data...))
		_ = conn.Close(websocket.StatusNormalClosure, "")
	}))
	defer backend.Close()

	base := testProxy(t, backend.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(base, "http")+"ws", &websocket.DialOptions{
		HTTPClient: &http.Client{Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		}},
	})
	if err != nil {
		t.Fatalf("WebSocket 连接失败: %v", err)
	}
	defer conn.CloseNow()

	if err := conn.Write(ctx, websocket.MessageBinary, []byte("hi")); err != nil {
		t.Fatalf("发送失败: %v", err)
	}
	_, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("接收失败: %v", err)
	}
	if string(data) != "echo:hi" {
		t.Fatalf("WebSocket 响应不对: %q", data)
	}
}

func TestProxySetupConfig(t *testing.T) {
	configDirOverride = t.TempDir()
	t.Cleanup(func() { configDirOverride = "" })

	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer backend.Close()

	p, err := newProxyServerOnPort("", 0)
	if err != nil {
		t.Fatalf("启动代理失败: %v", err)
	}
	defer p.close()

	response, err := http.Get(p.baseURL() + "__shell/config")
	if err != nil {
		t.Fatalf("读取配置失败: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("读取配置状态码: %d", response.StatusCode)
	}

	body := strings.NewReader(`{"url":"` + backend.URL + `"}`)
	post, err := http.Post(p.baseURL()+"__shell/config", "application/json", body)
	if err != nil {
		t.Fatalf("保存配置失败: %v", err)
	}
	post.Body.Close()
	if post.StatusCode != http.StatusOK {
		t.Fatalf("保存配置状态码: %d", post.StatusCode)
	}
	if p.currentTargetURL() != backend.URL {
		t.Fatalf("代理目标不对: %s", p.currentTargetURL())
	}
}

func TestNormalizeURL(t *testing.T) {
	cases := map[string]string{
		"vmm.example.com:17890":      "https://vmm.example.com:17890",
		"http://10.0.0.2:17890":      "http://10.0.0.2:17890",
		" https://vmm.example.com/ ": "https://vmm.example.com/",
	}
	for input, want := range cases {
		got, err := normalizeURL(input)
		if err != nil {
			t.Fatalf("%q 解析失败: %v", input, err)
		}
		if got != want {
			t.Fatalf("%q => %q，期望 %q", input, got, want)
		}
	}
	if _, err := normalizeURL("ftp://example.com"); err == nil {
		t.Fatal("ftp 地址应该被拒绝")
	}
}
