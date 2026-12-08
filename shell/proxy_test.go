package main

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "hyperv-console-shell-test")
	if err != nil {
		panic(err)
	}
	configDirOverride = dir
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

func testConfig(urls ...string) config {
	if len(urls) == 0 {
		return config{}
	}
	return config{Servers: urls, Current: urls[0]}
}

// testProxy 启动一个临时代理，返回代理地址。
func testProxy(t *testing.T, target string) string {
	t.Helper()
	p, err := newProxyServerOnPort(testConfig(target), 0)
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
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer backend.Close()

	p, err := newProxyServerOnPort(config{}, 0)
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

	body := strings.NewReader(`{"servers":["` + backend.URL + `"],"current":"` + backend.URL + `"}`)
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

	proxied, err := http.Get(p.baseURL())
	if err != nil {
		t.Fatalf("代理请求失败: %v", err)
	}
	proxied.Body.Close()
	if proxied.StatusCode != http.StatusOK {
		t.Fatalf("代理请求状态码: %d", proxied.StatusCode)
	}
}

func TestSwitchServer(t *testing.T) {
	first := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "first")
	}))
	defer first.Close()
	second := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "second")
	}))
	defer second.Close()

	p, err := newProxyServerOnPort(testConfig(first.URL, second.URL), 0)
	if err != nil {
		t.Fatalf("启动代理失败: %v", err)
	}
	defer p.close()

	p.mu.Lock()
	p.current = first.URL
	target, _ := parseTarget(first.URL)
	p.target.Store(target)
	p.mu.Unlock()

	body := strings.NewReader(`{"url":"` + second.URL + `"}`)
	response, err := http.Post(p.baseURL()+"__shell/switch", "application/json", body)
	if err != nil {
		t.Fatalf("切换失败: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("切换状态码: %d", response.StatusCode)
	}
	if p.currentTargetURL() != second.URL {
		t.Fatalf("切换后目标不对: %s", p.currentTargetURL())
	}
}

func TestProbePicksFastestReachable(t *testing.T) {
	reachable := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer reachable.Close()

	unreachable := "http://127.0.0.1:1"
	p, err := newProxyServerOnPort(testConfig(unreachable, reachable.URL), 0)
	if err != nil {
		t.Fatalf("启动代理失败: %v", err)
	}
	defer p.close()

	if p.currentTargetURL() != reachable.URL {
		t.Fatalf("自动选择结果不对: %s", p.currentTargetURL())
	}
}

func TestChooseFastest(t *testing.T) {
	results := []probeResult{
		{URL: "https://a", Reachable: false},
		{URL: "https://b", Reachable: true, LatencyMS: 80},
		{URL: "https://c", Reachable: true, LatencyMS: 20},
		{URL: "https://d", Reachable: true, LatencyMS: 50},
	}
	if got := chooseFastest(results); got != "https://c" {
		t.Fatalf("应选择延迟最低的服务器，得到 %q", got)
	}
	if got := chooseFastest([]probeResult{{URL: "https://a", Reachable: false}}); got != "" {
		t.Fatalf("全部不可达时应返回空，得到 %q", got)
	}
}

func TestProbeSelfSignedServer(t *testing.T) {
	backend := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	defer backend.Close()

	p, err := newProxyServerOnPort(config{}, 0)
	if err != nil {
		t.Fatalf("启动代理失败: %v", err)
	}
	defer p.close()

	result := p.probeOne(backend.URL)
	if !result.Reachable {
		t.Fatalf("自签名服务器应该可达: %+v", result)
	}
	if result.LatencyMS < 1 {
		t.Fatalf("延迟应该大于 0: %+v", result)
	}
}

func TestNormalizeConfig(t *testing.T) {
	legacy := normalizeConfig(config{URL: "vmm.example.com:17890"})
	if len(legacy.Servers) != 1 || legacy.Servers[0] != "https://vmm.example.com:17890" {
		t.Fatalf("旧版单地址配置没有迁移: %+v", legacy)
	}
	if legacy.Current != legacy.Servers[0] {
		t.Fatalf("当前地址应该指向唯一服务器: %+v", legacy)
	}

	duplicated := normalizeConfig(config{
		Servers: []string{"https://a.example.com", "https://a.example.com/", "ftp://bad"},
		Current: "https://missing.example.com",
	})
	if len(duplicated.Servers) != 1 || duplicated.Current != "https://a.example.com" {
		t.Fatalf("去重或 current 回退不对: %+v", duplicated)
	}
}

func TestNormalizeURL(t *testing.T) {
	cases := map[string]string{
		"vmm.example.com:17890":      "https://vmm.example.com:17890",
		"http://10.0.0.2:17890":      "http://10.0.0.2:17890",
		" https://vmm.example.com/ ": "https://vmm.example.com",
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
