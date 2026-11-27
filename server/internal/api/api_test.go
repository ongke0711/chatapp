package api_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"chatapp/server/internal/api"
	"chatapp/server/internal/auth"
	"chatapp/server/internal/hub"
	"chatapp/server/internal/store"
	"chatapp/shared/protocol"

	"github.com/coder/websocket"
)

type env struct {
	t   *testing.T
	srv *httptest.Server
	st  *store.Store
	hub *hub.Hub
	dir string
}

func setup(t *testing.T, maxUpload int64) *env {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, u := range []string{"an", "binh", "chi"} {
		h, _ := auth.HashPassword("password-" + u)
		// "an" là quản trị; binh, chi là nhân viên.
		if _, err := st.CreateUser(context.Background(), u, strings.ToUpper(u), h, protocol.StatusActive, u == "an"); err != nil {
			t.Fatal(err)
		}
	}
	h := hub.New()
	s := &api.Server{Store: st, Auth: auth.New(st), Hub: h, DataDir: dir, UploadDir: filepath.Join(dir, "uploads"), MaxUpload: maxUpload}
	srv := httptest.NewServer(s.Handler())
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, st: st, hub: h, dir: dir}
}

func (e *env) do(method, path, token string, body io.Reader, ctype string, out any) int {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.srv.URL+path, body)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode < 300 {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			e.t.Fatalf("%s %s decode: %v", method, path, err)
		}
	}
	return resp.StatusCode
}

func (e *env) login(user string) protocol.LoginResponse {
	e.t.Helper()
	var lr protocol.LoginResponse
	b, _ := json.Marshal(protocol.LoginRequest{Username: user, Password: "password-" + user})
	if code := e.do("POST", "/api/login", "", bytes.NewReader(b), "application/json", &lr); code != 200 {
		e.t.Fatalf("login %s: %d", user, code)
	}
	return lr
}

func (e *env) dial(token string) *websocket.Conn {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(e.srv.URL, "http")+"/ws",
		&websocket.DialOptions{HTTPHeader: http.Header{"Authorization": {"Bearer " + token}}})
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { c.CloseNow() })
	return c
}

func send(t *testing.T, c *websocket.Conn, m protocol.SendMessage) {
	t.Helper()
	env, _ := protocol.NewEnvelope(protocol.EvMessageSend, m)
	b, _ := json.Marshal(env)
	if err := c.Write(context.Background(), websocket.MessageText, b); err != nil {
		t.Fatal(err)
	}
}

// waitFor đọc tới khi gặp sự kiện loại typ (bỏ qua presence...).
func waitFor(t *testing.T, c *websocket.Conn, typ string) json.RawMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		_, b, err := c.Read(ctx)
		if err != nil {
			t.Fatalf("chờ %s: %v", typ, err)
		}
		var env protocol.Envelope
		json.Unmarshal(b, &env)
		if env.Type == typ {
			return env.Data
		}
	}
}

func uploadBody(name string, content []byte) (*bytes.Buffer, string) {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	fw.Write(content)
	mw.Close()
	return &buf, mw.FormDataContentType()
}

func TestChatFlow(t *testing.T) {
	e := setup(t, 1<<20)
	an, binh, chi := e.login("an"), e.login("binh"), e.login("chi")

	// sai mật khẩu
	b, _ := json.Marshal(protocol.LoginRequest{Username: "an", Password: "sai"})
	if code := e.do("POST", "/api/login", "", bytes.NewReader(b), "application/json", nil); code != 401 {
		t.Fatalf("sai mật khẩu: %d", code)
	}
	if code := e.do("GET", "/api/me", "", nil, "", nil); code != 401 {
		t.Fatalf("không token: %d", code)
	}

	wsAn, wsBinh, wsChi := e.dial(an.Token), e.dial(binh.Token), e.dial(chi.Token)

	// #general
	var chans []protocol.Channel
	e.do("GET", "/api/channels", an.Token, nil, "", &chans)
	if len(chans) != 1 || chans[0].Name != "general" {
		t.Fatalf("channels: %+v", chans)
	}
	general := chans[0].ID
	send(t, wsAn, protocol.SendMessage{ChannelID: general, Text: "Xin chào cả nhà"})
	for _, c := range []*websocket.Conn{wsAn, wsBinh, wsChi} {
		var m protocol.Message
		json.Unmarshal(waitFor(t, c, protocol.EvMessageNew), &m)
		if m.Text != "Xin chào cả nhà" || m.SenderID != an.User.ID {
			t.Fatalf("message.new: %+v", m)
		}
	}

	// DM an <-> binh
	var dm protocol.Channel
	if code := e.do("POST", fmt.Sprintf("/api/dm/%d", binh.User.ID), an.Token, nil, "", &dm); code != 200 {
		t.Fatalf("open dm: %d", code)
	}
	var dmForBinh protocol.Channel
	json.Unmarshal(waitFor(t, wsBinh, protocol.EvChannelNew), &dmForBinh)
	if dmForBinh.ID != dm.ID || dmForBinh.PeerID != an.User.ID {
		t.Fatalf("channel.new cho binh: %+v", dmForBinh)
	}
	var dm2 protocol.Channel
	e.do("POST", fmt.Sprintf("/api/dm/%d", an.User.ID), binh.Token, nil, "", &dm2)
	if dm2.ID != dm.ID {
		t.Fatalf("DM không duy nhất: %d vs %d", dm.ID, dm2.ID)
	}

	// upload rồi gửi trong DM
	content := bytes.Repeat([]byte("dữ liệu báo cáo "), 1000)
	body, ct := uploadBody("Báo cáo tháng 11.xlsx", content)
	var att protocol.Attachment
	if code := e.do("POST", "/api/files", an.Token, body, ct, &att); code != 201 {
		t.Fatalf("upload: %d", code)
	}
	send(t, wsAn, protocol.SendMessage{ChannelID: dm.ID, Text: "gửi file", AttachmentIDs: []int64{att.ID}})
	var dmMsg protocol.Message
	json.Unmarshal(waitFor(t, wsBinh, protocol.EvMessageNew), &dmMsg)
	if dmMsg.ChannelID != dm.ID || len(dmMsg.Attachments) != 1 {
		t.Fatalf("dm message: %+v", dmMsg)
	}

	// binh tải file, checksum khớp, tên file tiếng Việt đúng
	req, _ := http.NewRequest("GET", fmt.Sprintf("%s/api/files/%d", e.srv.URL, att.ID), nil)
	req.Header.Set("Authorization", "Bearer "+binh.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || sha256.Sum256(got) != sha256.Sum256(content) {
		t.Fatalf("download: %d, len %d", resp.StatusCode, len(got))
	}
	if cd := resp.Header.Get("Content-Disposition"); !strings.Contains(cd, "filename*=UTF-8''B%C3%A1o") {
		t.Fatalf("Content-Disposition: %s", cd)
	}

	// chi không thuộc DM: không tải được file, không đọc được lịch sử, không gửi được
	if code := e.do("GET", fmt.Sprintf("/api/files/%d", att.ID), chi.Token, nil, "", nil); code != 403 {
		t.Fatalf("chi tải file DM: %d", code)
	}
	if code := e.do("GET", fmt.Sprintf("/api/channels/%d/messages", dm.ID), chi.Token, nil, "", nil); code != 403 {
		t.Fatalf("chi đọc DM: %d", code)
	}
	send(t, wsChi, protocol.SendMessage{ChannelID: dm.ID, Text: "xen vào", ClientRef: "x1"})
	var ev protocol.ErrorEvent
	json.Unmarshal(waitFor(t, wsChi, protocol.EvError), &ev)
	if ev.ClientRef != "x1" {
		t.Fatalf("error event: %+v", ev)
	}

	// không dùng lại attachment đã gắn
	send(t, wsAn, protocol.SendMessage{ChannelID: general, AttachmentIDs: []int64{att.ID}})
	json.Unmarshal(waitFor(t, wsAn, protocol.EvError), &ev)

	// lịch sử DM
	var hist []protocol.Message
	e.do("GET", fmt.Sprintf("/api/channels/%d/messages", dm.ID), binh.Token, nil, "", &hist)
	if len(hist) != 1 || hist[0].Attachments[0].Name != "Báo cáo tháng 11.xlsx" {
		t.Fatalf("history: %+v", hist)
	}

	// sai đuôi, quá dung lượng
	body, ct = uploadBody("virus.exe", []byte("MZ"))
	if code := e.do("POST", "/api/files", an.Token, body, ct, nil); code != 415 {
		t.Fatalf("exe: %d", code)
	}
	body, ct = uploadBody("big.zip", make([]byte, 2<<20))
	if code := e.do("POST", "/api/files", an.Token, body, ct, nil); code != 413 {
		t.Fatalf("big: %d", code)
	}

	// presence: chi ngắt kết nối -> an nhận offline
	wsChi.Close(websocket.StatusNormalClosure, "")
	for {
		var p protocol.Presence
		json.Unmarshal(waitFor(t, wsAn, protocol.EvPresence), &p)
		if p.UserID == chi.User.ID && !p.Online {
			break
		}
	}

	// logout vô hiệu token
	e.do("POST", "/api/logout", an.Token, nil, "", nil)
	if code := e.do("GET", "/api/me", an.Token, nil, "", nil); code != 401 {
		t.Fatalf("sau logout: %d", code)
	}
}

func TestHistoryPaging(t *testing.T) {
	e := setup(t, 1<<20)
	an := e.login("an")
	ws := e.dial(an.Token)
	var chans []protocol.Channel
	e.do("GET", "/api/channels", an.Token, nil, "", &chans)
	for i := 0; i < 5; i++ {
		send(t, ws, protocol.SendMessage{ChannelID: chans[0].ID, Text: fmt.Sprint(i)})
		waitFor(t, ws, protocol.EvMessageNew)
	}
	var page []protocol.Message
	e.do("GET", fmt.Sprintf("/api/channels/%d/messages?limit=2", chans[0].ID), an.Token, nil, "", &page)
	if len(page) != 2 || page[0].Text != "3" || page[1].Text != "4" {
		t.Fatalf("trang 1: %+v", page)
	}
	var older []protocol.Message
	e.do("GET", fmt.Sprintf("/api/channels/%d/messages?limit=2&before=%d", chans[0].ID, page[0].ID), an.Token, nil, "", &older)
	if len(older) != 2 || older[0].Text != "1" || older[1].Text != "2" {
		t.Fatalf("trang 2: %+v", older)
	}
}
