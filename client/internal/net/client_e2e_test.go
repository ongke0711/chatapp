package net

// Test end-to-end với chat-server thật. Bỏ qua nếu không đặt CHAT_E2E_SERVER.
//
//	chat-server useradd -u e2e1 -p password1 && chat-server useradd -u e2e2 -p password2
//	CHAT_E2E_SERVER=https://127.0.0.1:8443 CHAT_E2E_PIN="$(chat-server cert)" go test ./internal/net -run E2E -v

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"chatapp/shared/protocol"
)

func TestE2E(t *testing.T) {
	server := os.Getenv("CHAT_E2E_SERVER")
	if server == "" {
		t.Skip("đặt CHAT_E2E_SERVER để chạy")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	login := func(u, p string) (*Client, protocol.User) {
		c, err := New(server, TrustOptions{Pin: os.Getenv("CHAT_E2E_PIN")}, "")
		if err != nil {
			t.Fatal(err)
		}
		lr, err := c.Login(ctx, u, p)
		if err != nil {
			t.Fatalf("login %s: %v", u, err)
		}
		return c, lr.User
	}
	a, _ := login("e2e1", "password1")
	b, ub := login("e2e2", "password2")

	if _, err := (func() (protocol.LoginResponse, error) {
		c, _ := New(server, TrustOptions{Pin: os.Getenv("CHAT_E2E_PIN")}, "")
		return c.Login(ctx, "e2e1", "sai-mat-khau")
	})(); err == nil {
		t.Fatal("sai mật khẩu vẫn đăng nhập được")
	}

	events := make(chan protocol.Envelope, 32)
	online := make(chan struct{}, 2)
	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	go b.Run(runCtx, func(e protocol.Envelope) { events <- e }, func(s string) {
		if s == StatusOnline {
			online <- struct{}{}
		}
	})
	go a.Run(runCtx, func(protocol.Envelope) {}, func(s string) {
		if s == StatusOnline {
			online <- struct{}{}
		}
	})
	<-online
	<-online

	dm, err := a.OpenDM(ctx, ub.ID)
	if err != nil {
		t.Fatal(err)
	}

	// file tên tiếng Việt
	dir := t.TempDir()
	src := filepath.Join(dir, "Hợp đồng mẫu.docx")
	content := make([]byte, 3<<20)
	for i := range content {
		content[i] = byte(i * 7)
	}
	os.WriteFile(src, content, 0o600)
	var lastSent int64
	att, err := a.Upload(ctx, src, func(sent, total int64) { lastSent = sent })
	if err != nil {
		t.Fatal(err)
	}
	if att.Name != "Hợp đồng mẫu.docx" || att.Size != int64(len(content)) || lastSent == 0 {
		t.Fatalf("upload: %+v sent=%d", att, lastSent)
	}

	if err := a.Send(ctx, protocol.EvMessageSend, protocol.SendMessage{
		ChannelID: dm.ID, Text: "Chào bạn, gửi hợp đồng 📎", AttachmentIDs: []int64{att.ID},
	}); err != nil {
		t.Fatal(err)
	}

	var got protocol.Message
	for got.ID == 0 {
		select {
		case e := <-events:
			if e.Type == protocol.EvMessageNew {
				json.Unmarshal(e.Data, &got)
			}
		case <-ctx.Done():
			t.Fatal("không nhận được tin nhắn")
		}
	}
	if got.Text != "Chào bạn, gửi hợp đồng 📎" || len(got.Attachments) != 1 {
		t.Fatalf("tin nhận: %+v", got)
	}

	dst := filepath.Join(dir, "tai-ve.docx")
	if err := b.Download(ctx, got.Attachments[0].ID, dst); err != nil {
		t.Fatal(err)
	}
	downloaded, _ := os.ReadFile(dst)
	if sha256.Sum256(downloaded) != sha256.Sum256(content) {
		t.Fatal("file tải về không khớp")
	}

	hist, err := b.Messages(ctx, dm.ID, 0, 50)
	if err != nil || len(hist) == 0 {
		t.Fatalf("lịch sử: %v %d", err, len(hist))
	}

	// Token bị thu hồi -> Run trả ErrUnauthorized thay vì kết nối lại mãi
	stop()
	if err := a.Logout(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Me(ctx); err != ErrUnauthorized {
		t.Fatalf("sau logout: %v", err)
	}
}
