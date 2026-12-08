// 控制台套壳的本机反向代理。
//
// 套壳不直接让内嵌浏览器访问远程网页控制台：自签名证书在 WebView2 / WKWebView
// 里无法跳过，HTTPS 页面里的 WebSocket 也很容易受混合内容限制。这里在
// 127.0.0.1 上启动一个只监听本机的 HTTP 反向代理，由 Go 完成到远程服务器的
// TLS 连接（接受自签名证书），浏览器只访问 http://127.0.0.1:<端口>。
// 这样 Windows 和 macOS 都能使用，套壳也不需要关闭浏览器的安全策略。
package main

import (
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
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

//go:embed setup.html setup.js
var setupAssets embed.FS

const (
	// 固定端口让 WebView 的 Cookie（登录会话）在套壳重启后仍然有效。
	preferredPort = 17891
	assumedPorts  = 5
)

type proxyServer struct {
	srv    *http.Server
	ln     net.Listener
	port   int
	target atomic.Pointer[url.URL]
	proxy  *httputil.ReverseProxy
}

// newProxyServer 启动本机反向代理。initialURL 为空时先展示设置页。
func newProxyServer(initialURL string) (*proxyServer, error) {
	return newProxyServerOnPort(initialURL, preferredPort)
}

// newProxyServerOnPort 允许测试指定端口；startPort 为 0 时由系统分配。
func newProxyServerOnPort(initialURL string, startPort int) (*proxyServer, error) {
	p := &proxyServer{}

	if target, err := parseTarget(initialURL); err == nil && target != nil {
		p.target.Store(target)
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

func (p *proxyServer) currentTarget() *url.URL {
	return p.target.Load()
}

func (p *proxyServer) currentTargetURL() string {
	if target := p.currentTarget(); target != nil {
		return target.String()
	}
	return ""
}

// setTarget 切换代理目标；地址非法时保持原目标不变。
func (p *proxyServer) setTarget(raw string) (string, error) {
	target, err := parseTarget(raw)
	if err != nil {
		return "", err
	}
	p.target.Store(target)
	return target.String(), nil
}

func (p *proxyServer) close() {
	_ = p.srv.Close()
}

// ServeHTTP 先处理套壳自己的设置页，其余请求全部交给反向代理。
func (p *proxyServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/__shell/") {
		p.handleShell(w, r)
		return
	}

	target := p.currentTarget()
	if target == nil {
		if r.Method == http.MethodGet || r.Method == http.MethodHead {
			http.Redirect(w, r, "/__shell/setup", http.StatusFound)
			return
		}
		http.Error(w, "尚未配置网页控制台地址", http.StatusServiceUnavailable)
		return
	}

	p.proxy.ServeHTTP(w, r)
}

func (p *proxyServer) handleShell(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.URL.Path {
	case "/__shell/setup":
		p.serveEmbedded(w, "setup.html", "text/html; charset=utf-8")
	case "/__shell/setup.js":
		p.serveEmbedded(w, "setup.js", "text/javascript; charset=utf-8")
	case "/__shell/config":
		p.handleConfig(w, r)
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
		writeJSON(w, http.StatusOK, map[string]string{
			"url":     p.currentTargetURL(),
			"version": version,
		})
	case http.MethodPost:
		var body struct {
			URL string `json:"url"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "请求内容不是有效的 JSON"})
			return
		}
		normalized, err := p.setTarget(body.URL)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		if err := writeConfig(config{URL: normalized}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "error": "保存配置失败：" + err.Error()})
			return
		}
		// 换了服务器就清掉旧服务器的登录 Cookie，避免把旧凭据带给新服务器。
		clearSessionCookies(w)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "url": normalized})
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "不支持的请求方法", http.StatusMethodNotAllowed)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func clearSessionCookies(w http.ResponseWriter) {
	expired := time.Unix(1, 0).UTC()
	http.SetCookie(w, &http.Cookie{
		Name:     "hvvm_session",
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Expires:  expired,
		MaxAge:   -1,
	})
	http.SetCookie(w, &http.Cookie{
		Name:     "hvvm_refresh",
		Value:    "",
		Path:     "/api/v1/auth",
		HttpOnly: true,
		Expires:  expired,
		MaxAge:   -1,
	})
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
    <p>请确认服务端已启动、地址和端口填写正确，并且当前网络能访问该服务器。</p>
    <div class="detail">%s</div>
    <div class="actions">
      <a class="primary" href="/">重试</a>
      <a href="/__shell/setup">更改服务器地址</a>
    </div>
  </div>
</body>
</html>`
