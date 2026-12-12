package backup

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"chatapp/server/internal/store"
	"chatapp/shared/protocol"
)

var ctx = context.Background()

// liveData tạo thư mục dữ liệu giống server đang chạy: chat.db có một user và một
// tin nhắn, uploads có file đính kèm trong thư mục con.
func liveData(t *testing.T, username, text string, files map[string]string) (dataDir string, st *store.Store) {
	t.Helper()
	dataDir = t.TempDir()
	st, err := store.Open(filepath.Join(dataDir, dbName))
	if err != nil {
		t.Fatal(err)
	}
	u, err := st.CreateUser(ctx, username, strings.ToUpper(username), "hash", protocol.StatusActive, true)
	if err != nil {
		t.Fatal(err)
	}
	gid, err := st.GeneralID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateMessage(ctx, gid, u.ID, text, nil); err != nil {
		t.Fatal(err)
	}
	for rel, content := range files {
		p := filepath.Join(dataDir, uploadsName, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o640); err != nil {
			t.Fatal(err)
		}
	}
	return dataDir, st
}

func writeBackup(t *testing.T, st *store.Store, dataDir string) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Write(ctx, st, filepath.Join(dataDir, uploadsName), dataDir, &buf); err != nil {
		t.Fatalf("Write: %v", err)
	}
	// Bản chụp tạm phải được dọn.
	if m, _ := filepath.Glob(filepath.Join(dataDir, ".backup-*")); len(m) != 0 {
		t.Errorf("bản chụp tạm chưa được xoá: %v", m)
	}
	zipPath := filepath.Join(t.TempDir(), "b.zip")
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o640); err != nil {
		t.Fatal(err)
	}
	return zipPath
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func firstMessage(t *testing.T, st *store.Store) string {
	t.Helper()
	gid, err := st.GeneralID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	msgs, err := st.Messages(ctx, gid, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(msgs) != 1 {
		t.Fatalf("có %d tin nhắn, muốn 1", len(msgs))
	}
	return msgs[0].Text
}

func TestFileName(t *testing.T) {
	got := FileName(time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC))
	if got != "chat-backup-20260304-050607.zip" {
		t.Errorf("FileName = %q", got)
	}
}

func TestWriteContents(t *testing.T) {
	dataDir, st := liveData(t, "an", "xin chào", map[string]string{
		"a.txt":         "tệp a",
		"avatars/1.png": "ảnh",
	})
	defer st.Close()
	zr, err := zip.OpenReader(writeBackup(t, st, dataDir))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	names := map[string]*zip.File{}
	for _, f := range zr.File {
		names[f.Name] = f
	}
	for _, n := range []string{manifestName, dbName, "uploads/a.txt", "uploads/avatars/1.png"} {
		if names[n] == nil {
			t.Errorf("thiếu %s trong zip (có %v)", n, keys(names))
		}
	}
	if f := names["uploads/a.txt"]; f != nil && f.Method != zip.Store {
		t.Errorf("uploads nên lưu thẳng (Store), có method %d", f.Method)
	}
	rc, err := names[manifestName].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	var m protocol.BackupManifest
	if err := json.NewDecoder(rc).Decode(&m); err != nil {
		t.Fatal(err)
	}
	if m.App != appName || m.SchemaVersion != store.LatestSchema() || m.CreatedAt.IsZero() {
		t.Errorf("manifest = %+v", m)
	}
}

func keys(m map[string]*zip.File) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestWriteWithoutUploadsDir(t *testing.T) {
	dataDir, st := liveData(t, "an", "x", nil)
	defer st.Close()
	zr, err := zip.OpenReader(writeBackup(t, st, dataDir))
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	if len(zr.File) != 2 {
		t.Errorf("zip có %d mục, muốn 2 (manifest + db)", len(zr.File))
	}
}

// Sao lưu dữ liệu A, phục hồi lên máy chủ đang có dữ liệu B: dữ liệu B được thay
// bằng A, B được giữ trong before-restore-*, và Undo đưa B trở lại.
func TestRoundTripReplacesLiveData(t *testing.T) {
	srcDir, src := liveData(t, "an", "tin từ bản sao lưu", map[string]string{"x/file.txt": "nội dung A"})
	zipPath := writeBackup(t, src, srcDir)
	src.Close()

	dataDir, live := liveData(t, "binh", "tin đang chạy", map[string]string{"old.txt": "nội dung B"})

	staging := filepath.Join(dataDir, ".restore-staging")
	m, err := Stage(ctx, zipPath, staging)
	if err != nil {
		t.Fatalf("Stage: %v", err)
	}
	if m.App != appName || m.SchemaVersion != store.LatestSchema() {
		t.Errorf("manifest = %+v", m)
	}
	// Stage không được đụng vào dữ liệu đang chạy.
	if got := firstMessage(t, live); got != "tin đang chạy" {
		t.Fatalf("dữ liệu đang chạy bị đổi khi Stage: %q", got)
	}

	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	old, err := Swap(dataDir, staging)
	if err != nil {
		t.Fatalf("Swap: %v", err)
	}
	if _, err := os.Stat(staging); !os.IsNotExist(err) {
		t.Errorf("staging chưa được xoá: %v", err)
	}
	if err := live.Reopen(); err != nil {
		t.Fatalf("Reopen: %v", err)
	}
	if got := firstMessage(t, live); got != "tin từ bản sao lưu" {
		t.Errorf("sau phục hồi tin nhắn = %q", got)
	}
	if _, _, _, err := live.UserCredentials(ctx, "an"); err != nil {
		t.Errorf("user từ bản sao lưu không có: %v", err)
	}
	if _, _, _, err := live.UserCredentials(ctx, "binh"); err != store.ErrNotFound {
		t.Errorf("user cũ vẫn còn: %v", err)
	}
	if got := readFile(t, filepath.Join(dataDir, uploadsName, "x", "file.txt")); got != "nội dung A" {
		t.Errorf("uploads sau phục hồi = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dataDir, uploadsName, "old.txt")); !os.IsNotExist(err) {
		t.Errorf("file cũ vẫn còn trong uploads: %v", err)
	}
	// Dữ liệu cũ được giữ nguyên trong old.
	if filepath.Dir(old) != dataDir || !strings.HasPrefix(filepath.Base(old), "before-restore-") {
		t.Errorf("old = %q", old)
	}
	if got := readFile(t, filepath.Join(old, uploadsName, "old.txt")); got != "nội dung B" {
		t.Errorf("uploads cũ = %q", got)
	}
	if _, err := os.Stat(filepath.Join(old, dbName)); err != nil {
		t.Errorf("chat.db cũ không được giữ: %v", err)
	}

	// Undo: quay về dữ liệu B.
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	if err := Undo(dataDir, old); err != nil {
		t.Fatalf("Undo: %v", err)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("thư mục old chưa được xoá sau Undo: %v", err)
	}
	if err := live.Reopen(); err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if got := firstMessage(t, live); got != "tin đang chạy" {
		t.Errorf("sau Undo tin nhắn = %q", got)
	}
	if got := readFile(t, filepath.Join(dataDir, uploadsName, "old.txt")); got != "nội dung B" {
		t.Errorf("uploads sau Undo = %q", got)
	}
}

// Lỗi giữa chừng khi Swap (ở đây: staging thiếu uploads) phải để dữ liệu cũ nguyên chỗ.
func TestSwapFailureKeepsLiveData(t *testing.T) {
	srcDir, src := liveData(t, "an", "mới", nil)
	zipPath := writeBackup(t, src, srcDir)
	src.Close()

	dataDir, live := liveData(t, "binh", "cũ", map[string]string{"keep.txt": "giữ"})
	staging := filepath.Join(t.TempDir(), "staging")
	if _, err := Stage(ctx, zipPath, staging); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Join(staging, uploadsName)); err != nil {
		t.Fatal(err)
	}
	live.Close()
	if _, err := Swap(dataDir, staging); err == nil {
		t.Fatal("Swap thành công dù staging thiếu uploads")
	}
	if err := live.Reopen(); err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if got := firstMessage(t, live); got != "cũ" {
		t.Errorf("dữ liệu đang chạy bị đổi sau Swap lỗi: %q", got)
	}
	if got := readFile(t, filepath.Join(dataDir, uploadsName, "keep.txt")); got != "giữ" {
		t.Errorf("uploads bị đổi sau Swap lỗi: %q", got)
	}
}

// Phục hồi vào thư mục chưa có dữ liệu (máy chủ mới cài).
func TestSwapIntoEmptyDataDir(t *testing.T) {
	srcDir, src := liveData(t, "an", "mới", map[string]string{"f": "1"})
	zipPath := writeBackup(t, src, srcDir)
	src.Close()

	dataDir := t.TempDir()
	staging := filepath.Join(dataDir, ".staging")
	if _, err := Stage(ctx, zipPath, staging); err != nil {
		t.Fatal(err)
	}
	if _, err := Swap(dataDir, staging); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(filepath.Join(dataDir, dbName))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if got := firstMessage(t, st); got != "mới" {
		t.Errorf("tin nhắn = %q", got)
	}
}

type entry struct{ name, body string }

func makeZip(t *testing.T, entries ...entry) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.zip")
	f, err := os.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	for _, e := range entries {
		w, err := zw.Create(e.name)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(e.body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	f.Close()
	return p
}

func manifest(v int) entry {
	b, _ := json.Marshal(protocol.BackupManifest{App: appName, SchemaVersion: v, CreatedAt: time.Now()})
	return entry{manifestName, string(b)}
}

func validDB(t *testing.T) entry {
	t.Helper()
	p := filepath.Join(t.TempDir(), "src.db")
	st, err := store.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	snap := filepath.Join(t.TempDir(), "snap.db")
	if err := st.BackupTo(ctx, snap); err != nil {
		t.Fatal(err)
	}
	st.Close()
	return entry{dbName, readFile(t, snap)}
}

func TestStageRejects(t *testing.T) {
	db := validDB(t)
	notZip := filepath.Join(t.TempDir(), "a.zip")
	os.WriteFile(notZip, []byte("không phải zip"), 0o640)

	cases := []struct {
		name, zip, want string
	}{
		{"không phải zip", notZip, "không phải zip"},
		{"thiếu manifest", makeZip(t, db), "thiếu manifest"},
		{"manifest hỏng", makeZip(t, entry{manifestName, "{"}, db), "manifest.json không hợp lệ"},
		{"app khác", makeZip(t, entry{manifestName, `{"app":"khac"}`}, db), "không phải file sao lưu"},
		{"thiếu db", makeZip(t, manifest(1)), "thiếu chat.db"},
		{"schema mới hơn", makeZip(t, manifest(store.LatestSchema()+1), db), "phiên bản máy chủ mới hơn"},
		{"db hỏng", makeZip(t, manifest(1), entry{dbName, strings.Repeat("rác", 2000)}), "database trong file sao lưu bị lỗi"},
		{"đường dẫn ..", makeZip(t, manifest(1), db, entry{"uploads/../../evil", "x"}), "đường dẫn không hợp lệ"},
		{"đường dẫn tuyệt đối", makeZip(t, manifest(1), db, entry{"/etc/evil", "x"}), "đường dẫn không hợp lệ"},
		{"thoát ra ngoài", makeZip(t, manifest(1), db, entry{"../evil", "x"}), "đường dẫn không hợp lệ"},
		{"dấu gạch ngược", makeZip(t, manifest(1), db, entry{`uploads\..\..\evil`, "x"}), "đường dẫn không hợp lệ"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			parent := t.TempDir()
			_, err := Stage(ctx, c.zip, filepath.Join(parent, "staging"))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, muốn chứa %q", err, c.want)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(parent), "evil")); err == nil {
				t.Fatal("file bị giải nén ra ngoài staging")
			}
		})
	}
}

func TestStageIgnoresUnknownEntries(t *testing.T) {
	staging := filepath.Join(t.TempDir(), "s")
	zipPath := makeZip(t, manifest(store.LatestSchema()), validDB(t),
		entry{"readme.txt", "x"}, entry{"uploads/", ""}, entry{"uploads/a/b.txt", "b"})
	if _, err := Stage(ctx, zipPath, staging); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(staging, "readme.txt")); !os.IsNotExist(err) {
		t.Errorf("file lạ bị giải nén: %v", err)
	}
	if got := readFile(t, filepath.Join(staging, uploadsName, "a", "b.txt")); got != "b" {
		t.Errorf("uploads/a/b.txt = %q", got)
	}
}

// Bản sao lưu không có uploads vẫn phải có thư mục uploads rỗng để Swap đặt vào.
func TestStageCreatesEmptyUploads(t *testing.T) {
	staging := filepath.Join(t.TempDir(), "s")
	if _, err := Stage(ctx, makeZip(t, manifest(store.LatestSchema()), validDB(t)), staging); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(staging, uploadsName)); err != nil || !fi.IsDir() {
		t.Errorf("staging/uploads: %v", err)
	}
}

// Hai lần phục hồi trong cùng một giây phải giữ riêng dữ liệu cũ của từng lần,
// để lần nào cũng Undo được.
func TestTwoSwapsInSameSecondKeepBothOldData(t *testing.T) {
	var zips []string
	for _, txt := range []string{"bản 1", "bản 2"} {
		dir, st := liveData(t, "an", txt, nil)
		zips = append(zips, writeBackup(t, st, dir))
		st.Close()
	}
	dataDir, live := liveData(t, "binh", "gốc", map[string]string{"goc.txt": "gốc"})
	live.Close()

	var olds []string
	for i, z := range zips {
		staging := filepath.Join(dataDir, ".staging")
		if _, err := Stage(ctx, z, staging); err != nil {
			t.Fatal(err)
		}
		old, err := Swap(dataDir, staging)
		if err != nil {
			t.Fatalf("Swap lần %d: %v", i+1, err)
		}
		olds = append(olds, old)
	}
	if olds[0] == olds[1] {
		t.Fatalf("hai lần phục hồi dùng chung thư mục %s", olds[0])
	}
	// Undo theo thứ tự ngược phải đưa về dữ liệu gốc.
	for i := len(olds) - 1; i >= 0; i-- {
		if err := Undo(dataDir, olds[i]); err != nil {
			t.Fatalf("Undo lần %d: %v", i+1, err)
		}
	}
	if err := live.Reopen(); err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	if got := firstMessage(t, live); got != "gốc" {
		t.Errorf("sau khi Undo hết, tin nhắn = %q", got)
	}
	if got := readFile(t, filepath.Join(dataDir, uploadsName, "goc.txt")); got != "gốc" {
		t.Errorf("uploads sau khi Undo hết = %q", got)
	}
}
