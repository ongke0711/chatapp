// Package protocol định nghĩa các kiểu dữ liệu và sự kiện dùng chung giữa
// chat-server và client desktop. Mọi thay đổi ở đây ảnh hưởng cả hai phía.
package protocol

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"time"
)

// Loại kênh.
const (
	ChannelGroup = "group" // kênh nhóm, ví dụ #general
	ChannelDM    = "dm"    // tin nhắn riêng 1-1
)

// Các loại sự kiện WebSocket.
const (
	// client -> server
	EvMessageSend = "message.send"

	// server -> client
	EvMessageNew = "message.new"
	EvPresence   = "presence"
	EvChannelNew = "channel.new"
	EvError      = "error"
)

// DefaultMaxUpload là giới hạn mặc định của một file đính kèm (100 MB).
const DefaultMaxUpload int64 = 100 << 20

// MaxMessageLen giới hạn độ dài một tin nhắn (ký tự).
const MaxMessageLen = 8000

// AllowedExtensions là danh sách đuôi file được phép đính kèm.
var AllowedExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true,
	".pdf": true, ".txt": true, ".csv": true,
	".zip": true, ".7z": true, ".rar": true,
	".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true,
}

// ImageExtensions là các đuôi file hiển thị xem trước được.
var ImageExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true,
}

// ExtAllowed cho biết tên file có đuôi được phép hay không.
func ExtAllowed(name string) bool {
	return AllowedExtensions[strings.ToLower(filepath.Ext(name))]
}

// IsImage cho biết tên file có phải ảnh hay không.
func IsImage(name string) bool {
	return ImageExtensions[strings.ToLower(filepath.Ext(name))]
}

type User struct {
	ID          int64  `json:"id"`
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Online      bool   `json:"online"`
}

type Channel struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // ChannelGroup | ChannelDM
	Name string `json:"name"` // tên kênh nhóm; rỗng với DM
	// PeerID là id người còn lại trong DM (chỉ có với DM, tính theo người xem).
	PeerID int64 `json:"peerId,omitempty"`
}

type Attachment struct {
	ID      int64  `json:"id"`
	Name    string `json:"name"`
	Size    int64  `json:"size"`
	Mime    string `json:"mime"`
	IsImage bool   `json:"isImage"`
}

type Message struct {
	ID          int64        `json:"id"`
	ChannelID   int64        `json:"channelId"`
	SenderID    int64        `json:"senderId"`
	Text        string       `json:"text"`
	Attachments []Attachment `json:"attachments"`
	CreatedAt   time.Time    `json:"createdAt"`
}

// Envelope bọc mọi gói tin WebSocket.
type Envelope struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// NewEnvelope tạo Envelope từ một giá trị bất kỳ.
func NewEnvelope(typ string, v any) (Envelope, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return Envelope{}, err
	}
	return Envelope{Type: typ, Data: b}, nil
}

// ---- payload WebSocket ----

type SendMessage struct {
	ChannelID     int64   `json:"channelId"`
	Text          string  `json:"text"`
	AttachmentIDs []int64 `json:"attachmentIds"`
	// ClientRef do client tự đặt để khớp lỗi trả về (tùy chọn).
	ClientRef string `json:"clientRef,omitempty"`
}

type Presence struct {
	UserID int64 `json:"userId"`
	Online bool  `json:"online"`
}

type ErrorEvent struct {
	Message   string `json:"message"`
	ClientRef string `json:"clientRef,omitempty"`
}

// ---- REST ----

type LoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type LoginResponse struct {
	Token string `json:"token"`
	User  User   `json:"user"`
}

type CreateChannelRequest struct {
	Name string `json:"name"`
}

type APIError struct {
	Error string `json:"error"`
}
