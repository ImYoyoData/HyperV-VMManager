// 控制台套壳的本机反向代理。
//
// 套壳不直接让内嵌浏览器访问远程网页控制台：自签名证书在 WebView2 / WKWebView
// 里无法跳过，HTTPS 页面里的 WebSocket 也很容易受混合内容限制。这里在
// 127.0.0.1 上启动一个只监听本机的 HTTP 反向代理，由 Go 完成到远程服务器的
// TLS 连接（接受自签名证书），浏览器只访问 http://127.0.0.1:<端口>。
// 这样 Windows 和 macOS 都能使用，套壳也不需要关闭浏览器的安全策略。
package main

import (
	"context"
	"crypto/tls"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed setup.html setup.js
var setupAssets embed.FS

const (
	// 固定端口让 WebView 的 Cookie（登录会话）在套壳重启后仍然有效。
	preferredPort = 17891
	assumedPorts  = 5
	// 单个服务器的探测超时；启动时所有服务器并发探测。
	probeTimeout = 3 * time.Second
	// 探测结果缓存时间，避免打开服务器列表时重复等待。
	probeCacheTTL = 15 * time.Second
)

// probeResult 是一个服务器的连通性与延迟检测结果。
type probeResult struct {
	URL       string `json:"url"`
	Reachable bool   `json:"reachable"`
	LatencyMS int64  `json:"latencyMs"`
	Error     string `json:"error,omitempty"`
}

type probeSnapshot struct {
	Servers   []string      `json:"servers"`
	Results   []probeResult `json:"results"`
	CheckedAt time.Time     `json:"checkedAt"`
}

type proxyServer struct {
	srv         *http.Server
	ln          net.Listener
	port        int
	target      atomic.Pointer[url.URL]
	proxy       *httputil.ReverseProxy
	probeClient *http.Client

	mu      sync.RWMutex
	servers []string
	current string

	lastProbe atomic.Pointer[probeSnapshot]

	// autoSelect 切换了服务器时，在第一个代理响应里清掉旧服务器的登录 Cookie。
	pendingCookieClear atomic.Bool
}

// newProxyServer 启动本机反向代理，并在启动时自动选择延迟最低的可用服务器。
func newProxyServer(cfg config) (*proxyServer, error) {
	return newProxyServerOnPort(cfg, preferredPort)
}

// newProxyServerOnPort 允许测试指定端口；startPort 为 0 时由系统分配。
func newProxyServerOnPort(cfg config, startPort int) (*proxyServer, error) {
	normalized := normalizeConfig(cfg)
	p := &proxyServer{
		servers: normalized.Servers,
		current: normalized.Current,
	}
	if normalized.Current != "" {
		if target, err := url.Parse(normalized.Current); err == nil {
			p.target.Store(target)
		}
	}

	attempts := assumedPorts
	if startPort == 0 {
		attempts = 1
	}
	var lastErr error
	for offset := 0; offset < attempts; offset++ {
		port := startPort + offset
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			lastErr = err
			continue
		}
		p.ln = ln
		p.port = ln.Addr().(*net.TCPAddr).Port
		break
	}
	if p.ln == nil {
		return nil, fmt.Errorf("无法在本机启动套壳代理：%w", lastErr)
	}

	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		// 套壳的用途就是连接用户自己管理的控制台，自签名证书必须接受。
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, //nolint:gosec
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        64,
		MaxIdleConnsPerHost: 16,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 10 * time.Second,
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
	}

	p.probeClient = &http.Client{
		Transport: transport.Clone(),
		Timeout:   probeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	p.proxy = &httputil.ReverseProxy{
		Director:       p.director,
		Transport:      transport,
		FlushInterval:  -1, // WebSocket / 流式响应立即转发。
		ModifyResponse: p.modifyResponse,
		ErrorHandler:   p.handleProxyError,
	}

	p.srv = &http.Server{
		Handler:           p,
		ReadHeaderTimeout: 15 * time.Second,
		// 远程桌面的 WebSocket 是长连接，不能设置整体读写超时。
		IdleTimeout: 120 * time.Second,
	}

	go func() {
		if err := p.srv.Serve(p.ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("套壳代理退出：%v", err)
		}
	}()

	// 启动时并发检测所有已配置地址，自动切到能连通且延迟最低的一个。
	p.autoSelect()

	return p, nil
}

func parseTarget(raw string) (*url.URL, error) {
	normalized, err := normalizeURL(raw)
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(normalized)
	if err != nil {
		return nil, err
	}
	return parsed, nil
}

func (p *proxyServer) baseURL() string {
	return "http://127.0.0.1:" + strconv.Itoa(p.port) + "/"
}

func (p *proxyServer) setupURL() string {
	return p.baseURL() + "__shell/setup"
}

func (p *proxyServer) serversURL() string {
	return p.baseURL() + "__shell/servers"
}

func (p *proxyServer) currentTarget() *url.URL {
	return p.target.Load()
}

func (p *proxyServer) currentTargetURL() string {
	if target := p.currentTarget(); target != nil {
		return target.String()
	}
	return ""
}

func (p *proxyServer) serverList() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return append([]string{}, p.servers...)
}

func (p *proxyServer) currentServer() string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.current
}

// applyConfig 保存新的服务器列表与当前地址，并立即切换代理目标。
func (p *proxyServer) applyConfig(servers []string, current string) (config, bool, error) {
	normalized := normalizeConfig(config{Servers: servers, Current: current})

	p.mu.Lock()
	changed := p.current != normalized.Current
	p.servers = normalized.Servers
	p.current = normalized.Current
	var target *url.URL
	if normalized.Current != "" {
		target, _ = url.Parse(normalized.Current)
	}
	p.target.Store(target)
	p.mu.Unlock()

	if err := writeConfig(normalized); err != nil {
		return normalized, changed, err
	}
	return normalized, changed, nil
}

// switchServer 切换到列表里的某个地址。
func (p *proxyServer) switchServer(raw string) (string, bool, error) {
	normalized, err := normalizeURL(raw)
	if err != nil {
		return "", false, err
	}

	p.mu.Lock()
	if !containsString(p.servers, normalized) {
		p.mu.Unlock()
		return "", false, errors.New("该地址不在服务器列表中")
	}
	changed := p.current != normalized
	p.current = normalized
	target, _ := url.Parse(normalized)
	p.target.Store(target)
	servers := append([]string{}, p.servers...)
	p.mu.Unlock()

	if err := writeConfig(config{Servers: servers, Current: normalized}); err != nil {
		return normalized, changed, err
	}
	return normalized, changed, nil
}

// autoSelect 并发探测所有服务器，自动选择能连通且延迟最低的一个。
func (p *proxyServer) autoSelect() {
	servers := p.serverList()
	if len(servers) == 0 {
		return
	}
	snapshot := p.probeAndStore(servers)
	best := chooseFastest(snapshot.Results)
	if best == "" {
		// 全部不通时清空代理目标，窗口会打开服务器列表并提示重新配置。
		p.target.Store(nil)
		return
	}
	p.mu.Lock()
	if p.current != best {
		p.pendingCookieClear.Store(true)
	}
	p.current = best
	target, _ := url.Parse(best)
	p.target.Store(target)
	p.mu.Unlock()

	_ = writeConfig(config{Servers: servers, Current: best})
}

func chooseFastest(results []probeResult) string {
	best := ""
	bestMS := int64(0)
	for _, result := range results {
		if !result.Reachable {
			continue
		}
		if best == "" || result.LatencyMS < bestMS {
			best = result.URL
			bestMS = result.LatencyMS
		}
	}
	return best
}

func (p *proxyServer) probeAll(servers []string) []probeResult {
	results := make([]probeResult, len(servers))
	var wg sync.WaitGroup
	for i, raw := range servers {
		wg.Add(1)
		go func(index int, address string) {
			defer wg.Done()
			results[index] = p.probeOne(address)
		}(i, raw)
	}
	wg.Wait()
	return results
}

func (p *proxyServer) probeOne(raw string) probeResult {
	result := probeResult{URL: raw}
	target, err := parseTarget(raw)
	if err != nil {
		result.Error = "地址格式不正确"
		return result
	}
	result.URL = target.String()

	ctx, cancel := context.WithTimeout(context.Background(), probeTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		result.Error = "地址格式不正确"
		return result
	}
	request.Header.Set("User-Agent", "HyperV-Console-Shell/"+version)
	request.Header.Set("Accept", "text/html")

	start := time.Now()
	response, err := p.probeClient.Do(request)
	elapsed := time.Since(start)
	if err != nil {
		result.Error = describeProbeError(err)
		return result
	}
	_ = response.Body.Close()

	result.Reachable = true
	result.LatencyMS = elapsed.Milliseconds()
	if result.LatencyMS < 1 {
		result.LatencyMS = 1
	}
	return result
}

func describeProbeError(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "连接超时"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "连接超时"
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return "域名解析失败"
	}
	message := err.Error()
	switch {
	case strings.Contains(message, "connection refused"):
		return "连接被拒绝"
	case strings.Contains(message, "no such host"):
		return "域名解析失败"
	case strings.Contains(message, "network is unreachable"):
		return "网络不可达"
	case strings.Contains(message, "certificate"):
		return "证书校验失败"
	}
	return "无法连接"
}

func (p *proxyServer) probeAndStore(servers []string) *probeSnapshot {
	results := p.probeAll(servers)
	snapshot := &probeSnapshot{
		Servers:   append([]string{}, servers...),
		Results:   results,
		CheckedAt: time.Now(),
	}
	p.lastProbe.Store(snapshot)
	return snapshot
}

func (p *proxyServer) close() {
	_ = p.srv.Close()
}

// ServeHTTP 先处理套壳自己的管理页，其余请求全部交给反向代理。
func (p *proxyServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/__shell/") {
		p.handleShell(w, r)
		return
	}

	hasServers := len(p.serverList()) > 0
	if !hasServers {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			http.Redirect(w, r, "/__shell/setup", http.StatusFound)
			return
		}
		http.Error(w, "尚未配置网页控制台地址", http.StatusServiceUnavailable)
		return
	}

	if p.currentTarget() == nil {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			http.Redirect(w, r, "/__shell/setup?unreachable=1", http.StatusFound)
			return
		}
		http.Error(w, "当前服务器地址无法连接", http.StatusServiceUnavailable)
		return
	}

	p.proxy.ServeHTTP(w, r)
}

func (p *proxyServer) handleShell(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.URL.Path {
	case "/__shell/setup", "/__shell/servers":
		p.serveEmbedded(w, "setup.html", "text/html; charset=utf-8")
	case "/__shell/setup.js":
		p.serveEmbedded(w, "setup.js", "text/javascript; charset=utf-8")
	case "/__shell/config":
		p.handleConfig(w, r)
	case "/__shell/probe":
		p.handleProbe(w, r)
	case "/__shell/switch":
		p.handleSwitch(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (p *proxyServer) serveEmbedded(w http.ResponseWriter, name, contentType string) {
	data, err := setupAssets.ReadFile(name)
	if err != nil {
		http.Error(w, "套壳资源缺失", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(data)
}

func (p *proxyServer) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"servers": p.serverList(),
			"current": p.currentServer(),
			"version": version,
		})
	case http.MethodPost:
		var body struct {
			Servers []string `json:"servers"`
			Current string   `json:"current"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求内容不是有效的 JSON"})
			return
		}
		normalized, changed, err := p.applyConfig(body.Servers, body.Current)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "保存配置失败：" + err.Error()})
			return
		}
		if changed {
			clearSessionCookies(w)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      true,
			"servers": normalized.Servers,
			"current": normalized.Current,
		})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "不支持的请求方法", http.StatusMethodNotAllowed)
	}
}

func (p *proxyServer) handleProbe(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		servers := p.serverList()
		snapshot := p.lastProbe.Load()
		if snapshot == nil || !slices.Equal(snapshot.Servers, servers) || time.Since(snapshot.CheckedAt) > probeCacheTTL {
			snapshot = p.probeAndStore(servers)
		}
		writeJSON(w, http.StatusOK, snapshot)
	case http.MethodPost:
		var body struct {
			Servers []string `json:"servers"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求内容不是有效的 JSON"})
			return
		}
		servers := normalizeServerList(body.Servers)
		if len(servers) == 0 {
			servers = p.serverList()
		}
		writeJSON(w, http.StatusOK, p.probeAndStore(servers))
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "不支持的请求方法", http.StatusMethodNotAllowed)
	}
}

func (p *proxyServer) handleSwitch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "不支持的请求方法", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		URL string `json:"url"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求内容不是有效的 JSON"})
		return
	}
	normalized, changed, err := p.switchServer(body.URL)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	if changed {
		clearSessionCookies(w)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "url": normalized})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func clearSessionCookies(w http.ResponseWriter) {
	for _, cookie := range expiredSessionCookies() {
		http.SetCookie(w, cookie)
	}
}

// expiredSessionCookies 返回让两个登录 Cookie 立即过期的 Set-Cookie。
func expiredSessionCookies() []*http.Cookie {
	expired := time.Unix(1, 0).UTC()
	return []*http.Cookie{
		{
			Name:     "hvvm_session",
			Value:    "",
			Path:     "/",
			HttpOnly: true,
			Expires:  expired,
			MaxAge:   -1,
		},
		{
			Name:     "hvvm_refresh",
			Value:    "",
			Path:     "/api/v1/auth",
			HttpOnly: true,
			Expires:  expired,
			MaxAge:   -1,
		},
	}
}

func (p *proxyServer) director(req *http.Request) {
	target := p.currentTarget()
	if target == nil {
		return
	}
	req.URL.Scheme = target.Scheme
	req.URL.Host = target.Host
	req.URL.Path = joinURLPath(target.Path, req.URL.Path)
	// 让 net/http 重新计算转义，避免把上游的 RawPath 原样带过去。
	req.URL.RawPath = ""
	req.Host = target.Host
	if clientIP, _, err := net.SplitHostPort(req.RemoteAddr); err == nil {
		if prior := req.Header.Get("X-Forwarded-For"); prior != "" {
			clientIP = prior + ", " + clientIP
		}
		req.Header.Set("X-Forwarded-For", clientIP)
	}
}

func joinURLPath(base, path string) string {
	if base == "" || base == "/" {
		return path
	}
	if path == "" {
		return base
	}
	baseSlash := strings.HasSuffix(base, "/")
	pathSlash := strings.HasPrefix(path, "/")
	switch {
	case baseSlash && pathSlash:
		return base + path[1:]
	case !baseSlash && !pathSlash:
		return base + "/" + path
	}
	return base + path
}

// modifyResponse 把远程服务器的响应改造成 127.0.0.1 上可用的形式：
//   - Secure Cookie 降级到 HTTP，否则浏览器不会保存登录会话；
//   - 同站重定向改写成相对地址，避免跳回远程域名直连；
//   - 去掉 HSTS/Alt-Svc，防止浏览器强制把本机代理升级成 HTTPS。
func (p *proxyServer) modifyResponse(resp *http.Response) error {
	target := p.currentTarget()

	// 启动时自动切换了服务器：在第一个页面响应里清掉旧服务器的登录 Cookie。
	if p.pendingCookieClear.Swap(false) {
		for _, cookie := range expiredSessionCookies() {
			resp.Header.Add("Set-Cookie", cookie.String())
		}
	}

	if values := resp.Header.Values("Set-Cookie"); len(values) > 0 {
		resp.Header.Del("Set-Cookie")
		for _, raw := range values {
			cookie, err := http.ParseSetCookie(raw)
			if err != nil {
				resp.Header.Add("Set-Cookie", raw)
				continue
			}
			cookie.Secure = false
			cookie.Domain = ""
			if cookie.SameSite == http.SameSiteNoneMode {
				cookie.SameSite = http.SameSiteLaxMode
			}
			resp.Header.Add("Set-Cookie", cookie.String())
		}
	}

	resp.Header.Del("Strict-Transport-Security")
	resp.Header.Del("Alt-Svc")

	if target != nil {
		if location := resp.Header.Get("Location"); location != "" {
			if parsed, err := url.Parse(location); err == nil && parsed.IsAbs() && strings.EqualFold(parsed.Host, target.Host) {
				resp.Header.Set("Location", parsed.RequestURI())
			}
		}
	}

	return nil
}

func (p *proxyServer) handleProxyError(w http.ResponseWriter, r *http.Request, err error) {
	log.Printf("代理请求失败 %s %s: %v", r.Method, r.URL.Path, err)
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		http.Error(w, "无法连接远程服务器", http.StatusBadGateway)
		return
	}

	target := p.currentTargetURL()
	if target == "" {
		target = "（未配置）"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusBadGateway)
	_, _ = fmt.Fprintf(w, errorPage, html.EscapeString(target), html.EscapeString(err.Error()))
}

const errorPage = `<!doctype html>
<html lang="zh-CN">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>无法连接控制台</title>
<style>
  :root { color-scheme: dark; }
  body {
    margin: 0; min-height: 100vh; display: flex; align-items: center; justify-content: center;
    background: #0e1014; color: #e8edf5; padding: 24px;
    font: 14px/1.7 "Segoe UI", "PingFang SC", "Microsoft YaHei", sans-serif;
  }
  .card { max-width: 560px; width: 100%%; background: #171b22; border: 1px solid #2a313c; border-radius: 12px; padding: 26px; }
  h1 { margin: 0 0 10px; font-size: 19px; }
  p { margin: 0 0 10px; color: #a8b2c3; }
  code { color: #9fbbf0; word-break: break-all; }
  .detail { margin-top: 14px; padding: 10px 12px; border-radius: 8px; background: #12161d; border: 1px solid #242b36; color: #8b95a5; font-size: 12px; }
  .actions { display: flex; gap: 10px; margin-top: 20px; }
  a, button { height: 34px; padding: 0 16px; border-radius: 8px; border: 1px solid #2a313c; background: transparent; color: #e8edf5; font-size: 13px; cursor: pointer; text-decoration: none; display: inline-flex; align-items: center; }
  a.primary { border-color: #4f8cff; background: #4f8cff; color: #fff; font-weight: 600; }
</style>
</head>
<body>
  <div class="card">
    <h1>无法连接网页控制台</h1>
    <p>套壳已经启动，但连接下面这个地址失败：</p>
    <p><code>%s</code></p>
    <p>请确认服务端已启动、地址和端口填写正确，或者切换到其他服务器后再试。</p>
    <div class="detail">%s</div>
    <div class="actions">
      <a class="primary" href="/">重试</a>
      <a href="/__shell/setup">切换服务器</a>
    </div>
  </div>
</body>
</html>`
