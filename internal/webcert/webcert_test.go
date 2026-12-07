package webcert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func testCertificate(t *testing.T) (tls.Certificate, []byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("生成密钥失败: %v", err)
	}
	template := x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "vmm.example.com"},
		DNSNames:     []string{"vmm.example.com"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, &template, &template, &key.PublicKey, key)
	if err != nil {
		t.Fatalf("生成证书失败: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatalf("编码私钥失败: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatalf("加载证书失败: %v", err)
	}
	return cert, certPEM, keyPEM
}

func TestNormalizeDomain(t *testing.T) {
	cases := []struct {
		input string
		want  string
		ok    bool
	}{
		{"vmm.example.com", "vmm.example.com", true},
		{"https://VMM.Example.com:8443/", "vmm.example.com", true},
		{"example.com.", "example.com", true},
		{"192.168.0.15", "", false},
		{"localhost", "", false},
		{"not a domain", "", false},
		{"", "", false},
	}
	for _, testCase := range cases {
		got, err := NormalizeDomain(testCase.input)
		if testCase.ok {
			if err != nil || got != testCase.want {
				t.Fatalf("NormalizeDomain(%q) = %q, %v；期望 %q", testCase.input, got, err, testCase.want)
			}
		} else if err == nil {
			t.Fatalf("NormalizeDomain(%q) 应该失败，实际返回 %q", testCase.input, got)
		}
	}
}

func TestLoadManualCertificate(t *testing.T) {
	_, certPEM, keyPEM := testCertificate(t)
	dir := t.TempDir()
	certFile := filepath.Join(dir, "cert.pem")
	keyFile := filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certFile, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, keyPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadManual(certFile, keyFile)
	if err != nil {
		t.Fatalf("LoadManual 失败: %v", err)
	}
	if loaded.Leaf == nil || loaded.Leaf.Subject.CommonName != "vmm.example.com" {
		t.Fatal("证书叶子解析不正确")
	}
	if _, err := LoadManual(certFile, filepath.Join(dir, "missing.pem")); err == nil {
		t.Fatal("私钥文件不存在时应返回错误")
	}
}

func TestFindCachedCertificate(t *testing.T) {
	_, certPEM, keyPEM := testCertificate(t)
	combined := append(append([]byte(nil), certPEM...), keyPEM...)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "vmm.example.com"), combined, 0o600); err != nil {
		t.Fatal(err)
	}
	cert, err := FindCachedCertificate(dir, "vmm.example.com")
	if err != nil {
		t.Fatalf("FindCachedCertificate 失败: %v", err)
	}
	if cert.Leaf == nil || cert.Leaf.Subject.CommonName != "vmm.example.com" {
		t.Fatal("解析出的证书不正确")
	}
	if _, err := FindCachedCertificate(dir, "other.example.com"); err == nil {
		t.Fatal("域名不匹配时不应返回证书")
	}
	if _, err := FindCachedCertificate(t.TempDir(), "vmm.example.com"); err == nil {
		t.Fatal("空缓存目录应返回错误")
	}
}
