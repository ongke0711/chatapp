package net

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	stdnet "net"
	"os"
	"strings"
	"time"

	"chatapp/shared/certfp"
)

// TrustOptions quyết định client tin chứng chỉ HTTPS nào của máy chủ.
//
// Chứng chỉ được chấp nhận khi hợp lệ theo CA hệ thống / CAFile (như trình duyệt),
// hoặc khi khoá công khai trùng mã đã ghim (Pin) — trường hợp máy chủ dùng chứng
// chỉ tự ký do chat-server tạo, người dùng xác nhận mã này một lần lúc lưu địa chỉ.
type TrustOptions struct {
	CAFile string // CA nội bộ dạng PEM (tuỳ chọn)
	Pin    string // mã xác nhận đã tin cho máy chủ này (Fingerprint), "" = chưa có
}

// CertError: máy chủ dùng chứng chỉ chưa được tin (chưa xác nhận, hoặc đã đổi
// khác mã đã ghim).
type CertError struct {
	Host        string
	Fingerprint string
	Changed     bool // đã ghim một mã khác trước đó
}

func (e *CertError) Error() string {
	if e.Changed {
		return fmt.Sprintf("chứng chỉ bảo mật của máy chủ %s đã thay đổi (mã mới %s). "+
			"Hỏi quản trị xem máy chủ có vừa cài lại không, rồi xác nhận lại trong Cài đặt máy chủ", e.Host, e.Fingerprint)
	}
	return fmt.Sprintf("chưa xác nhận chứng chỉ bảo mật của máy chủ %s. Mở Cài đặt máy chủ để xác nhận", e.Host)
}

// ErrNeedHTTPS: địa chỉ dùng http:// nhưng máy chủ chỉ nhận HTTPS.
var ErrNeedHTTPS = errors.New("máy chủ yêu cầu HTTPS")

// Fingerprint là mã xác nhận của chứng chỉ, cùng công thức với `chat-server cert`.
func Fingerprint(c *x509.Certificate) string { return certfp.Of(c) }

// NormalizeFingerprint chuẩn hoá mã để so sánh.
func NormalizeFingerprint(s string) string { return certfp.Normalize(s) }

func rootPool(caFile string) (*x509.CertPool, error) {
	pool, _ := x509.SystemCertPool()
	if pool == nil {
		pool = x509.NewCertPool()
	}
	if caFile == "" {
		return pool, nil
	}
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil, fmt.Errorf("đọc CA: %w", err)
	}
	if !pool.AppendCertsFromPEM(pem) {
		return nil, errors.New("file CA không hợp lệ")
	}
	return pool, nil
}

// tlsConfig tự kiểm tra chứng chỉ (InsecureSkipVerify chỉ tắt bước kiểm tra mặc
// định; VerifyConnection luôn chạy và từ chối nếu không hợp lệ theo CA lẫn mã ghim).
func tlsConfig(host, hostname string, opt TrustOptions) (*tls.Config, error) {
	pool, err := rootPool(opt.CAFile)
	if err != nil {
		return nil, err
	}
	pin := NormalizeFingerprint(opt.Pin)
	return &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: true,
		VerifyConnection: func(cs tls.ConnectionState) error {
			_, err := verifyPeer(cs, hostname, pool, pin)
			if err != nil {
				var ce *CertError
				if errors.As(err, &ce) {
					ce.Host = host
				}
			}
			return err
		},
	}, nil
}

// verifyPeer trả về (true, nil) nếu chứng chỉ hợp lệ theo CA, (false, nil) nếu
// trùng mã ghim, ngược lại *CertError.
func verifyPeer(cs tls.ConnectionState, hostname string, pool *x509.CertPool, pin string) (byCA bool, err error) {
	if len(cs.PeerCertificates) == 0 {
		return false, errors.New("máy chủ không gửi chứng chỉ")
	}
	leaf := cs.PeerCertificates[0]
	inter := x509.NewCertPool()
	for _, c := range cs.PeerCertificates[1:] {
		inter.AddCert(c)
	}
	if _, err := leaf.Verify(x509.VerifyOptions{
		Roots: pool, Intermediates: inter, DNSName: hostname,
	}); err == nil {
		return true, nil
	}
	fp := Fingerprint(leaf)
	if pin != "" && NormalizeFingerprint(fp) == pin {
		return false, nil
	}
	return false, &CertError{Fingerprint: fp, Changed: pin != ""}
}

// CertInfo mô tả chứng chỉ của một máy chủ HTTPS.
type CertInfo struct {
	Fingerprint string
	Trusted     bool // hợp lệ theo CA hoặc trùng mã ghim
	ByCA        bool // hợp lệ theo CA (không cần ghim)
	Changed     bool // có mã ghim nhưng khác
}

// InspectCert kết nối TLS tới host:port của serverURL (https) và cho biết chứng
// chỉ có được tin không, kèm mã xác nhận để người dùng so với máy chủ.
func InspectCert(ctx context.Context, serverURL string, opt TrustOptions) (CertInfo, error) {
	u, err := NormalizeURL(serverURL)
	if err != nil {
		return CertInfo{}, err
	}
	if u.Scheme != "https" {
		return CertInfo{}, errors.New("địa chỉ không dùng HTTPS")
	}
	pool, err := rootPool(opt.CAFile)
	if err != nil {
		return CertInfo{}, err
	}
	addr := u.Host
	if u.Port() == "" {
		addr = stdnet.JoinHostPort(u.Hostname(), "443")
	}
	d := tls.Dialer{
		NetDialer: &stdnet.Dialer{Timeout: 10 * time.Second},
		Config:    &tls.Config{MinVersion: tls.VersionTLS12, InsecureSkipVerify: true, ServerName: u.Hostname()},
	}
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		if strings.Contains(err.Error(), "first record does not look like a TLS handshake") {
			return CertInfo{}, errors.New("máy chủ đang chạy HTTP, không phải HTTPS: hãy dùng địa chỉ http://")
		}
		return CertInfo{}, fmt.Errorf("không kết nối được máy chủ %s: %w", u.Host, err)
	}
	defer conn.Close()
	cs := conn.(*tls.Conn).ConnectionState()
	byCA, verr := verifyPeer(cs, u.Hostname(), pool, NormalizeFingerprint(opt.Pin))
	info := CertInfo{Fingerprint: Fingerprint(cs.PeerCertificates[0]), Trusted: verr == nil, ByCA: byCA}
	var ce *CertError
	if errors.As(verr, &ce) {
		info.Changed = ce.Changed
	}
	return info, nil
}
