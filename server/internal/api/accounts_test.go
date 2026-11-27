package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"chatapp/shared/protocol"

	"github.com/coder/websocket"
)

func jsonBody(v any) *bytes.Reader {
	b, _ := json.Marshal(v)
	return bytes.NewReader(b)
}

// waitClosed đọc bỏ qua các sự kiện còn đợi cho tới khi server đóng kết nối.
func waitClosed(t *testing.T, c *websocket.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	for {
		if _, _, err := c.Read(ctx); err != nil {
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("kết nối phải bị server đóng: %v", err)
			}
			return
		}
	}
}

func (e *env) loginPw(user, pw string) (protocol.LoginResponse, int) {
	e.t.Helper()
	var lr protocol.LoginResponse
	code := e.do("POST", "/api/login", "", jsonBody(protocol.LoginRequest{Username: user, Password: pw}), "application/json", &lr)
	return lr, code
}

func (e *env) adminUser(token, username string) protocol.AdminUser {
	e.t.Helper()
	var users []protocol.AdminUser
	if code := e.do("GET", "/api/admin/users", token, nil, "", &users); code != 200 {
		e.t.Fatalf("admin users: %d", code)
	}
	for _, u := range users {
		if u.Username == username {
			return u
		}
	}
	e.t.Fatalf("không thấy %s trong danh sách quản trị", username)
	return protocol.AdminUser{}
}

func TestRegisterApprove(t *testing.T) {
	e := setup(t, 1<<20)
	an, binh := e.login("an"), e.login("binh")
	wsAn := e.dial(an.Token)

	// username không hợp lệ, mật khẩu ngắn
	if code := e.do("POST", "/api/register", "", jsonBody(protocol.RegisterRequest{Username: "Dung Ng", Password: "12345678"}), "application/json", nil); code != 400 {
		t.Fatalf("username có khoảng trắng: %d", code)
	}
	if code := e.do("POST", "/api/register", "", jsonBody(protocol.RegisterRequest{Username: "dung", Password: "123"}), "application/json", nil); code != 400 {
		t.Fatalf("mật khẩu ngắn: %d", code)
	}
	if code := e.do("POST", "/api/register", "", jsonBody(protocol.RegisterRequest{Username: "binh", Password: "12345678"}), "application/json", nil); code != 409 {
		t.Fatalf("trùng username: %d", code)
	}

	req := protocol.RegisterRequest{Username: "dung", DisplayName: "Nguyễn  Dũng", Password: "matkhau-dung"}
	if code := e.do("POST", "/api/register", "", jsonBody(req), "application/json", nil); code != 201 {
		t.Fatalf("register: %d", code)
	}
	var p protocol.AdminPending
	json.Unmarshal(waitFor(t, wsAn, protocol.EvAdminPending), &p)
	if p.PendingUsers != 1 {
		t.Fatalf("admin.pending: %+v", p)
	}

	// chưa duyệt: đăng nhập bị chặn, không hiện trong danh sách người dùng
	if _, code := e.loginPw("dung", "matkhau-dung"); code != 403 {
		t.Fatalf("login khi chờ duyệt: %d", code)
	}
	var users []protocol.User
	e.do("GET", "/api/users", binh.Token, nil, "", &users)
	for _, u := range users {
		if u.Username == "dung" {
			t.Fatal("tài khoản chờ duyệt hiện trong /api/users")
		}
	}

	// nhân viên không vào được trang quản trị
	if code := e.do("GET", "/api/admin/users", binh.Token, nil, "", nil); code != 403 {
		t.Fatalf("binh gọi admin: %d", code)
	}
	dung := e.adminUser(an.Token, "dung")
	if dung.Status != protocol.StatusPending || dung.DisplayName != "Nguyễn Dũng" {
		t.Fatalf("admin user: %+v", dung)
	}
	if code := e.do("POST", fmt.Sprintf("/api/admin/users/%d/approve", dung.ID), binh.Token, nil, "", nil); code != 403 {
		t.Fatalf("binh duyệt: %d", code)
	}
	if code := e.do("POST", fmt.Sprintf("/api/admin/users/%d/approve", dung.ID), an.Token, nil, "", nil); code != 204 {
		t.Fatalf("approve: %d", code)
	}
	lr, code := e.loginPw("dung", "matkhau-dung")
	if code != 200 {
		t.Fatalf("login sau duyệt: %d", code)
	}
	var chans []protocol.Channel
	e.do("GET", "/api/channels", lr.Token, nil, "", &chans)
	if len(chans) != 1 || chans[0].Name != "general" || chans[0].MemberCount != 4 {
		t.Fatalf("channels sau duyệt: %+v", chans)
	}

	// từ chối một đăng ký khác: xoá hẳn
	e.do("POST", "/api/register", "", jsonBody(protocol.RegisterRequest{Username: "spam", Password: "12345678"}), "application/json", nil)
	spam := e.adminUser(an.Token, "spam")
	if code := e.do("DELETE", fmt.Sprintf("/api/admin/users/%d", spam.ID), an.Token, nil, "", nil); code != 204 {
		t.Fatalf("từ chối: %d", code)
	}
	if code := e.do("POST", "/api/register", "", jsonBody(protocol.RegisterRequest{Username: "spam", Password: "12345678"}), "application/json", nil); code != 201 {
		t.Fatalf("đăng ký lại sau khi bị từ chối: %d", code)
	}
	// quản trị không tự xoá mình
	if code := e.do("DELETE", fmt.Sprintf("/api/admin/users/%d", an.User.ID), an.Token, nil, "", nil); code != 400 {
		t.Fatalf("tự xoá: %d", code)
	}
}

func TestPasswordReset(t *testing.T) {
	e := setup(t, 1<<20)
	an, binh := e.login("an"), e.login("binh")
	wsAn, wsBinh := e.dial(an.Token), e.dial(binh.Token)

	// username không tồn tại vẫn trả 204
	if code := e.do("POST", "/api/password-reset", "", jsonBody(protocol.PasswordResetRequest{Username: "khongco"}), "application/json", nil); code != 204 {
		t.Fatalf("reset username lạ: %d", code)
	}
	if code := e.do("POST", "/api/password-reset", "", jsonBody(protocol.PasswordResetRequest{Username: "Binh"}), "application/json", nil); code != 204 {
		t.Fatalf("reset: %d", code)
	}
	var p protocol.AdminPending
	json.Unmarshal(waitFor(t, wsAn, protocol.EvAdminPending), &p)
	if p.ResetRequests != 1 {
		t.Fatalf("admin.pending: %+v", p)
	}
	if !e.adminUser(an.Token, "binh").ResetRequested {
		t.Fatal("thiếu cờ resetRequested")
	}

	// quản trị đặt mật khẩu tạm: phiên cũ của binh bị hủy, WebSocket bị đóng
	if code := e.do("POST", fmt.Sprintf("/api/admin/users/%d/password", binh.User.ID), an.Token,
		jsonBody(protocol.SetPasswordRequest{Password: "tam-12345"}), "application/json", nil); code != 204 {
		t.Fatalf("set password: %d", code)
	}
	waitClosed(t, wsBinh)
	if code := e.do("GET", "/api/me", binh.Token, nil, "", nil); code != 401 {
		t.Fatalf("token cũ sau reset: %d", code)
	}
	if _, code := e.loginPw("binh", "password-binh"); code != 401 {
		t.Fatalf("mật khẩu cũ: %d", code)
	}
	lr, code := e.loginPw("binh", "tam-12345")
	if code != 200 || !lr.User.MustChangePassword {
		t.Fatalf("login mật khẩu tạm: %d %+v", code, lr.User)
	}
	// mật khẩu tạm: chưa dùng được chức năng chat
	if code := e.do("GET", "/api/channels", lr.Token, nil, "", nil); code != 403 {
		t.Fatalf("channels khi dùng mật khẩu tạm: %d", code)
	}
	if code := e.do("POST", "/api/me/password", lr.Token,
		jsonBody(protocol.ChangePasswordRequest{OldPassword: "sai", NewPassword: "moi-12345"}), "application/json", nil); code != 400 {
		t.Fatalf("đổi mật khẩu sai mật khẩu cũ: %d", code)
	}
	var me protocol.User
	if code := e.do("POST", "/api/me/password", lr.Token,
		jsonBody(protocol.ChangePasswordRequest{OldPassword: "tam-12345", NewPassword: "moi-12345"}), "application/json", &me); code != 200 || me.MustChangePassword {
		t.Fatalf("đổi mật khẩu: %d %+v", code, me)
	}
	// phiên hiện tại được giữ và dùng được bình thường
	if code := e.do("GET", "/api/channels", lr.Token, nil, "", nil); code != 200 {
		t.Fatalf("channels sau khi đổi: %d", code)
	}
	if e.adminUser(an.Token, "binh").ResetRequested {
		t.Fatal("cờ resetRequested chưa được xoá")
	}
}

func TestGroupMembers(t *testing.T) {
	e := setup(t, 1<<20)
	an, binh, chi := e.login("an"), e.login("binh"), e.login("chi")
	wsAn, wsBinh, wsChi := e.dial(an.Token), e.dial(binh.Token), e.dial(chi.Token)

	// binh (nhân viên) tạo nhóm chỉ có mình
	var ch protocol.Channel
	if code := e.do("POST", "/api/channels", binh.Token, jsonBody(protocol.CreateChannelRequest{Name: "du-an"}), "application/json", &ch); code != 201 {
		t.Fatalf("tạo nhóm: %d", code)
	}
	if ch.CreatedBy != binh.User.ID || ch.MemberCount != 1 {
		t.Fatalf("nhóm mới: %+v", ch)
	}
	var chans []protocol.Channel
	e.do("GET", "/api/channels", chi.Token, nil, "", &chans)
	if len(chans) != 1 {
		t.Fatalf("chi không được thấy nhóm của binh: %+v", chans)
	}
	if code := e.do("GET", fmt.Sprintf("/api/channels/%d/messages", ch.ID), chi.Token, nil, "", nil); code != 403 {
		t.Fatalf("chi đọc nhóm: %d", code)
	}

	// chi (không phải người tạo) không thêm được người
	add := jsonBody(protocol.MembersRequest{UserIDs: []int64{chi.User.ID}})
	if code := e.do("POST", fmt.Sprintf("/api/channels/%d/members", ch.ID), chi.Token, add, "application/json", nil); code != 403 {
		t.Fatalf("chi thêm người: %d", code)
	}
	// binh thêm chi -> chi nhận channel.new
	var updated protocol.Channel
	if code := e.do("POST", fmt.Sprintf("/api/channels/%d/members", ch.ID), binh.Token,
		jsonBody(protocol.MembersRequest{UserIDs: []int64{chi.User.ID}}), "application/json", &updated); code != 200 || updated.MemberCount != 2 {
		t.Fatalf("binh thêm chi: %d %+v", code, updated)
	}
	var got protocol.Channel
	json.Unmarshal(waitFor(t, wsChi, protocol.EvChannelNew), &got)
	if got.ID != ch.ID {
		t.Fatalf("channel.new cho chi: %+v", got)
	}
	var members protocol.MembersRequest
	e.do("GET", fmt.Sprintf("/api/channels/%d/members", ch.ID), chi.Token, nil, "", &members)
	if len(members.UserIDs) != 2 {
		t.Fatalf("members: %+v", members)
	}

	// tin nhắn chỉ tới thành viên
	send(t, wsBinh, protocol.SendMessage{ChannelID: ch.ID, Text: "họp lúc 9h"})
	json.Unmarshal(waitFor(t, wsChi, protocol.EvMessageNew), new(protocol.Message))

	// chi không bớt được binh; quản trị (an, không phải thành viên) bớt được chi
	if code := e.do("DELETE", fmt.Sprintf("/api/channels/%d/members/%d", ch.ID, binh.User.ID), chi.Token, nil, "", nil); code != 403 {
		t.Fatalf("chi bớt binh: %d", code)
	}
	if code := e.do("DELETE", fmt.Sprintf("/api/channels/%d/members/%d", ch.ID, chi.User.ID), an.Token, nil, "", nil); code != 204 {
		t.Fatalf("an bớt chi: %d", code)
	}
	var ref protocol.ChannelRef
	json.Unmarshal(waitFor(t, wsChi, protocol.EvChannelRemoved), &ref)
	if ref.ChannelID != ch.ID {
		t.Fatalf("channel.removed: %+v", ref)
	}
	for { // sự kiện của lần thêm chi (2 người) có thể tới trước
		var mem protocol.Channel
		json.Unmarshal(waitFor(t, wsBinh, protocol.EvChannelMembers), &mem)
		if mem.ID == ch.ID && mem.MemberCount == 1 {
			break
		}
	}

	// không rời được #general
	e.do("GET", "/api/channels", binh.Token, nil, "", &chans)
	if code := e.do("DELETE", fmt.Sprintf("/api/channels/%d/members/%d", chans[0].ID, binh.User.ID), binh.Token, nil, "", nil); code != 400 {
		t.Fatalf("rời general: %d", code)
	}
	// binh tự rời nhóm của mình
	if code := e.do("DELETE", fmt.Sprintf("/api/channels/%d/members/%d", ch.ID, binh.User.ID), binh.Token, nil, "", nil); code != 204 {
		t.Fatalf("binh rời nhóm: %d", code)
	}

	// tạo nhóm kèm thành viên
	var ch2 protocol.Channel
	e.do("POST", "/api/channels", an.Token, jsonBody(protocol.CreateChannelRequest{Name: "ke-toan", MemberIDs: []int64{binh.User.ID, chi.User.ID}}), "application/json", &ch2)
	if ch2.MemberCount != 3 {
		t.Fatalf("nhóm kèm thành viên: %+v", ch2)
	}
	json.Unmarshal(waitFor(t, wsBinh, protocol.EvChannelNew), &got)
	if got.ID != ch2.ID {
		t.Fatalf("channel.new cho binh: %+v", got)
	}
	_ = wsAn
}

func TestDisableUser(t *testing.T) {
	e := setup(t, 1<<20)
	an, chi := e.login("an"), e.login("chi")
	wsChi := e.dial(chi.Token)
	var chans []protocol.Channel
	e.do("GET", "/api/channels", chi.Token, nil, "", &chans)
	send(t, wsChi, protocol.SendMessage{ChannelID: chans[0].ID, Text: "tin cũ của chi"})
	waitFor(t, wsChi, protocol.EvMessageNew)

	if code := e.do("DELETE", fmt.Sprintf("/api/admin/users/%d", chi.User.ID), an.Token, nil, "", nil); code != 204 {
		t.Fatalf("vô hiệu hoá: %d", code)
	}
	waitClosed(t, wsChi)
	if code := e.do("GET", "/api/me", chi.Token, nil, "", nil); code != 401 {
		t.Fatalf("token sau khi vô hiệu hoá: %d", code)
	}
	if _, code := e.loginPw("chi", "password-chi"); code != 403 {
		t.Fatalf("login sau khi vô hiệu hoá: %d", code)
	}
	// tin cũ còn, người gửi vẫn có tên (đánh dấu disabled)
	var hist []protocol.Message
	e.do("GET", fmt.Sprintf("/api/channels/%d/messages", chans[0].ID), an.Token, nil, "", &hist)
	if len(hist) != 1 {
		t.Fatalf("lịch sử: %+v", hist)
	}
	var users []protocol.User
	e.do("GET", "/api/users", an.Token, nil, "", &users)
	found := false
	for _, u := range users {
		if u.ID == chi.User.ID {
			found = u.Disabled
		}
	}
	if !found {
		t.Fatal("chi phải còn trong /api/users với disabled=true")
	}
	// không mở DM với người đã bị vô hiệu hoá
	if code := e.do("POST", fmt.Sprintf("/api/dm/%d", chi.User.ID), an.Token, nil, "", nil); code != 404 {
		t.Fatalf("DM với người bị vô hiệu hoá: %d", code)
	}
}
