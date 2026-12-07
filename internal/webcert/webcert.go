// Package webcert 为网页控制台提供 HTTPS 证书：手动证书和 Let's Encrypt
// 自动签发/续期（ACME HTTP-01）。
//
// 自动申请要求域名解析到本机，并且公网能访问本机的 80 端口。应用只负责
// 申请和保存证书，不修改防火墙、路由器或 DNS。
package webcert

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/acme"
	"golang.org/x/crypto/acme/autocert"
)

// DefaultChallengeAddr 是 ACME HTTP-01 验证的默认监听地址。
const DefaultChallengeAddr = ":80"

// Config 描述一次证书申请所需的参数。
type Config struct {
	// Domains 是证书覆盖的域名，自动申请目前只支持单个域名。
	Domains []string
	Email   string
	// DirectoryURL 为空时使用 Let's Encrypt 生产环境；
	// 测试可填 https://acme-staging-v02.api.letsencrypt.org/directory。
	DirectoryURL string
	// CacheDir 保存 ACME 账户、证书和私钥，必须由调用方指定。
	CacheDir string
	// ChallengeAddr 是 HTTP-01 验证的监听地址，默认 :80。
	ChallengeAddr string
}

// NormalizeDomain 接受用户输入的域名，去掉协议、端口和路径。
// 自动申请只能用于公网域名，不接受 IP 和 localhost。
func NormalizeDomain(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("请填写证书域名")
	}
	if strings.Contains(raw, "://") {
		parsed, err := url.Parse(raw)
		if err != nil {
			return "", fmt.Errorf("域名格式不正确: %w", err)
		}
		raw = parsed.Host
	}
	host := strings.ToLower(strings.TrimSuffix(raw, "."))
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	if strings.ContainsAny(host, "/\\ ") || host == "" {
		return "", errors.New("域名格式不正确，只填主机名即可，例如 example.com")
	}
	if net.ParseIP(host) != nil {
		return "", errors.New("自动申请不支持 IP 地址，请使用已解析到本机的域名；没有域名可以改用手动证书")
	}
	if !strings.Contains(host, ".") || host == "localhost" {
		return "", errors.New("自动申请需要公网域名，localhost 或内网主机名无法签发证书")
	}
	return host, nil
}

// NewManager 创建 autocert 管理器。证书和账户密钥都保存在 CacheDir。
func NewManager(cfg Config) (*autocert.Manager, error) {
	cfg.DirectoryURL = strings.TrimSpace(cfg.DirectoryURL)
	cfg.Email = strings.TrimSpace(cfg.Email)
	cfg.CacheDir = strings.TrimSpace(cfg.CacheDir)
	if cfg.CacheDir == "" {
		return nil, errors.New("证书缓存目录未配置")
	}
	if err := os.MkdirAll(cfg.CacheDir, 0o700); err != nil {
		return nil, fmt.Errorf("无法创建证书缓存目录: %w", err)
	}

	domains := make([]string, 0, len(cfg.Domains))
	for _, domain := range cfg.Domains {
		normalized, err := NormalizeDomain(domain)
		if err != nil {
			return nil, err
		}
		domains = append(domains, normalized)
	}
	if len(domains) == 0 {
		return nil, errors.New("请填写证书域名")
	}

	manager := &autocert.Manager{
		Prompt:     autocert.AcceptTOS,
		Cache:      autocert.DirCache(cfg.CacheDir),
		Email:      cfg.Email,
		HostPolicy: autocert.HostWhitelist(domains...),
	}
	if cfg.DirectoryURL != "" {
		manager.Client = &acme.Client{DirectoryURL: cfg.DirectoryURL}
	}
	return manager, nil
}

// TLSConfig 返回使用 autocert 的 TLS 配置，包含 TLS-ALPN-01 支持。
func TLSConfig(manager *autocert.Manager) *tls.Config {
	return &tls.Config{
		GetCertificate: manager.GetCertificate,
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"h2", "http/1.1", acme.ALPNProto},
	}
}

// ChallengeServer 是临时或长期运行的 HTTP-01 验证服务。
type ChallengeServer struct {
	server   *http.Server
	listener net.Listener
}

// StartChallenge 在 addr（默认 :80）上提供 ACME HTTP-01 验证。
// 公网访问不到 80 端口时，申请会在超时后失败，调用方应给出可读提示。
func StartChallenge(manager *autocert.Manager, addr string) (*ChallengeServer, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" {
		addr = DefaultChallengeAddr
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("无法监听 %s（HTTP 证书验证端口）: %w", addr, err)
	}
	server := &http.Server{
		Handler:           manager.HTTPHandler(nil),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = server.Serve(listener)
	}()
	return &ChallengeServer{server: server, listener: listener}, nil
}

// Addr 返回实际监听地址。
func (s *ChallengeServer) Addr() string {
	if s == nil || s.listener == nil {
		return ""
	}
	return s.listener.Addr().String()
}

// Close 停止验证服务。
func (s *ChallengeServer) Close() error {
	if s == nil || s.server == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	return s.server.Shutdown(ctx)
}

// Info 是返回给前端的证书摘要，不包含私钥。
type Info struct {
	Domain   string `json:"domain"`
	NotAfter string `json:"notAfter"`
	Issuer   string `json:"issuer"`
}

// Obtain 申请或读取已有证书。首次申请会触发完整的 ACME 流程。
func Obtain(ctx context.Context, manager *autocert.Manager, domain string) (*tls.Certificate, error) {
	if manager == nil {
		return nil, errors.New("证书管理器未初始化")
	}
	host, err := NormalizeDomain(domain)
	if err != nil {
		return nil, err
	}
	if ctx == nil {
		ctx = context.Background()
	}

	type result struct {
		cert *tls.Certificate
		err  error
	}
	done := make(chan result, 1)
	go func() {
		cert, err := manager.GetCertificate(&tls.ClientHelloInfo{ServerName: host})
		done <- result{cert: cert, err: err}
	}()

	select {
	case <-ctx.Done():
		return nil, fmt.Errorf("申请证书超时：%w", ctx.Err())
	case outcome := <-done:
		if outcome.err != nil {
			return nil, fmt.Errorf("申请证书失败: %w", outcome.err)
		}
		return outcome.cert, nil
	}
}

// Describe 解析证书链的叶子证书，返回有效期与签发者。
func Describe(cert *tls.Certificate, domain string) (Info, error) {
	if cert == nil || len(cert.Certificate) == 0 {
		return Info{}, errors.New("证书内容为空")
	}
	leaf := cert.Leaf
	if leaf == nil {
		parsed, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			return Info{}, fmt.Errorf("解析证书失败: %w", err)
		}
		leaf = parsed
	}
	name := strings.TrimSpace(domain)
	if name == "" && len(leaf.DNSNames) > 0 {
		name = leaf.DNSNames[0]
	}
	if name == "" {
		name = leaf.Subject.CommonName
	}
	issuer := leaf.Issuer.CommonName
	if issuer == "" && len(leaf.Issuer.Organization) > 0 {
		issuer = leaf.Issuer.Organization[0]
	}
	return Info{
		Domain:   name,
		NotAfter: leaf.NotAfter.Format(time.RFC3339),
		Issuer:   issuer,
	}, nil
}

// LoadManual 读取用户提供的证书文件和私钥文件。
func LoadManual(certFile, keyFile string) (*tls.Certificate, error) {
	certFile = strings.TrimSpace(certFile)
	keyFile = strings.TrimSpace(keyFile)
	if certFile == "" || keyFile == "" {
		return nil, errors.New("请填写证书文件和私钥文件路径")
	}
	cert, err := tls.LoadX509KeyPair(certFile, keyFile)
	if err != nil {
		return nil, fmt.Errorf("证书或私钥无法读取: %w", err)
	}
	if len(cert.Certificate) == 0 {
		return nil, errors.New("证书文件里没有证书")
	}
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return nil, fmt.Errorf("证书格式不正确: %w", err)
	}
	cert.Leaf = leaf
	return &cert, nil
}

// FindCachedCertificate 在 autocert 缓存目录里查找已覆盖该域名的证书。
// 自动申请完成后由这里读取，服务端只会在确实有可用证书时才切到 HTTPS，
// 避免证书还没签发就把网页控制台变成无法访问的地址。
func FindCachedCertificate(cacheDir, domain string) (*tls.Certificate, error) {
	cacheDir = strings.TrimSpace(cacheDir)
	if cacheDir == "" {
		return nil, errors.New("证书缓存目录未配置")
	}
	host, err := NormalizeDomain(domain)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(cacheDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, errors.New("还没有申请过证书")
		}
		return nil, fmt.Errorf("读取证书缓存失败: %w", err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(cacheDir, entry.Name()))
		if err != nil {
			continue
		}
		if !bytes.Contains(data, []byte("BEGIN CERTIFICATE")) || !bytes.Contains(data, []byte("PRIVATE KEY")) {
			continue
		}
		cert, err := tls.X509KeyPair(data, data)
		if err != nil {
			continue
		}
		leaf, err := x509.ParseCertificate(cert.Certificate[0])
		if err != nil {
			continue
		}
		if leaf.VerifyHostname(host) != nil {
			continue
		}
		cert.Leaf = leaf
		return &cert, nil
	}
	return nil, fmt.Errorf("证书缓存里没有适用于 %s 的证书", host)
}
