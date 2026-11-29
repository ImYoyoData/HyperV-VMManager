package main

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/json"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// apiServer 暴露一套简单、固定的检测接口，供桌面客户端使用：
//
//	GET /healthz                    无需密钥，仅检测端口是否开放
//	GET /api/v1/info                服务端版本、允许端口范围
//	GET /api/v1/ports/check?port=N  检查远程端口是否可用
//	GET /api/v1/ports/random        在允许范围随机分配一个可用端口
type apiServer struct {
	cfg       Config
	allowFrom int
	allowTo   int
	startedAt time.Time
}

func newAPIServer(cfg Config, from, to int) *apiServer {
	return &apiServer{cfg: cfg, allowFrom: from, allowTo: to, startedAt: time.Now()}
}

func (a *apiServer) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "name": displayName})
	})
	mux.HandleFunc("/api/v1/info", a.withAuth(a.handleInfo))
	mux.HandleFunc("/api/v1/ports/check", a.withAuth(a.handleCheck))
	mux.HandleFunc("/api/v1/ports/random", a.withAuth(a.handleRandom))
	return mux
}

func (a *apiServer) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimSpace(r.Header.Get("X-Tunnel-Token"))
		if token == "" {
			auth := r.Header.Get("Authorization")
			if strings.HasPrefix(auth, "Bearer ") {
				token = strings.TrimSpace(strings.TrimPrefix(auth, "Bearer "))
			}
		}
		if subtle.ConstantTimeCompare([]byte(token), []byte(a.cfg.Token)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "密钥不正确"})
			return
		}
		next(w, r)
	}
}

func (a *apiServer) handleInfo(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"name":          displayName,
		"version":       version,
		"bindPort":      a.cfg.BindPort,
		"apiPort":       a.cfg.APIPort,
		"allowStart":    a.allowFrom,
		"allowEnd":      a.allowTo,
		"uptimeSeconds": int64(time.Since(a.startedAt).Seconds()),
	})
}

func (a *apiServer) handleCheck(w http.ResponseWriter, r *http.Request) {
	port, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("port")))
	if err != nil || port < 1 || port > 65535 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "port 必须是 1 到 65535 之间的整数"})
		return
	}
	available := isPortFree(a.cfg.BindAddr, port)
	message := ""
	if !available {
		message = "端口已被占用或已被其他穿透占用"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"port":      port,
		"available": available,
		"message":   message,
	})
}

func (a *apiServer) handleRandom(w http.ResponseWriter, _ *http.Request) {
	total := a.allowTo - a.allowFrom + 1
	offset := randomInt(total)
	for i := 0; i < total; i++ {
		port := a.allowFrom + (offset+i)%total
		if port == a.cfg.BindPort || port == a.cfg.APIPort {
			continue
		}
		if isPortFree(a.cfg.BindAddr, port) {
			writeJSON(w, http.StatusOK, map[string]any{"port": port, "available": true})
			return
		}
	}
	writeJSON(w, http.StatusConflict, map[string]any{
		"error":     "允许范围内已经没有可用端口",
		"available": false,
	})
}

// ipv6Available 记录本机是否支持 IPv6。部分服务器关闭了 IPv6，
// 这时只检查 IPv4，避免把“无法绑定 IPv6”误判成端口被占用。
var ipv6Available = func() bool {
	listener, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		return false
	}
	_ = listener.Close()
	return true
}()

// isPortFree 同时检查 IPv4 与 IPv6 通配地址。
// Windows 上 Go 的 ":port" 可能退化成 IPv6-only，从而漏掉只监听
// 0.0.0.0:port 的服务（例如另一个 frpc 的 IPv4 代理）。
func isPortFree(bindAddr string, port int) bool {
	bindAddr = strings.TrimSpace(bindAddr)
	if bindAddr == "" || bindAddr == "0.0.0.0" || bindAddr == "::" {
		if !portFreeOn("tcp4", "0.0.0.0", port) {
			return false
		}
		if ipv6Available && !portFreeOn("tcp6", "::", port) {
			return false
		}
		return true
	}
	ip := net.ParseIP(bindAddr)
	if ip == nil {
		return portFreeOn("tcp", bindAddr, port)
	}
	if ip.To4() != nil {
		return portFreeOn("tcp4", bindAddr, port)
	}
	return portFreeOn("tcp6", bindAddr, port)
}

func portFreeOn(network, host string, port int) bool {
	listener, err := net.Listen(network, net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return false
	}
	_ = listener.Close()
	return true
}

func randomInt(max int) int {
	if max <= 1 {
		return 0
	}
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return int(time.Now().UnixNano() % int64(max))
	}
	return int(binary.BigEndian.Uint64(buf[:]) % uint64(max))
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("写入响应失败: %v", err)
	}
}
