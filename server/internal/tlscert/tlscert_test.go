package tlscert

import (
	"crypto/tls"
	"os"
	"path/filepath"
	"testing"
)

func TestEnsureCreatesOnceAndLoads(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "tls")
	cert, key, created, err := Ensure(dir)
	if err != nil || !created {
		t.Fatalf("Ensure lần đầu: created=%v err=%v", created, err)
	}
	if st, _ := os.Stat(key); st.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Errorf("quyền khoá = %v, muốn 0600", st.Mode().Perm())
	}
	if _, err := tls.LoadX509KeyPair(cert, key); err != nil {
		t.Fatalf("cặp chứng chỉ/khoá không dùng được: %v", err)
	}
	c1, err := Load(cert)
	if err != nil {
		t.Fatal(err)
	}
	if c1.VerifyHostname("127.0.0.1") != nil || c1.VerifyHostname("localhost") != nil {
		t.Error("chứng chỉ phải ghi 127.0.0.1 và localhost")
	}

	// Lần sau giữ nguyên (client đã ghim mã không phải xác nhận lại).
	if _, _, created, err := Ensure(dir); err != nil || created {
		t.Fatalf("Ensure lần hai: created=%v err=%v", created, err)
	}
	c2, _ := Load(cert)
	if Fingerprint(c1) != Fingerprint(c2) {
		t.Fatal("Ensure lần hai đổi chứng chỉ")
	}

	// Generate (lệnh cert -renew) tạo khoá mới -> mã mới.
	if err := Generate(dir); err != nil {
		t.Fatal(err)
	}
	c3, _ := Load(cert)
	if Fingerprint(c3) == Fingerprint(c1) {
		t.Fatal("tạo lại mà mã không đổi")
	}
	if len(Fingerprint(c3)) != 79 {
		t.Fatalf("mã sai định dạng: %q", Fingerprint(c3))
	}
}
