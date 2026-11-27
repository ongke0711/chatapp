package api

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"chatapp/server/internal/auth"
	"chatapp/server/internal/backup"
)

// maxRestoreUpload giới hạn dung lượng file sao lưu tải lên để phục hồi.
const maxRestoreUpload int64 = 50 << 30

type releaseKey struct{}

// gateMiddleware: mọi request giữ khoá đọc trong lúc chạy để việc phục hồi dữ liệu
// (giữ khoá ghi) không đóng database giữa chừng. Riêng /ws (sống lâu) nhả khoá
// ngay sau khi xác thực xong; từng gói tin WebSocket tự lấy khoá đọc.
func (s *Server) gateMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.gate.RLock()
		var once sync.Once
		release := func() { once.Do(s.gate.RUnlock) }
		defer release()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), releaseKey{}, release)))
	})
}

func releaseGate(r *http.Request) {
	if f, ok := r.Context().Value(releaseKey{}).(func()); ok {
		f()
	}
}

// WithStore chạy f trong khi giữ khoá đọc (dùng cho tác vụ nền ngoài request).
func (s *Server) WithStore(f func()) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	f()
}

func (s *Server) adminBackup(w http.ResponseWriter, r *http.Request) {
	name := backup.FileName(time.Now())
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", contentDisposition("attachment", name))
	w.Header().Set("Cache-Control", "no-store")
	if err := backup.Write(r.Context(), s.Store, s.UploadDir, s.DataDir, w); err != nil {
		// Header đã gửi; client nhận zip hỏng và báo lỗi khi kiểm tra.
		slog.Error("sao lưu", "err", err)
		return
	}
	slog.Info("đã sao lưu dữ liệu", "by", auth.UserFrom(r.Context()).Username)
}

func (s *Server) adminRestore(w http.ResponseWriter, r *http.Request) {
	me := auth.UserFrom(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, maxRestoreUpload)
	mr, err := r.MultipartReader()
	if err != nil {
		writeErr(w, http.StatusBadRequest, "cần multipart/form-data")
		return
	}
	var zipPath string
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			writeErr(w, http.StatusBadRequest, "tải file sao lưu bị gián đoạn")
			return
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		zipPath = filepath.Join(s.DataDir, ".restore-"+randomID()+".zip")
		f, err := os.OpenFile(zipPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o640)
		if err != nil {
			s.internal(w, r, err)
			return
		}
		_, err = io.Copy(f, part)
		f.Close()
		part.Close()
		if err != nil {
			os.Remove(zipPath)
			writeErr(w, http.StatusBadRequest, "tải file sao lưu bị gián đoạn")
			return
		}
		break
	}
	if zipPath == "" {
		writeErr(w, http.StatusBadRequest, "thiếu field \"file\"")
		return
	}
	defer os.Remove(zipPath)

	staging := filepath.Join(s.DataDir, ".restore-staging-"+randomID())
	defer os.RemoveAll(staging)
	m, err := backup.Stage(r.Context(), zipPath, staging)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}

	// Nhả khoá đọc của request này rồi giữ khoá ghi: chờ mọi request khác xong.
	releaseGate(r)
	old, err := s.swapData(staging)
	if err != nil {
		slog.Error("phục hồi", "err", err)
		writeErr(w, http.StatusInternalServerError, "phục hồi thất bại, dữ liệu cũ được giữ nguyên: "+err.Error())
		return
	}
	slog.Info("đã phục hồi dữ liệu", "by", me.Username, "backupAt", m.CreatedAt, "oldData", old)
	s.Hub.DisconnectAll("máy chủ vừa phục hồi dữ liệu")
	writeJSON(w, http.StatusOK, map[string]any{
		"backupCreatedAt": m.CreatedAt,
		"previousDataDir": old,
	})
}

// swapData đóng database, thay dữ liệu bằng staging rồi mở lại. Lỗi thì quay về dữ liệu cũ.
func (s *Server) swapData(staging string) (string, error) {
	s.gate.Lock()
	defer s.gate.Unlock()
	if err := s.Store.Close(); err != nil {
		return "", fmt.Errorf("đóng database: %w", err)
	}
	old, err := backup.Swap(s.DataDir, staging)
	if err != nil {
		return "", errors.Join(err, s.Store.Reopen())
	}
	if err := s.Store.Reopen(); err != nil {
		s.Store.Close()
		return "", errors.Join(err, backup.Undo(s.DataDir, old), s.Store.Reopen())
	}
	return old, nil
}
