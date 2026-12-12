// Package backup tạo và phục hồi bản sao lưu dữ liệu chat-server.
//
// File sao lưu là zip gồm:
//
//	manifest.json   thông tin bản sao lưu (protocol.BackupManifest)
//	chat.db         bản chụp database (VACUUM INTO, nhất quán dù server đang chạy)
//	uploads/...     file đính kèm và ảnh đại diện
package backup

import (
	"archive/zip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"chatapp/server/internal/store"
	"chatapp/shared/protocol"
)

const (
	appName      = "chatapp"
	dbName       = "chat.db"
	uploadsName  = "uploads"
	manifestName = "manifest.json"
)

// FileName gợi ý tên file sao lưu.
func FileName(t time.Time) string {
	return "chat-backup-" + t.Format("20060102-150405") + ".zip"
}

// Write ghi bản sao lưu ra w. tmpDir dùng để chứa bản chụp database tạm thời.
func Write(ctx context.Context, st *store.Store, uploadDir, tmpDir string, w io.Writer) error {
	v, err := st.SchemaVersion(ctx)
	if err != nil {
		return err
	}
	snap := filepath.Join(tmpDir, fmt.Sprintf(".backup-%d.db", time.Now().UnixNano()))
	if err := st.BackupTo(ctx, snap); err != nil {
		return fmt.Errorf("chụp database: %w", err)
	}
	defer os.Remove(snap)

	zw := zip.NewWriter(w)
	m, _ := json.MarshalIndent(protocol.BackupManifest{App: appName, SchemaVersion: v, CreatedAt: time.Now().UTC()}, "", "  ")
	if err := writeEntry(zw, manifestName, strings.NewReader(string(m)), time.Now()); err != nil {
		return err
	}
	if err := addFile(zw, dbName, snap); err != nil {
		return err
	}
	err = filepath.WalkDir(uploadDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(uploadDir, p)
		if err != nil {
			return err
		}
		return addFile(zw, path.Join(uploadsName, filepath.ToSlash(rel)), p)
	})
	if err != nil {
		return err
	}
	return zw.Close()
}

func addFile(zw *zip.Writer, name, src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	return writeEntry(zw, name, f, st.ModTime())
}

func writeEntry(zw *zip.Writer, name string, r io.Reader, mod time.Time) error {
	method := zip.Deflate
	if strings.HasPrefix(name, uploadsName+"/") {
		method = zip.Store // ảnh, zip, office... đã nén sẵn; lưu thẳng cho nhanh
	}
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: method, Modified: mod})
	if err != nil {
		return err
	}
	_, err = io.Copy(w, r)
	return err
}

// Stage giải nén và kiểm tra file sao lưu vào thư mục staging (tạo mới).
func Stage(ctx context.Context, zipPath, staging string) (protocol.BackupManifest, error) {
	var m protocol.BackupManifest
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return m, errors.New("file sao lưu không hợp lệ (không phải zip)")
	}
	defer zr.Close()
	if err := os.MkdirAll(staging, 0o750); err != nil {
		return m, err
	}
	hasDB := false
	for _, f := range zr.File {
		name := f.Name
		if strings.HasSuffix(name, "/") {
			continue
		}
		clean := path.Clean(name)
		if clean != name || strings.HasPrefix(clean, "/") || strings.HasPrefix(clean, "../") || strings.Contains(clean, "\\") {
			return m, fmt.Errorf("đường dẫn không hợp lệ trong file sao lưu: %q", name)
		}
		switch {
		case clean == manifestName:
			rc, err := f.Open()
			if err != nil {
				return m, err
			}
			err = json.NewDecoder(io.LimitReader(rc, 64<<10)).Decode(&m)
			rc.Close()
			if err != nil {
				return m, errors.New("manifest.json không hợp lệ")
			}
			continue
		case clean == dbName:
			hasDB = true
		case strings.HasPrefix(clean, uploadsName+"/"):
		default:
			continue // bỏ qua file lạ
		}
		if err := extract(f, filepath.Join(staging, filepath.FromSlash(clean))); err != nil {
			return m, err
		}
		if ctx.Err() != nil {
			return m, ctx.Err()
		}
	}
	if m.App != appName {
		return m, errors.New("không phải file sao lưu của Chat nội bộ (thiếu manifest.json)")
	}
	if !hasDB {
		return m, errors.New("file sao lưu thiếu chat.db")
	}
	if m.SchemaVersion > store.LatestSchema() {
		return m, errors.New("file sao lưu được tạo bởi phiên bản máy chủ mới hơn; hãy cập nhật máy chủ trước")
	}
	// Mở thử (chạy migration nếu bản sao lưu cũ hơn) và kiểm tra toàn vẹn.
	st, err := store.Open(filepath.Join(staging, dbName))
	if err != nil {
		return m, fmt.Errorf("database trong file sao lưu bị lỗi: %w", err)
	}
	err = st.CheckIntegrity(ctx)
	st.Close()
	if err != nil {
		return m, err
	}
	if err := os.MkdirAll(filepath.Join(staging, uploadsName), 0o750); err != nil {
		return m, err
	}
	return m, nil
}

func extract(f *zip.File, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
		return err
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// dataFiles là các mục trong thư mục dữ liệu được thay khi phục hồi.
var dataFiles = []string{dbName, dbName + "-wal", dbName + "-shm", uploadsName}

// Swap thay dữ liệu hiện tại trong dataDir bằng dữ liệu đã giải nén ở staging.
// Dữ liệu cũ được chuyển vào dataDir/before-restore-<thời gian>/ (trả về đường dẫn).
// Database phải đang đóng. Nếu lỗi giữa chừng, dữ liệu cũ được đặt lại chỗ cũ.
func Swap(dataDir, staging string) (string, error) {
	old, err := newOldDir(dataDir)
	if err != nil {
		return "", err
	}
	var moved []string
	undo := func() {
		for _, n := range moved {
			os.RemoveAll(filepath.Join(dataDir, n))
			os.Rename(filepath.Join(old, n), filepath.Join(dataDir, n))
		}
	}
	for _, n := range dataFiles {
		src := filepath.Join(dataDir, n)
		if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := os.Rename(src, filepath.Join(old, n)); err != nil {
			undo()
			return "", fmt.Errorf("chuyển dữ liệu cũ: %w", err)
		}
		moved = append(moved, n)
	}
	for _, n := range []string{dbName, uploadsName} {
		if err := os.Rename(filepath.Join(staging, n), filepath.Join(dataDir, n)); err != nil {
			undo()
			return "", fmt.Errorf("đặt dữ liệu mới: %w", err)
		}
	}
	os.RemoveAll(staging)
	return old, nil
}

// newOldDir tạo thư mục mới dataDir/before-restore-<thời gian>[-n]. Tên luôn mới để
// hai lần phục hồi trong cùng một giây không ghi đè dữ liệu cũ của nhau.
func newOldDir(dataDir string) (string, error) {
	if err := os.MkdirAll(dataDir, 0o750); err != nil {
		return "", err
	}
	base := filepath.Join(dataDir, "before-restore-"+time.Now().Format("20060102-150405"))
	old := base
	for i := 2; ; i++ {
		err := os.Mkdir(old, 0o750)
		if err == nil {
			return old, nil
		}
		if !errors.Is(err, fs.ErrExist) || i > 1000 {
			return "", err
		}
		old = fmt.Sprintf("%s-%d", base, i)
	}
}

// Undo đưa dữ liệu trong thư mục old (do Swap tạo) trở lại dataDir.
func Undo(dataDir, old string) error {
	for _, n := range dataFiles {
		os.RemoveAll(filepath.Join(dataDir, n))
	}
	for _, n := range dataFiles {
		src := filepath.Join(old, n)
		if _, err := os.Stat(src); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err := os.Rename(src, filepath.Join(dataDir, n)); err != nil {
			return err
		}
	}
	return os.Remove(old)
}
