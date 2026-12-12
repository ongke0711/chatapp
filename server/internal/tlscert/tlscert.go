// Package tlscert tạo và đọc chứng chỉ TLS tự ký cho chat-server, để máy chủ
// chạy HTTPS ngay khi cài mà không cần CA hay tên miền.
package tlscert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"chatapp/shared/certfp"
)

const (
	CertFile = "server.crt"
	KeyFile  = "server.key"
	// Validity: chứng chỉ tự ký dùng lâu dài; client ghim theo khoá công khai
	// nên đổi hạn không làm client phải xác nhận lại nếu khoá giữ nguyên.
	Validity = 20 * 365 * 24 * time.Hour
)

// Paths trả về đường dẫn chứng chỉ và khoá trong thư mục dir.
func Paths(dir string) (cert, key string) {
	return filepath.Join(dir, CertFile), filepath.Join(dir, KeyFile)
}

// Ensure tạo chứng chỉ tự ký trong dir nếu chưa có. created=true khi vừa tạo mới.
func Ensure(dir string) (certPath, keyPath string, created bool, err error) {
	certPath, keyPath = Paths(dir)
	_, errC := os.Stat(certPath)
	_, errK := os.Stat(keyPath)
	if errC == nil && errK == nil {
		return certPath, keyPath, false, nil
	}
	if !errors.Is(errC, fs.ErrNotExist) && errC != nil {
		return "", "", false, errC
	}
	if err := Generate(dir); err != nil {
		return "", "", false, err
	}
	return certPath, keyPath, true, nil
}

// Generate tạo (hoặc ghi đè) cặp chứng chỉ/khoá tự ký mới trong dir. Chứng chỉ
// ghi tên máy và mọi địa chỉ IP hiện có của máy, cùng localhost.
func Generate(dir string) error {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		return err
	}
	host, _ := os.Hostname()
	dns, ips := sans(host)
	cn := "chat-server"
	if host != "" {
		cn = host
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: cn, Organization: []string{"Chat noi bo"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(Validity),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		DNSNames:              dns,
		IPAddresses:           ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	certPath, keyPath := Paths(dir)
	if err := writeAtomic(keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return err
	}
	return writeAtomic(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}

func sans(host string) (dns []string, ips []net.IP) {
	dns = []string{"localhost"}
	if host != "" {
		dns = append(dns, host)
		if !strings.Contains(host, ".") {
			dns = append(dns, host+".local")
		}
	}
	ips = []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.IsLoopback() || ipn.IP.IsLinkLocalUnicast() {
			continue
		}
		ips = append(ips, ipn.IP)
	}
	return dns, ips
}

func writeAtomic(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Load đọc chứng chỉ đầu tiên trong file PEM.
func Load(certPath string) (*x509.Certificate, error) {
	b, err := os.ReadFile(certPath)
	if err != nil {
		return nil, err
	}
	for {
		var blk *pem.Block
		blk, b = pem.Decode(b)
		if blk == nil {
			return nil, fmt.Errorf("%s: không có chứng chỉ PEM", certPath)
		}
		if blk.Type == "CERTIFICATE" {
			return x509.ParseCertificate(blk.Bytes)
		}
	}
}

// Fingerprint là mã xác nhận của chứng chỉ (xem certfp.Of).
func Fingerprint(c *x509.Certificate) string { return certfp.Of(c) }
