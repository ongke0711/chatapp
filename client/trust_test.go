package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"chatapp/client/internal/config"
	chatnet "chatapp/client/internal/net"
)

// Máy chủ cũ (địa chỉ http:// đã lưu) chuyển sang HTTPS tự ký: client tự đổi sang
// https://, hỏi xác nhận mã, ghim mã rồi kết nối được.
func TestUpgradeAndPinServer(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("AppData", home)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"status":"ok"}`))
	}))
	defer srv.Close()
	oldURL := strings.Replace(srv.URL, "https://", "http://", 1)

	a := &App{ctx: context.Background(), cfg: config.Config{ServerURL: oldURL}}
	if err := a.CheckServer(oldURL); err == nil || !strings.Contains(err.Error(), "chưa xác nhận") {
		t.Fatalf("chưa ghim phải báo chưa xác nhận, được %v", err)
	}
	sc, err := a.ServerCertificate(oldURL)
	if err != nil {
		t.Fatal(err)
	}
	if sc.URL != srv.URL || !sc.HTTPS || sc.Trusted || sc.Changed || sc.Fingerprint != chatnet.Fingerprint(srv.Certificate()) {
		t.Fatalf("ServerCertificate = %+v", sc)
	}
	if err := a.TrustServer(sc.URL, "0000"); err == nil {
		t.Fatal("mã sai vẫn được ghim")
	}
	if err := a.TrustServer(sc.URL, sc.Fingerprint); err != nil {
		t.Fatal(err)
	}
	saved, err := a.SaveServerURL(oldURL)
	if err != nil || saved != srv.URL {
		t.Fatalf("SaveServerURL = %q, %v", saved, err)
	}
	cfg, _ := config.Load()
	if cfg.ServerURL != srv.URL || cfg.Pins[strings.TrimPrefix(srv.URL, "https://")] == "" {
		t.Fatalf("cấu hình đã lưu = %+v", cfg)
	}
	if sc, _ := a.ServerCertificate(srv.URL); !sc.Trusted {
		t.Fatalf("sau khi ghim vẫn chưa tin: %+v", sc)
	}
}
