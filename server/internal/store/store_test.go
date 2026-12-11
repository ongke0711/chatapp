package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"chatapp/shared/protocol"
)

var ctx = context.Background()

func openTest(t *testing.T) *Store {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "chat.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func mustUser(t *testing.T, st *Store, name, status string) protocol.User {
	t.Helper()
	u, err := st.CreateUser(ctx, name, name, "hash-"+name, status, false)
	if err != nil {
		t.Fatalf("CreateUser %s: %v", name, err)
	}
	return u
}

func generalID(t *testing.T, st *Store) int64 {
	t.Helper()
	id, err := st.GeneralID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func members(t *testing.T, st *Store, ch int64) []int64 {
	t.Helper()
	m, err := st.ChannelMembers(ctx, ch)
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(m)
	return m
}

// ---------- migration ----------

func TestOpenFreshDatabase(t *testing.T) {
	st := openTest(t)
	v, err := st.SchemaVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if v != LatestSchema() || v != len(migrations) {
		t.Errorf("SchemaVersion = %d, LatestSchema = %d", v, LatestSchema())
	}
	ch, err := st.Channel(ctx, generalID(t, st))
	if err != nil {
		t.Fatal(err)
	}
	if ch.Name != GeneralChannel || ch.Type != protocol.ChannelGroup || !ch.IsDefault {
		t.Errorf("kênh mặc định = %+v", ch)
	}
	if err := st.CheckIntegrity(ctx); err != nil {
		t.Error(err)
	}
}

func TestReopenDoesNotRerunMigrations(t *testing.T) {
	p := filepath.Join(t.TempDir(), "chat.db")
	for i := 0; i < 3; i++ {
		st, err := Open(p)
		if err != nil {
			t.Fatalf("lần mở %d: %v", i, err)
		}
		var rows, channels int
		st.db.QueryRow(`SELECT COUNT(*) FROM schema_version`).Scan(&rows)
		st.db.QueryRow(`SELECT COUNT(*) FROM channels`).Scan(&channels)
		st.Close()
		if rows != len(migrations) || channels != 1 {
			t.Fatalf("lần mở %d: schema_version có %d hàng, %d kênh", i, rows, channels)
		}
	}
}

// Database tạo bởi bản server chỉ có migration 1 phải lên phiên bản mới nhất mà
// giữ nguyên dữ liệu: user cũ active, #general thành kênh mặc định.
func TestUpgradeFromV1(t *testing.T) {
	p := filepath.Join(t.TempDir(), "chat.db")
	db, err := sql.Open("sqlite", "file:"+p+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE schema_version (v INTEGER NOT NULL)`,
		migrations[0],
		`INSERT INTO schema_version(v) VALUES (1)`,
		`INSERT INTO users(username, display_name, password_hash, created_at) VALUES ('cu', 'Người cũ', 'h', 1)`,
		`INSERT INTO channel_members(channel_id, user_id) VALUES (1, 1)`,
		`INSERT INTO channels(type, name, created_at) VALUES ('group', 'khac', 1)`,
		`INSERT INTO messages(channel_id, sender_id, text, created_at) VALUES (1, 1, 'tin cũ', 1000)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	db.Close()

	st, err := Open(p)
	if err != nil {
		t.Fatalf("Open (nâng cấp): %v", err)
	}
	defer st.Close()
	if v, _ := st.SchemaVersion(ctx); v != LatestSchema() {
		t.Errorf("SchemaVersion = %d", v)
	}
	u, status, hash, err := st.UserCredentials(ctx, "cu")
	if err != nil {
		t.Fatal(err)
	}
	if status != protocol.StatusActive || hash != "h" || u.IsAdmin || u.MustChangePassword || u.AvatarVer != 0 {
		t.Errorf("user cũ sau nâng cấp: %+v status=%s", u, status)
	}
	gid := generalID(t, st)
	if gid != 1 {
		t.Errorf("GeneralID = %d, muốn 1", gid)
	}
	other, err := st.Channel(ctx, 2)
	if err != nil {
		t.Fatal(err)
	}
	if other.IsDefault || other.CreatedBy != 0 {
		t.Errorf("kênh khác sau nâng cấp: %+v", other)
	}
	msgs, err := st.Messages(ctx, gid, 0, 10)
	if err != nil || len(msgs) != 1 || msgs[0].Text != "tin cũ" || msgs[0].Deleted {
		t.Errorf("tin nhắn sau nâng cấp: %+v, %v", msgs, err)
	}
}

// Migration lỗi phải được rollback hết và không ghi số phiên bản.
func TestFailedMigrationRollsBack(t *testing.T) {
	p := filepath.Join(t.TempDir(), "chat.db")
	st, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	st.Close()

	saved := migrations
	t.Cleanup(func() { migrations = saved })
	migrations = append(slices.Clip(saved),
		`CREATE TABLE chua_co (x INTEGER); INSERT INTO bang_khong_ton_tai VALUES (1);`)

	if _, err := Open(p); err == nil {
		t.Fatal("Open thành công dù migration lỗi")
	}
	migrations = saved
	st, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if v, _ := st.SchemaVersion(ctx); v != len(saved) {
		t.Errorf("SchemaVersion = %d sau migration lỗi", v)
	}
	var n int
	st.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE name = 'chua_co'`).Scan(&n)
	if n != 0 {
		t.Error("bảng của migration lỗi vẫn còn (chưa rollback)")
	}
}

func TestBackupToAndReopen(t *testing.T) {
	st := openTest(t)
	mustUser(t, st, "an", protocol.StatusActive)
	dst := filepath.Join(t.TempDir(), "snap.db")
	if err := st.BackupTo(ctx, dst); err != nil {
		t.Fatal(err)
	}
	if err := st.BackupTo(ctx, dst); err == nil {
		t.Error("BackupTo ghi đè file đã có")
	}
	snap, err := Open(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer snap.Close()
	if err := snap.CheckIntegrity(ctx); err != nil {
		t.Error(err)
	}
	if _, _, _, err := snap.UserCredentials(ctx, "an"); err != nil {
		t.Errorf("bản chụp thiếu user: %v", err)
	}

	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if err := st.Reopen(); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := st.UserCredentials(ctx, "an"); err != nil {
		t.Errorf("sau Reopen: %v", err)
	}
}

// ---------- users & sessions ----------

func TestCreateUser(t *testing.T) {
	st := openTest(t)
	gid := generalID(t, st)
	a := mustUser(t, st, "An", protocol.StatusActive)
	p := mustUser(t, st, "pend", protocol.StatusPending)
	if got := members(t, st, gid); !slices.Equal(got, []int64{a.ID}) {
		t.Errorf("#general = %v, muốn chỉ user active", got)
	}
	if _, err := st.CreateUser(ctx, "an", "x", "h", protocol.StatusActive, false); err != ErrExists {
		t.Errorf("trùng username khác hoa thường: %v", err)
	}
	users, _ := st.Users(ctx)
	if len(users) != 1 || users[0].ID != a.ID {
		t.Errorf("Users (không gồm pending) = %+v", users)
	}
	pend, _ := st.AdminPending(ctx)
	if pend.PendingUsers != 1 {
		t.Errorf("AdminPending = %+v", pend)
	}

	if err := st.ApproveUser(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	if got := members(t, st, gid); !slices.Contains(got, p.ID) {
		t.Errorf("user được duyệt chưa vào #general: %v", got)
	}
	if err := st.ApproveUser(ctx, p.ID); err != ErrNotPending {
		t.Errorf("duyệt lần 2: %v", err)
	}
	if err := st.ApproveUser(ctx, 999); err != ErrNotFound {
		t.Errorf("duyệt user không tồn tại: %v", err)
	}
}

func TestAdmins(t *testing.T) {
	st := openTest(t)
	a := mustUser(t, st, "an", protocol.StatusActive)
	if err := st.SetAdmin(ctx, "AN", true); err != nil {
		t.Fatal(err)
	}
	if err := st.SetAdmin(ctx, "khong-co", true); err != ErrNotFound {
		t.Errorf("SetAdmin user lạ: %v", err)
	}
	if n, _ := st.CountAdmins(ctx); n != 1 {
		t.Errorf("CountAdmins = %d", n)
	}
	if ids, _ := st.AdminIDs(ctx); !slices.Equal(ids, []int64{a.ID}) {
		t.Errorf("AdminIDs = %v", ids)
	}
}

func TestSessions(t *testing.T) {
	st := openTest(t)
	u := mustUser(t, st, "an", protocol.StatusActive)
	future := time.Now().Add(time.Hour)
	st.CreateSession(ctx, "s1", u.ID, future)
	st.CreateSession(ctx, "s2", u.ID, future)
	st.CreateSession(ctx, "old", u.ID, time.Now().Add(-time.Hour))

	if got, err := st.SessionUser(ctx, "s1"); err != nil || got.ID != u.ID {
		t.Errorf("SessionUser = %+v, %v", got, err)
	}
	if _, err := st.SessionUser(ctx, "old"); err != ErrNotFound {
		t.Errorf("phiên hết hạn: %v", err)
	}
	if _, err := st.SessionUser(ctx, "nope"); err != ErrNotFound {
		t.Errorf("phiên lạ: %v", err)
	}
	if err := st.PurgeExpiredSessions(ctx); err != nil {
		t.Fatal(err)
	}
	var n int
	st.db.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&n)
	if n != 2 {
		t.Errorf("còn %d phiên sau purge, muốn 2", n)
	}

	// Đổi mật khẩu giữ phiên hiện tại, hủy phiên khác, xoá yêu cầu đặt lại.
	if ok, _ := st.RequestReset(ctx, "an"); !ok {
		t.Error("RequestReset = false")
	}
	if err := st.UpdatePassword(ctx, u.ID, "moi", true, "s1"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SessionUser(ctx, "s2"); err != ErrNotFound {
		t.Errorf("phiên s2 chưa bị hủy: %v", err)
	}
	got, err := st.SessionUser(ctx, "s1")
	if err != nil || !got.MustChangePassword {
		t.Errorf("phiên s1 sau đổi mật khẩu: %+v, %v", got, err)
	}
	if h, _ := st.PasswordHash(ctx, u.ID); h != "moi" {
		t.Errorf("PasswordHash = %q", h)
	}
	if p, _ := st.AdminPending(ctx); p.ResetRequests != 0 {
		t.Errorf("yêu cầu đặt lại chưa được xoá: %+v", p)
	}
	if err := st.SetPassword(ctx, "an", "cli"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SessionUser(ctx, "s1"); err != ErrNotFound {
		t.Errorf("SetPassword phải hủy mọi phiên: %v", err)
	}
	if err := st.SetPassword(ctx, "khong-co", "x"); err != ErrNotFound {
		t.Errorf("SetPassword user lạ: %v", err)
	}
	if err := st.UpdatePassword(ctx, 999, "x", false, ""); err != ErrNotFound {
		t.Errorf("UpdatePassword user lạ: %v", err)
	}
}

func TestDeleteUser(t *testing.T) {
	st := openTest(t)
	gid := generalID(t, st)
	a := mustUser(t, st, "an", protocol.StatusActive)
	b := mustUser(t, st, "binh", protocol.StatusActive)
	p := mustUser(t, st, "pend", protocol.StatusPending)
	grp, err := st.CreateGroupChannel(ctx, "nhom", a.ID, []int64{b.ID})
	if err != nil {
		t.Fatal(err)
	}
	dm, _, err := st.GetOrCreateDM(ctx, a.ID, b.ID)
	if err != nil {
		t.Fatal(err)
	}
	st.CreateSession(ctx, "sb", b.ID, time.Now().Add(time.Hour))
	if _, err := st.CreateMessage(ctx, gid, b.ID, "tin của binh", nil); err != nil {
		t.Fatal(err)
	}

	removed, left, err := st.DeleteUser(ctx, p.ID)
	if err != nil || !removed || left != nil {
		t.Errorf("xoá user pending: %v %v %v", removed, left, err)
	}
	if _, err := st.User(ctx, p.ID); err != ErrNotFound {
		t.Errorf("user pending vẫn còn: %v", err)
	}

	removed, left, err = st.DeleteUser(ctx, b.ID)
	if err != nil || removed {
		t.Fatalf("vô hiệu hoá: %v %v", removed, err)
	}
	slices.Sort(left)
	if !slices.Equal(left, []int64{gid, grp.ID}) {
		t.Errorf("kênh rời = %v, muốn %v", left, []int64{gid, grp.ID})
	}
	if s, _ := st.UserStatus(ctx, b.ID); s != protocol.StatusDisabled {
		t.Errorf("status = %s", s)
	}
	if _, err := st.SessionUser(ctx, "sb"); err != ErrNotFound {
		t.Errorf("phiên chưa bị hủy: %v", err)
	}
	if ok, _ := st.IsMember(ctx, dm.ID, b.ID); !ok {
		t.Error("user bị vô hiệu hoá phải còn trong DM để giữ lịch sử")
	}
	if ok, _ := st.IsMember(ctx, gid, b.ID); ok {
		t.Error("user bị vô hiệu hoá vẫn trong #general")
	}
	msgs, _ := st.Messages(ctx, gid, 0, 10)
	if len(msgs) != 1 || msgs[0].SenderID != b.ID {
		t.Errorf("tin nhắn cũ phải còn: %+v", msgs)
	}
	if _, _, err := st.DeleteUser(ctx, 999); err != ErrNotFound {
		t.Errorf("xoá user lạ: %v", err)
	}
	// Tài khoản disabled không vào được kênh mới.
	if added, _ := st.AddMembers(ctx, grp.ID, []int64{b.ID}); len(added) != 0 {
		t.Errorf("thêm được user disabled: %v", added)
	}
}

// ---------- channels ----------

func TestGroupChannels(t *testing.T) {
	st := openTest(t)
	a := mustUser(t, st, "an", protocol.StatusActive)
	b := mustUser(t, st, "binh", protocol.StatusActive)
	c := mustUser(t, st, "chi", protocol.StatusActive)
	p := mustUser(t, st, "pend", protocol.StatusPending)

	ch, err := st.CreateGroupChannel(ctx, "Đội Kỹ Thuật", a.ID, []int64{b.ID, p.ID, 999})
	if err != nil {
		t.Fatal(err)
	}
	if ch.CreatedBy != a.ID || ch.MemberCount != 2 || ch.Type != protocol.ChannelGroup {
		t.Errorf("kênh mới = %+v", ch)
	}
	// So tên không phân biệt hoa thường theo Unicode (SQLite NOCASE không làm được).
	if _, err := st.CreateGroupChannel(ctx, "đội kỹ thuật", a.ID, nil); err != ErrExists {
		t.Errorf("trùng tên Unicode: %v", err)
	}
	if _, err := st.CreateGroupChannel(ctx, "GENERAL", a.ID, nil); err != ErrExists {
		t.Errorf("trùng tên #general: %v", err)
	}

	added, err := st.AddMembers(ctx, ch.ID, []int64{b.ID, c.ID, p.ID})
	if err != nil || !slices.Equal(added, []int64{c.ID}) {
		t.Errorf("AddMembers = %v, %v; muốn chỉ [%d]", added, err, c.ID)
	}
	if ok, _ := st.RemoveMember(ctx, ch.ID, c.ID); !ok {
		t.Error("RemoveMember = false")
	}
	if ok, _ := st.RemoveMember(ctx, ch.ID, c.ID); ok {
		t.Error("RemoveMember lần 2 = true")
	}

	other, _ := st.CreateGroupChannel(ctx, "khac", a.ID, nil)
	if err := st.RenameChannel(ctx, other.ID, "ĐỘI KỸ THUẬT"); err != ErrExists {
		t.Errorf("đổi trùng tên: %v", err)
	}
	if err := st.RenameChannel(ctx, ch.ID, "đội kỹ thuật"); err != nil {
		t.Errorf("đổi hoa thường tên của chính nó: %v", err)
	}
	if err := st.RenameChannel(ctx, 999, "x"); err != ErrNotFound {
		t.Errorf("đổi tên kênh lạ: %v", err)
	}
	if _, err := st.Channel(ctx, 999); err != ErrNotFound {
		t.Errorf("Channel lạ: %v", err)
	}
}

func TestDirectMessages(t *testing.T) {
	st := openTest(t)
	a := mustUser(t, st, "an", protocol.StatusActive)
	b := mustUser(t, st, "binh", protocol.StatusActive)

	dm, created, err := st.GetOrCreateDM(ctx, a.ID, b.ID)
	if err != nil || !created || dm.PeerID != b.ID {
		t.Fatalf("DM mới: %+v %v %v", dm, created, err)
	}
	again, created, err := st.GetOrCreateDM(ctx, b.ID, a.ID)
	if err != nil || created || again.ID != dm.ID || again.PeerID != a.ID {
		t.Errorf("DM theo chiều ngược: %+v %v %v", again, created, err)
	}
	self, created, err := st.GetOrCreateDM(ctx, a.ID, a.ID)
	if err != nil || !created || self.ID == dm.ID {
		t.Fatalf("DM với chính mình: %+v %v %v", self, created, err)
	}
	if got := members(t, st, self.ID); !slices.Equal(got, []int64{a.ID}) {
		t.Errorf("thành viên DM với chính mình = %v", got)
	}

	chans, err := st.Channels(ctx, a.ID)
	if err != nil {
		t.Fatal(err)
	}
	peers := map[int64]int64{}
	for _, c := range chans {
		if c.Type == protocol.ChannelDM {
			peers[c.ID] = c.PeerID
		}
	}
	if peers[dm.ID] != b.ID || peers[self.ID] != a.ID {
		t.Errorf("PeerID trong Channels = %v", peers)
	}
	if chans[0].Type != protocol.ChannelGroup || !chans[0].IsDefault {
		t.Errorf("kênh đầu tiên phải là #general: %+v", chans[0])
	}
}

// Nhiều goroutine cùng tạo DM giữa hai người chỉ được tạo một kênh.
func TestConcurrentWrites(t *testing.T) {
	st := openTest(t)
	a := mustUser(t, st, "an", protocol.StatusActive)
	b := mustUser(t, st, "binh", protocol.StatusActive)
	gid := generalID(t, st)
	var wg sync.WaitGroup
	ids := make([]int64, 20)
	errs := make([]error, 20)
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var dm protocol.Channel
			dm, _, errs[i] = st.GetOrCreateDM(ctx, a.ID, b.ID)
			ids[i] = dm.ID
			if errs[i] == nil {
				_, errs[i] = st.CreateMessage(ctx, gid, a.ID, "x", nil)
			}
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d: %v", i, err)
		}
		if ids[i] != ids[0] {
			t.Fatalf("tạo nhiều DM: %v", ids)
		}
	}
	if msgs, _ := st.Messages(ctx, gid, 0, 100); len(msgs) != 20 {
		t.Errorf("có %d tin nhắn, muốn 20", len(msgs))
	}
}

// ---------- messages & attachments ----------

func TestMessagesPagination(t *testing.T) {
	st := openTest(t)
	a := mustUser(t, st, "an", protocol.StatusActive)
	gid := generalID(t, st)
	var ids []int64
	for _, txt := range []string{"1", "2", "3", "4", "5"} {
		m, err := st.CreateMessage(ctx, gid, a.ID, txt, nil)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, m.ID)
	}
	texts := func(ms []protocol.Message) (out []string) {
		for _, m := range ms {
			out = append(out, m.Text)
		}
		return
	}
	latest, _ := st.Messages(ctx, gid, 0, 2)
	if got := texts(latest); !slices.Equal(got, []string{"4", "5"}) {
		t.Errorf("trang mới nhất = %v", got)
	}
	older, _ := st.Messages(ctx, gid, latest[0].ID, 2)
	if got := texts(older); !slices.Equal(got, []string{"2", "3"}) {
		t.Errorf("trang cũ hơn = %v", got)
	}
	oldest, _ := st.Messages(ctx, gid, ids[0], 2)
	if len(oldest) != 0 || oldest == nil {
		t.Errorf("trước tin đầu tiên = %#v, muốn slice rỗng khác nil", oldest)
	}
	m, err := st.Message(ctx, ids[2])
	if err != nil || m.Text != "3" {
		t.Errorf("Message = %+v, %v", m, err)
	}
	if _, err := st.Message(ctx, 999); err != ErrNotFound {
		t.Errorf("Message lạ: %v", err)
	}
}

func TestAttachments(t *testing.T) {
	st := openTest(t)
	a := mustUser(t, st, "an", protocol.StatusActive)
	b := mustUser(t, st, "binh", protocol.StatusActive)
	gid := generalID(t, st)

	img, _ := st.CreateAttachment(ctx, a.ID, "anh.png", 10, "image/png", "p/anh.png")
	doc, _ := st.CreateAttachment(ctx, a.ID, "bao-cao.pdf", 20, "application/pdf", "p/bao-cao.pdf")
	bs, _ := st.CreateAttachment(ctx, b.ID, "cua-binh.txt", 1, "text/plain", "p/b.txt")
	if !img.IsImage || doc.IsImage {
		t.Errorf("IsImage sai: %+v %+v", img, doc)
	}
	if f, _ := st.AttachmentFile(ctx, img.ID); f.ChannelID != 0 || f.Path != "p/anh.png" || f.UploaderID != a.ID {
		t.Errorf("file chưa gắn: %+v", f)
	}

	// Gắn file của người khác: lỗi và cả tin nhắn bị rollback.
	if _, err := st.CreateMessage(ctx, gid, a.ID, "lỗi", []int64{img.ID, bs.ID}); !errors.Is(err, ErrBadAttachment) {
		t.Fatalf("gắn file của người khác: %v", err)
	}
	if msgs, _ := st.Messages(ctx, gid, 0, 10); len(msgs) != 0 {
		t.Fatalf("tin nhắn lỗi vẫn được lưu: %+v", msgs)
	}
	if f, _ := st.AttachmentFile(ctx, img.ID); f.ChannelID != 0 {
		t.Fatal("file vẫn bị gắn sau rollback")
	}

	msg, err := st.CreateMessage(ctx, gid, a.ID, "", []int64{img.ID, doc.ID})
	if err != nil || len(msg.Attachments) != 2 {
		t.Fatalf("CreateMessage: %+v %v", msg, err)
	}
	if _, err := st.CreateMessage(ctx, gid, a.ID, "gắn lại", []int64{img.ID}); !errors.Is(err, ErrBadAttachment) {
		t.Errorf("gắn file đã dùng: %v", err)
	}
	if f, _ := st.AttachmentFile(ctx, img.ID); f.ChannelID != gid {
		t.Errorf("ChannelID của file = %d", f.ChannelID)
	}
	got, _ := st.Message(ctx, msg.ID)
	if len(got.Attachments) != 2 || got.Attachments[0].ID != img.ID {
		t.Errorf("Message trả về file = %+v", got.Attachments)
	}

	// Bỏ từng file; hết file và không có chữ thì tin thành đã xoá.
	if p, err := st.DeleteAttachment(ctx, msg.ID, img.ID); err != nil || p != "p/anh.png" {
		t.Errorf("DeleteAttachment = %q, %v", p, err)
	}
	if mi, _ := st.MessageInfo(ctx, msg.ID); mi.Deleted {
		t.Error("tin bị xoá dù còn file")
	}
	if _, err := st.DeleteAttachment(ctx, msg.ID, img.ID); err != ErrNotFound {
		t.Errorf("xoá file lần 2: %v", err)
	}
	st.DeleteAttachment(ctx, msg.ID, doc.ID)
	if mi, _ := st.MessageInfo(ctx, msg.ID); !mi.Deleted {
		t.Error("tin không còn gì phải thành đã xoá")
	}
	if _, err := st.AttachmentFile(ctx, img.ID); err != ErrNotFound {
		t.Errorf("AttachmentFile sau xoá: %v", err)
	}
}

func TestDeleteMessage(t *testing.T) {
	st := openTest(t)
	a := mustUser(t, st, "an", protocol.StatusActive)
	gid := generalID(t, st)
	f1, _ := st.CreateAttachment(ctx, a.ID, "1.txt", 1, "text/plain", "p/1")
	f2, _ := st.CreateAttachment(ctx, a.ID, "2.txt", 1, "text/plain", "p/2")
	m1, _ := st.CreateMessage(ctx, gid, a.ID, "bí mật", []int64{f1.ID, f2.ID})
	m2, _ := st.CreateMessage(ctx, gid, a.ID, "giữ lại", nil)

	paths, err := st.DeleteMessage(ctx, m1.ID)
	slices.Sort(paths)
	if err != nil || !slices.Equal(paths, []string{"p/1", "p/2"}) {
		t.Errorf("DeleteMessage = %v, %v", paths, err)
	}
	msgs, _ := st.Messages(ctx, gid, 0, 10)
	if len(msgs) != 2 || !msgs[0].Deleted || msgs[0].Text != "" || len(msgs[0].Attachments) != 0 {
		t.Errorf("tin đã xoá (giữ hàng, mất nội dung) = %+v", msgs[0])
	}
	if msgs[1].ID != m2.ID || msgs[1].Deleted {
		t.Errorf("tin khác bị ảnh hưởng: %+v", msgs[1])
	}
	if _, err := st.DeleteMessage(ctx, 999); err != ErrNotFound {
		t.Errorf("xoá tin lạ: %v", err)
	}
}

func TestAvatar(t *testing.T) {
	st := openTest(t)
	a := mustUser(t, st, "an", protocol.StatusActive)
	if _, err := st.AvatarPath(ctx, a.ID); err != ErrNotFound {
		t.Errorf("chưa có ảnh: %v", err)
	}
	old, u, err := st.SetAvatar(ctx, a.ID, "avatars/1.png")
	if err != nil || old != "" || u.AvatarVer == 0 {
		t.Fatalf("SetAvatar: %q %+v %v", old, u, err)
	}
	old, u2, _ := st.SetAvatar(ctx, a.ID, "avatars/2.png")
	if old != "avatars/1.png" || u2.AvatarVer < u.AvatarVer {
		t.Errorf("đổi ảnh: old=%q ver %d -> %d", old, u.AvatarVer, u2.AvatarVer)
	}
	if p, _ := st.AvatarPath(ctx, a.ID); p != "avatars/2.png" {
		t.Errorf("AvatarPath = %q", p)
	}
	old, u3, _ := st.SetAvatar(ctx, a.ID, "")
	if old != "avatars/2.png" || u3.AvatarVer != 0 {
		t.Errorf("gỡ ảnh: old=%q ver=%d", old, u3.AvatarVer)
	}
	if _, _, err := st.SetAvatar(ctx, 999, "x"); err != ErrNotFound {
		t.Errorf("SetAvatar user lạ: %v", err)
	}
}
