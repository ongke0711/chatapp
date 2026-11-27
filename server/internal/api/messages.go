package api

import (
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"chatapp/server/internal/auth"
	"chatapp/server/internal/store"
	"chatapp/shared/protocol"
)

// canDelete: người gửi xoá được tin của mình trong protocol.DeleteWindow; quản trị xoá được mọi lúc.
// Trả về thông báo lỗi rỗng nếu được phép.
func canDelete(mi store.MessageInfo, me protocol.User, now time.Time) (int, string) {
	if me.IsAdmin {
		return 0, ""
	}
	if mi.SenderID != me.ID {
		return http.StatusForbidden, "chỉ xoá được tin nhắn của chính bạn"
	}
	if now.Sub(mi.CreatedAt) >= protocol.DeleteWindow {
		return http.StatusForbidden, "chỉ xoá được tin nhắn gửi trong vòng 60 phút"
	}
	return 0, ""
}

// loadDeletable đọc tin nhắn theo path {id} và kiểm tra quyền xoá.
func (s *Server) loadDeletable(w http.ResponseWriter, r *http.Request) (store.MessageInfo, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "id tin nhắn không hợp lệ")
		return store.MessageInfo{}, false
	}
	mi, err := s.Store.MessageInfo(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "không tìm thấy tin nhắn")
		return mi, false
	}
	if err != nil {
		s.internal(w, r, err)
		return mi, false
	}
	me := auth.UserFrom(r.Context())
	if !me.IsAdmin && !s.requireMember(w, r, mi.ChannelID) {
		return mi, false
	}
	if mi.Deleted {
		writeErr(w, http.StatusGone, "tin nhắn đã bị xoá")
		return mi, false
	}
	if code, msg := canDelete(mi, me, time.Now()); code != 0 {
		writeErr(w, code, msg)
		return mi, false
	}
	return mi, true
}

func (s *Server) removeFiles(paths ...string) {
	for _, p := range paths {
		if p == "" {
			continue
		}
		if err := os.Remove(filepath.Join(s.UploadDir, filepath.FromSlash(p))); err != nil && !errors.Is(err, os.ErrNotExist) {
			slog.Error("xoá file", "path", p, "err", err)
		}
	}
}

// announceMessage gửi bản mới của tin nhắn cho thành viên kênh.
func (s *Server) announceMessage(w http.ResponseWriter, r *http.Request, id int64) {
	msg, err := s.Store.Message(r.Context(), id)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	members, err := s.Store.ChannelMembers(r.Context(), msg.ChannelID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.Hub.SendTo(members, protocol.EvMessageUpdated, msg)
	writeJSON(w, http.StatusOK, msg)
}

func (s *Server) deleteMessage(w http.ResponseWriter, r *http.Request) {
	mi, ok := s.loadDeletable(w, r)
	if !ok {
		return
	}
	paths, err := s.Store.DeleteMessage(r.Context(), mi.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.removeFiles(paths...)
	slog.Info("xoá tin nhắn", "id", mi.ID, "by", auth.UserFrom(r.Context()).Username)
	s.announceMessage(w, r, mi.ID)
}

func (s *Server) deleteAttachment(w http.ResponseWriter, r *http.Request) {
	mi, ok := s.loadDeletable(w, r)
	if !ok {
		return
	}
	attID, ok := pathID(r, "attId")
	if !ok {
		writeErr(w, http.StatusBadRequest, "id file không hợp lệ")
		return
	}
	path, err := s.Store.DeleteAttachment(r.Context(), mi.ID, attID)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "không tìm thấy file trong tin nhắn")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.removeFiles(path)
	s.announceMessage(w, r, mi.ID)
}
