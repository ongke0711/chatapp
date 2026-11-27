package api

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"chatapp/server/internal/auth"
	"chatapp/server/internal/store"
	"chatapp/shared/protocol"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

// avatarDir là thư mục con trong uploads chứa ảnh đại diện.
const avatarDir = "avatars"

// makeAvatar giải mã ảnh, cắt vuông ở giữa và thu về protocol.AvatarSize, mã hoá PNG.
func makeAvatar(r io.ReadSeeker) ([]byte, error) {
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return nil, errors.New("không đọc được ảnh (hỗ trợ PNG, JPEG, GIF, WebP)")
	}
	if cfg.Width*cfg.Height > 40_000_000 {
		return nil, errors.New("ảnh quá lớn")
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	src, _, err := image.Decode(r)
	if err != nil {
		return nil, errors.New("không đọc được ảnh (hỗ trợ PNG, JPEG, GIF, WebP)")
	}
	b := src.Bounds()
	side := min(b.Dx(), b.Dy())
	crop := image.Rect(0, 0, side, side).Add(image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2))
	out := min(side, protocol.AvatarSize)
	dst := image.NewRGBA(image.Rect(0, 0, out, out))
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, crop, draw.Src, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (s *Server) uploadAvatar(w http.ResponseWriter, r *http.Request) {
	me := auth.UserFrom(r.Context())
	r.Body = http.MaxBytesReader(w, r.Body, protocol.MaxAvatarUpload+1<<20)
	f, _, err := r.FormFile("file")
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeErr(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("ảnh tối đa %d MB", protocol.MaxAvatarUpload>>20))
			return
		}
		writeErr(w, http.StatusBadRequest, "thiếu field \"file\"")
		return
	}
	defer f.Close()
	data, err := makeAvatar(f)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	rel := filepath.ToSlash(filepath.Join(avatarDir, fmt.Sprintf("%d-%d.png", me.ID, time.Now().UnixNano())))
	full := filepath.Join(s.UploadDir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		s.internal(w, r, err)
		return
	}
	if err := os.WriteFile(full, data, 0o640); err != nil {
		s.internal(w, r, err)
		return
	}
	s.saveAvatar(w, r, me.ID, rel)
}

func (s *Server) deleteAvatar(w http.ResponseWriter, r *http.Request) {
	s.saveAvatar(w, r, auth.UserFrom(r.Context()).ID, "")
}

func (s *Server) saveAvatar(w http.ResponseWriter, r *http.Request, userID int64, rel string) {
	old, u, err := s.Store.SetAvatar(r.Context(), userID, rel)
	if err != nil {
		if rel != "" {
			s.removeFiles(rel)
		}
		s.internal(w, r, err)
		return
	}
	s.removeFiles(old)
	u.Online = s.Hub.OnlineUsers()[u.ID]
	s.Hub.Broadcast(protocol.EvUserUpdated, u)
	writeJSON(w, http.StatusOK, u)
}

func (s *Server) avatar(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r, "userId")
	if !ok {
		writeErr(w, http.StatusBadRequest, "id không hợp lệ")
		return
	}
	rel, err := s.Store.AvatarPath(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, "chưa có ảnh đại diện")
		return
	}
	if err != nil {
		s.internal(w, r, err)
		return
	}
	f, err := os.Open(filepath.Join(s.UploadDir, filepath.FromSlash(rel)))
	if err != nil {
		writeErr(w, http.StatusNotFound, "chưa có ảnh đại diện")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		s.internal(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "private, max-age=31536000, immutable") // URL đổi theo avatarVer
	http.ServeContent(w, r, "", st.ModTime(), f)
}
