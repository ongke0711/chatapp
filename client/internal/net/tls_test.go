package net

import (
	"context"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func healthTLS(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestPinOnFirstConnect(t *testing.T) {
	srv := healthTLS(t)
	ctx := context.Background()
	want := Fingerprint(srv.Certificate())

	// Chưa ghim: bị từ chối, lỗi mang mã xác nhận.
	c, err := New(srv.URL, TrustOptions{}, "")
	if err != nil {
		t.Fatal(err)
	}
	var ce *CertError
	if err := c.Health(ctx); !errors.As(err, &ce) || ce.Changed || ce.Fingerprint != want {
		t.Fatalf("chưa ghim: muốn CertError mã %s, được %v", want, err)
	}

	info, err := InspectCert(ctx, srv.URL, TrustOptions{})
	if err != nil || info.Trusted || info.Fingerprint != want {
		t.Fatalf("InspectCert = %+v, %v", info, err)
	}

	// Ghim đúng mã (viết thường, có dấu ':' vẫn khớp).
	pin := strings.ToLower(strings.ReplaceAll(want, " ", ":"))
	c, _ = New(srv.URL, TrustOptions{Pin: pin}, "")
	if err := c.Health(ctx); err != nil {
		t.Fatalf("đã ghim mà vẫn lỗi: %v", err)
	}
	if info, _ := InspectCert(ctx, srv.URL, TrustOptions{Pin: pin}); !info.Trusted || info.ByCA {
		t.Fatalf("InspectCert khi đã ghim = %+v", info)
	}

	// Mã đã ghim khác: báo chứng chỉ đã thay đổi.
	c, _ = New(srv.URL, TrustOptions{Pin: strings.Repeat("AB", 32)}, "")
	if err := c.Health(ctx); !errors.As(err, &ce) || !ce.Changed {
		t.Fatalf("mã khác: muốn CertError Changed, được %v", err)
	}
}

func TestTrustByCAFile(t *testing.T) {
	srv := healthTLS(t)
	ca := filepath.Join(t.TempDir(), "ca.crt")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600)
	c, err := New(srv.URL, TrustOptions{CAFile: ca}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Health(context.Background()); err != nil {
		t.Fatalf("CA nội bộ: %v", err)
	}
	if info, _ := InspectCert(context.Background(), srv.URL, TrustOptions{CAFile: ca}); !info.Trusted || !info.ByCA {
		t.Fatalf("InspectCert với CA = %+v", info)
	}
}

func TestHTTPToHTTPSServer(t *testing.T) {
	srv := healthTLS(t)
	c, _ := New(strings.Replace(srv.URL, "https://", "http://", 1), TrustOptions{}, "")
	if err := c.Health(context.Background()); !errors.Is(err, ErrNeedHTTPS) {
		t.Fatalf("muốn ErrNeedHTTPS, được %v", err)
	}
}

func TestNormalizeURLDefaultsToHTTPS(t *testing.T) {
	u, err := NormalizeURL("192.168.1.10:8443/")
	if err != nil || u.String() != "https://192.168.1.10:8443" {
		t.Fatalf("NormalizeURL = %v, %v", u, err)
	}
}

func TestCAFileStillChecksHostname(t *testing.T) {
	srv := healthTLS(t) // chứng chỉ httptest chỉ ghi 127.0.0.1, ::1, example.com
	ca := filepath.Join(t.TempDir(), "ca.crt")
	os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600)
	c, _ := New(strings.Replace(srv.URL, "127.0.0.1", "localhost", 1), TrustOptions{CAFile: ca}, "")
	var ce *CertError
	if err := c.Health(context.Background()); !errors.As(err, &ce) {
		t.Fatalf("sai tên máy vẫn được tin: %v", err)
	}
}
