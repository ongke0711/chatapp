// Package certfp tính mã xác nhận (fingerprint) chứng chỉ máy chủ, dùng chung
// cho chat-server (in ra khi cài) và client (ghim khi người dùng xác nhận).
package certfp

import (
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"strings"
)

// Of là SHA-256 của khoá công khai (SPKI) của chứng chỉ, dạng "AB12 CD34 ..."
// (16 nhóm 4 ký tự). Ghim theo khoá công khai nên gia hạn chứng chỉ mà giữ khoá
// thì client không phải xác nhận lại.
func Of(c *x509.Certificate) string {
	sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
	h := strings.ToUpper(hex.EncodeToString(sum[:]))
	parts := make([]string, 0, len(h)/4)
	for i := 0; i < len(h); i += 4 {
		parts = append(parts, h[i:i+4])
	}
	return strings.Join(parts, " ")
}

// Normalize bỏ khoảng trắng, ':' và '-', viết hoa, để so sánh hai mã.
func Normalize(s string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", ":", "", "-", "").Replace(strings.TrimSpace(s)))
}
