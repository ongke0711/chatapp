package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"chatapp/server/internal/auth"
	"chatapp/server/internal/store"
	"chatapp/shared/protocol"
)

// canManage: người tạo nhóm hoặc quản trị được thêm/bớt thành viên.
// Kênh mặc định luôn gồm mọi người nên không ai quản lý thủ công.
func canManage(ch protocol.Channel, u protocol.User) bool {
	if ch.Type != protocol.ChannelGroup || ch.IsDefault {
		return false
	}
	return u.IsAdmin || (ch.CreatedBy != 0 && ch.CreatedBy == u.ID)
}

// groupChannel đọc kênh nhóm theo path {id}; ghi lỗi và trả ok=false nếu không hợp lệ.
func (s *Server) groupChannel(w http.ResponseWriter, r *http.Request) (protocol.Channel, bool) {
	id, ok := pathID(r, "id")
	if !ok {
		writeErr(w, http.StatusBadRequest, "id kênh không hợp lệ")
		return protocol.Channel{}, false
	}
	ch, err := s.Store.Channel(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "không tìm thấy kênh")
		return ch, false
	}
	if err != nil {
		s.internal(w, r, err)
		return ch, false
	}
	return ch, true
}

// announceMembers gửi channel.members (kèm số thành viên mới) cho thành viên kênh.
func (s *Server) announceMembers(ctx context.Context, channelID int64) {
	ch, err := s.Store.Channel(ctx, channelID)
	if err != nil {
		slog.Error("channel", "err", err)
		return
	}
	members, err := s.Store.ChannelMembers(ctx, channelID)
	if err != nil {
		slog.Error("members", "err", err)
		return
	}
	s.Hub.SendTo(members, protocol.EvChannelMembers, ch)
}

func (s *Server) listMembers(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.groupChannel(w, r)
	if !ok || !s.requireMember(w, r, ch.ID) {
		return
	}
	ids, err := s.Store.ChannelMembers(r.Context(), ch.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, protocol.MembersRequest{UserIDs: ids})
}

func (s *Server) addMembers(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.groupChannel(w, r)
	if !ok {
		return
	}
	if !canManage(ch, auth.UserFrom(r.Context())) {
		writeErr(w, http.StatusForbidden, "chỉ người tạo nhóm hoặc quản trị được thêm người")
		return
	}
	var req protocol.MembersRequest
	if !decode(w, r, &req) {
		return
	}
	if len(req.UserIDs) == 0 || len(req.UserIDs) > 500 {
		writeErr(w, http.StatusBadRequest, "danh sách người cần thêm không hợp lệ")
		return
	}
	added, err := s.Store.AddMembers(r.Context(), ch.ID, req.UserIDs)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	updated, err := s.Store.Channel(r.Context(), ch.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if len(added) > 0 {
		s.Hub.SendTo(added, protocol.EvChannelNew, updated)
		s.announceMembers(r.Context(), ch.ID)
	}
	writeJSON(w, http.StatusOK, updated)
}

// removeMember: người quản lý bớt người khác, hoặc thành viên tự rời nhóm.
func (s *Server) removeMember(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.groupChannel(w, r)
	if !ok {
		return
	}
	userID, ok := pathID(r, "userId")
	if !ok {
		writeErr(w, http.StatusBadRequest, "userId không hợp lệ")
		return
	}
	me := auth.UserFrom(r.Context())
	if ch.Type != protocol.ChannelGroup || ch.IsDefault {
		writeErr(w, http.StatusBadRequest, "không thể rời hoặc bớt người khỏi kênh này")
		return
	}
	if userID != me.ID && !canManage(ch, me) {
		writeErr(w, http.StatusForbidden, "chỉ người tạo nhóm hoặc quản trị được bớt người")
		return
	}
	removed, err := s.Store.RemoveMember(r.Context(), ch.ID, userID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	if !removed {
		writeErr(w, http.StatusNotFound, "người này không thuộc nhóm")
		return
	}
	s.Hub.SendTo([]int64{userID}, protocol.EvChannelRemoved, protocol.ChannelRef{ChannelID: ch.ID})
	s.announceMembers(r.Context(), ch.ID)
	w.WriteHeader(http.StatusNoContent)
}

// renameChannel: quản trị đổi tên mọi nhóm (kể cả kênh mặc định); người tạo nhóm đổi tên nhóm của mình.
func (s *Server) renameChannel(w http.ResponseWriter, r *http.Request) {
	ch, ok := s.groupChannel(w, r)
	if !ok {
		return
	}
	me := auth.UserFrom(r.Context())
	if ch.Type != protocol.ChannelGroup {
		writeErr(w, http.StatusBadRequest, "chỉ đổi tên được kênh nhóm")
		return
	}
	if !me.IsAdmin && (ch.IsDefault || ch.CreatedBy == 0 || ch.CreatedBy != me.ID) {
		writeErr(w, http.StatusForbidden, "chỉ quản trị hoặc người tạo nhóm được đổi tên")
		return
	}
	var req protocol.RenameChannelRequest
	if !decode(w, r, &req) {
		return
	}
	name, ok := normalizeChannelName(req.Name)
	if !ok {
		writeErr(w, http.StatusBadRequest, channelNameRule)
		return
	}
	if err := s.Store.RenameChannel(r.Context(), ch.ID, name); errors.Is(err, store.ErrExists) {
		writeErr(w, http.StatusConflict, "đã có nhóm tên này")
		return
	} else if err != nil {
		s.internal(w, r, err)
		return
	}
	updated, err := s.Store.Channel(r.Context(), ch.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	members, err := s.Store.ChannelMembers(r.Context(), ch.ID)
	if err != nil {
		s.internal(w, r, err)
		return
	}
	s.Hub.SendTo(members, protocol.EvChannelUpdated, updated)
	writeJSON(w, http.StatusOK, updated)
}
