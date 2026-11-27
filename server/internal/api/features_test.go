package api_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"chatapp/shared/protocol"

	"github.com/coder/websocket"
	_ "modernc.org/sqlite"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func (e *env) generalID(token string) int64 {
	e.t.Helper()
	var chans []protocol.Channel
	e.do("GET", "/api/channels", token, nil, "", &chans)
	for _, c := range chans {
		if c.IsDefault {
			return c.ID
		}
	}
	e.t.Fatal("không có kênh mặc định")
	return 0
}

// sendAndGet gửi tin qua WS và trả về tin server phát lại.
func sendAndGet(t *testing.T, ws *websocket.Conn, m protocol.SendMessage) protocol.Message {
	t.Helper()
	send(t, ws, m)
	var msg protocol.Message
	json.Unmarshal(waitFor(t, ws, protocol.EvMessageNew), &msg)
	return msg
}

// backdate lùi thời điểm gửi của tin nhắn (mô phỏng tin cũ).
func (e *env) backdate(id int64, d time.Duration) {
	e.t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(e.dir, "chat.db")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		e.t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE messages SET created_at = created_at - ? WHERE id = ?`, d.Milliseconds(), id); err != nil {
		e.t.Fatal(err)
	}
}

func TestRenameChannel(t *testing.T) {
	e := setup(t, 1<<20)
	an, binh := e.login("an"), e.login("binh")
	general := e.generalID(an.Token)
	wsBinh := e.dial(binh.Token)

	// nhân viên không đổi tên được kênh mặc định
	if code := e.do("PATCH", "/api/channels/"+itoa(general), binh.Token, jsonBody(protocol.RenameChannelRequest{Name: "Cả công ty"}), "application/json", nil); code != 403 {
		t.Fatalf("binh đổi tên general: %d", code)
	}
	// quản trị đổi được, tên có dấu và khoảng trắng
	var ch protocol.Channel
	if code := e.do("PATCH", "/api/channels/"+itoa(general), an.Token, jsonBody(protocol.RenameChannelRequest{Name: "  Cả   công ty "}), "application/json", &ch); code != 200 {
		t.Fatalf("an đổi tên: %d", code)
	}
	if ch.Name != "Cả công ty" || !ch.IsDefault {
		t.Fatalf("kênh sau đổi tên: %+v", ch)
	}
	var upd protocol.Channel
	json.Unmarshal(waitFor(t, wsBinh, protocol.EvChannelUpdated), &upd)
	if upd.Name != "Cả công ty" {
		t.Fatalf("binh nhận: %+v", upd)
	}
	// kênh mặc định vẫn nhận người mới sau khi đổi tên
	b, _ := json.Marshal(protocol.AdminCreateUserRequest{Username: "dung", DisplayName: "Dũng", Password: "password-dung"})
	if code := e.do("POST", "/api/admin/users", an.Token, bytes.NewReader(b), "application/json", nil); code != 201 {
		t.Fatalf("tạo dung: %d", code)
	}
	dung := e.login("dung")
	if id := e.generalID(dung.Token); id != general {
		t.Fatalf("dung không ở kênh mặc định")
	}

	// người tạo nhóm đổi tên nhóm của mình; người khác thì không
	var g protocol.Channel
	e.do("POST", "/api/channels", binh.Token, jsonBody(protocol.CreateChannelRequest{Name: "Kế toán"}), "application/json", &g)
	if code := e.do("PATCH", "/api/channels/"+itoa(g.ID), binh.Token, jsonBody(protocol.RenameChannelRequest{Name: "Kế toán 2"}), "application/json", nil); code != 200 {
		t.Fatalf("binh đổi tên nhóm mình: %d", code)
	}
	if code := e.do("PATCH", "/api/channels/"+itoa(g.ID), dung.Token, jsonBody(protocol.RenameChannelRequest{Name: "X"}), "application/json", nil); code != 403 {
		t.Fatalf("dung đổi tên nhóm người khác: %d", code)
	}
	// trùng tên, tên lỗi
	if code := e.do("PATCH", "/api/channels/"+itoa(g.ID), an.Token, jsonBody(protocol.RenameChannelRequest{Name: "cả CÔNG ty"}), "application/json", nil); code != 409 {
		t.Fatalf("trùng tên: %d", code)
	}
	if code := e.do("PATCH", "/api/channels/"+itoa(g.ID), an.Token, jsonBody(protocol.RenameChannelRequest{Name: "a/b"}), "application/json", nil); code != 400 {
		t.Fatalf("tên lỗi: %d", code)
	}
}

func TestDeleteMessages(t *testing.T) {
	e := setup(t, 1<<20)
	an, binh, chi := e.login("an"), e.login("binh"), e.login("chi")
	general := e.generalID(an.Token)
	wsBinh, wsChi := e.dial(binh.Token), e.dial(chi.Token)

	// binh gửi tin kèm 2 file
	var a1, a2 protocol.Attachment
	body, ct := uploadBody("a.txt", []byte("aaa"))
	e.do("POST", "/api/files", binh.Token, body, ct, &a1)
	body, ct = uploadBody("b.txt", []byte("bbb"))
	e.do("POST", "/api/files", binh.Token, body, ct, &a2)
	msg := sendAndGet(t, wsBinh, protocol.SendMessage{ChannelID: general, Text: "có 2 file", AttachmentIDs: []int64{a1.ID, a2.ID}})
	waitFor(t, wsChi, protocol.EvMessageNew)

	// chi không xoá được tin của binh
	if code := e.do("DELETE", "/api/messages/"+itoa(msg.ID), chi.Token, nil, "", nil); code != 403 {
		t.Fatalf("chi xoá tin binh: %d", code)
	}
	// binh bỏ 1 file
	var upd protocol.Message
	if code := e.do("DELETE", "/api/messages/"+itoa(msg.ID)+"/attachments/"+itoa(a1.ID), binh.Token, nil, "", &upd); code != 200 {
		t.Fatalf("xoá file: %d", code)
	}
	if len(upd.Attachments) != 1 || upd.Attachments[0].ID != a2.ID || upd.Deleted {
		t.Fatalf("sau khi xoá file: %+v", upd)
	}
	json.Unmarshal(waitFor(t, wsChi, protocol.EvMessageUpdated), &upd)
	if len(upd.Attachments) != 1 {
		t.Fatalf("chi nhận: %+v", upd)
	}
	if code := e.do("GET", "/api/files/"+itoa(a1.ID), chi.Token, nil, "", nil); code != 404 {
		t.Fatalf("tải file đã xoá: %d", code)
	}
	// binh xoá cả tin
	if code := e.do("DELETE", "/api/messages/"+itoa(msg.ID), binh.Token, nil, "", &upd); code != 200 {
		t.Fatalf("xoá tin: %d", code)
	}
	if !upd.Deleted || upd.Text != "" || len(upd.Attachments) != 0 {
		t.Fatalf("tin đã xoá: %+v", upd)
	}
	if code := e.do("GET", "/api/files/"+itoa(a2.ID), binh.Token, nil, "", nil); code != 404 {
		t.Fatalf("tải file của tin đã xoá: %d", code)
	}
	if n := countFiles(t, filepath.Join(e.dir, "uploads")); n != 0 {
		t.Fatalf("còn %d file trên đĩa", n)
	}
	var hist []protocol.Message
	e.do("GET", "/api/channels/"+itoa(general)+"/messages", chi.Token, nil, "", &hist)
	if len(hist) != 1 || !hist[0].Deleted {
		t.Fatalf("lịch sử: %+v", hist)
	}

	// tin quá 60 phút: người gửi không xoá được, quản trị xoá được
	old := sendAndGet(t, wsBinh, protocol.SendMessage{ChannelID: general, Text: "tin cũ"})
	e.backdate(old.ID, 61*time.Minute)
	if code := e.do("DELETE", "/api/messages/"+itoa(old.ID), binh.Token, nil, "", nil); code != 403 {
		t.Fatalf("binh xoá tin cũ: %d", code)
	}
	if code := e.do("DELETE", "/api/messages/"+itoa(old.ID), an.Token, nil, "", nil); code != 200 {
		t.Fatalf("quản trị xoá tin cũ: %d", code)
	}
	if code := e.do("DELETE", "/api/messages/"+itoa(old.ID), an.Token, nil, "", nil); code != 410 {
		t.Fatalf("xoá lại tin đã xoá: %d", code)
	}
	// tin 59 phút vẫn xoá được
	recent := sendAndGet(t, wsBinh, protocol.SendMessage{ChannelID: general, Text: "tin gần"})
	e.backdate(recent.ID, 59*time.Minute)
	if code := e.do("DELETE", "/api/messages/"+itoa(recent.ID), binh.Token, nil, "", nil); code != 200 {
		t.Fatalf("binh xoá tin 59 phút: %d", code)
	}
}

func countFiles(t *testing.T, dir string) int {
	n := 0
	filepath.Walk(dir, func(_ string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			n++
		}
		return nil
	})
	return n
}

func pngBytes(w, h int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 200, 255})
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

func TestAvatar(t *testing.T) {
	e := setup(t, 1<<20)
	an, binh := e.login("an"), e.login("binh")
	wsAn := e.dial(an.Token)

	body, ct := uploadBody("me.png", pngBytes(800, 600))
	var u protocol.User
	if code := e.do("POST", "/api/me/avatar", binh.Token, body, ct, &u); code != 200 {
		t.Fatalf("upload avatar: %d", code)
	}
	if u.AvatarVer == 0 {
		t.Fatal("avatarVer = 0")
	}
	var got protocol.User
	json.Unmarshal(waitFor(t, wsAn, protocol.EvUserUpdated), &got)
	if got.ID != binh.User.ID || got.AvatarVer != u.AvatarVer {
		t.Fatalf("an nhận: %+v", got)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/avatars/"+itoa(binh.User.ID), nil)
	req.Header.Set("Authorization", "Bearer "+an.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img.Bounds().Dx() != protocol.AvatarSize || img.Bounds().Dy() != protocol.AvatarSize {
		t.Fatalf("ảnh trả về: %v %v", err, img)
	}
	var users []protocol.User
	e.do("GET", "/api/users", an.Token, nil, "", &users)
	for _, x := range users {
		if x.ID == binh.User.ID && x.AvatarVer != u.AvatarVer {
			t.Fatalf("users: %+v", x)
		}
	}
	// file không phải ảnh
	body, ct = uploadBody("x.png", []byte("not an image"))
	if code := e.do("POST", "/api/me/avatar", binh.Token, body, ct, nil); code != 400 {
		t.Fatalf("ảnh lỗi: %d", code)
	}
	// gỡ ảnh: file cũ bị xoá
	var removed protocol.User
	if code := e.do("DELETE", "/api/me/avatar", binh.Token, nil, "", &removed); code != 200 || removed.AvatarVer != 0 {
		t.Fatalf("gỡ ảnh: %d %+v", code, removed)
	}
	if code := e.do("GET", "/api/avatars/"+itoa(binh.User.ID), an.Token, nil, "", nil); code != 404 {
		t.Fatalf("ảnh sau khi gỡ: %d", code)
	}
	if n := countFiles(t, filepath.Join(e.dir, "uploads")); n != 0 {
		t.Fatalf("còn %d file", n)
	}
}

func TestBackupRestore(t *testing.T) {
	e := setup(t, 1<<20)
	an, binh := e.login("an"), e.login("binh")
	general := e.generalID(an.Token)
	ws := e.dial(an.Token)

	var att protocol.Attachment
	body, ct := uploadBody("note.txt", []byte("nội dung file"))
	e.do("POST", "/api/files", an.Token, body, ct, &att)
	sendAndGet(t, ws, protocol.SendMessage{ChannelID: general, Text: "trước sao lưu", AttachmentIDs: []int64{att.ID}})

	// nhân viên không sao lưu được
	if code := e.do("GET", "/api/admin/backup", binh.Token, nil, "", nil); code != 403 {
		t.Fatalf("binh sao lưu: %d", code)
	}
	req, _ := http.NewRequest("GET", e.srv.URL+"/api/admin/backup", nil)
	req.Header.Set("Authorization", "Bearer "+an.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("sao lưu: %v %v", err, resp)
	}
	zipData, _ := io.ReadAll(resp.Body)
	resp.Body.Close()

	// thay đổi sau khi sao lưu
	sendAndGet(t, ws, protocol.SendMessage{ChannelID: general, Text: "sau sao lưu"})

	// file lỗi bị từ chối, dữ liệu giữ nguyên
	body, ct = uploadBody("bad.zip", []byte("không phải zip"))
	if code := e.do("POST", "/api/admin/restore", an.Token, body, ct, nil); code != 400 {
		t.Fatalf("phục hồi file lỗi: %d", code)
	}

	body, ct = uploadBody("backup.zip", zipData)
	if code := e.do("POST", "/api/admin/restore", an.Token, body, ct, nil); code != 200 {
		t.Fatalf("phục hồi: %d", code)
	}
	// kết nối WS bị ngắt để client tải lại
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		if _, _, err := ws.Read(ctx); err != nil {
			break
		}
	}
	// phiên của an có trong bản sao lưu nên vẫn dùng được
	var hist []protocol.Message
	if code := e.do("GET", "/api/channels/"+itoa(general)+"/messages", an.Token, nil, "", &hist); code != 200 {
		t.Fatalf("lịch sử sau phục hồi: %d", code)
	}
	if len(hist) != 1 || hist[0].Text != "trước sao lưu" || len(hist[0].Attachments) != 1 {
		t.Fatalf("lịch sử sau phục hồi: %+v", hist)
	}
	req, _ = http.NewRequest("GET", e.srv.URL+"/api/files/"+itoa(att.ID), nil)
	req.Header.Set("Authorization", "Bearer "+an.Token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(data) != "nội dung file" {
		t.Fatalf("file sau phục hồi: %q", data)
	}
	// dữ liệu cũ được giữ lại
	matches, _ := filepath.Glob(filepath.Join(e.dir, "before-restore-*", "chat.db"))
	if len(matches) != 1 {
		t.Fatalf("không thấy dữ liệu cũ: %v", matches)
	}
}

// Pong trễ hơn chu kỳ ping không làm rớt kết nối; chỉ đóng khi mất hẳn phản hồi.
func TestKeepaliveTolerance(t *testing.T) {
	e := setup(t, 1<<20)
	e.hub.SetKeepalive(100*time.Millisecond, 150*time.Millisecond, 3)
	an := e.login("an")
	ws := e.dial(an.Token)
	// Đọc (để trả pong) trong 1 s: kết nối phải còn sống.
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	for {
		_, _, err := ws.Read(ctx)
		if err != nil {
			if ctx.Err() == nil {
				t.Fatalf("kết nối bị đóng khi vẫn trả pong: %v", err)
			}
			break
		}
	}
}
