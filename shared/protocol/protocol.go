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
	// EvChannelRemoved: người nhận không còn thuộc kênh (bị bớt hoặc tự rời). Data: ChannelRef.
	EvChannelRemoved = "channel.removed"
	// EvChannelMembers: danh sách thành viên kênh thay đổi. Data: Channel (MemberCount mới).
	EvChannelMembers = "channel.members"
	// EvAdminPending: (chỉ gửi quản trị) có đăng ký mới hoặc yêu cầu đặt lại mật khẩu. Data: AdminPending.
	EvAdminPending = "admin.pending"
	// EvMessageUpdated: tin nhắn bị xoá (Deleted) hoặc bị bỏ bớt file đính kèm. Data: Message.
	EvMessageUpdated = "message.updated"
	// EvChannelUpdated: kênh nhóm được đổi tên. Data: Channel.
	EvChannelUpdated = "channel.updated"
	// EvUserUpdated: thông tin người dùng đổi (ảnh đại diện). Data: User.
	EvUserUpdated = "user.updated"
)

// DeleteWindow: người gửi được xoá tin nhắn / file đính kèm của mình trong khoảng này.
// Quản trị xoá được mọi lúc.
const DeleteWindow = 60 * time.Minute

// MaxAvatarUpload giới hạn dung lượng ảnh đại diện tải lên.
const MaxAvatarUpload int64 = 5 << 20

// AvatarSize là cạnh (pixel) của ảnh đại diện sau khi server thu nhỏ.
const AvatarSize = 256

// Trạng thái tài khoản.
const (
	StatusPending  = "pending"  // tự đăng ký, chờ quản trị duyệt
	StatusActive   = "active"   // đang hoạt động
	StatusDisabled = "disabled" // đã bị quản trị vô hiệu hoá
)

// MinPasswordLen là độ dài tối thiểu của mật khẩu (ký tự).
const MinPasswordLen = 8

// DefaultMaxUpload là giới hạn mặc định của một file đính kèm (100 MB).
const DefaultMaxUpload int64 = 100 << 20

// MaxMessageLen giới hạn độ dài một tin nhắn (ký tự).
const MaxMessageLen = 8000

// AllowedExtensions là danh sách đuôi file được phép đính kèm.
var AllowedExtensions = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true,
	".pdf": true, ".txt": true, ".csv": true, ".log": true, ".md": true, ".json": true, ".xml": true, ".rtf": true,
	".zip": true, ".7z": true, ".rar": true,
	".doc": true, ".docx": true, ".xls": true, ".xlsx": true, ".ppt": true, ".pptx": true,
	".odt": true, ".ods": true, ".odp": true,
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
	IsAdmin     bool   `json:"isAdmin"`
	// MustChangePassword: quản trị vừa đặt mật khẩu tạm, người dùng phải đổi trước khi chat.
	MustChangePassword bool `json:"mustChangePassword,omitempty"`
	// Disabled: tài khoản đã bị vô hiệu hoá; vẫn trả về để tin nhắn cũ hiện đúng tên.
	Disabled bool `json:"disabled,omitempty"`
	// AvatarVer > 0: có ảnh đại diện; đổi mỗi lần cập nhật để client tải lại.
	AvatarVer int64 `json:"avatarVer,omitempty"`
}

// AdminUser là thông tin tài khoản quản trị xem được.
type AdminUser struct {
	User
	Status         string    `json:"status"` // StatusPending | StatusActive | StatusDisabled
	ResetRequested bool      `json:"resetRequested"`
	CreatedAt      time.Time `json:"createdAt"`
}

// AdminPending đếm việc đang chờ quản trị xử lý.
type AdminPending struct {
	PendingUsers  int `json:"pendingUsers"`
	ResetRequests int `json:"resetRequests"`
}

type Channel struct {
	ID   int64  `json:"id"`
	Type string `json:"type"` // ChannelGroup | ChannelDM
	Name string `json:"name"` // tên kênh nhóm; rỗng với DM
	// PeerID là id người còn lại trong DM (chỉ có với DM, tính theo người xem).
	PeerID int64 `json:"peerId,omitempty"`
	// CreatedBy là người tạo kênh nhóm (0: #general hoặc kênh tạo trước khi có tính năng này;
	// khi đó chỉ quản trị quản lý thành viên).
	CreatedBy   int64 `json:"createdBy,omitempty"`
	MemberCount int   `json:"memberCount"`
	// IsDefault: kênh mặc định gồm mọi người (trước đây là #general); đổi tên được nhưng
	// không thêm/bớt thành viên thủ công.
	IsDefault bool `json:"isDefault,omitempty"`
}

// ChannelRef chỉ định một kênh theo id.
type ChannelRef struct {
	ChannelID int64 `json:"channelId"`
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
	// Deleted: tin đã bị xoá (Text rỗng, không còn file).
	Deleted bool `json:"deleted,omitempty"`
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
	// MemberIDs là những người được thêm ngay khi tạo (ngoài người tạo).
	MemberIDs []int64 `json:"memberIds,omitempty"`
}

type RegisterRequest struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Password    string `json:"password"`
}

type PasswordResetRequest struct {
	Username string `json:"username"`
}

type ChangePasswordRequest struct {
	OldPassword string `json:"oldPassword"`
	NewPassword string `json:"newPassword"`
}

type SetPasswordRequest struct {
	Password string `json:"password"`
}

type MembersRequest struct {
	UserIDs []int64 `json:"userIds"`
}

type AdminCreateUserRequest struct {
	Username    string `json:"username"`
	DisplayName string `json:"displayName"`
	Password    string `json:"password"`
	IsAdmin     bool   `json:"isAdmin"`
}

type RenameChannelRequest struct {
	Name string `json:"name"`
}

// BackupManifest nằm trong file sao lưu (manifest.json).
type BackupManifest struct {
	App           string    `json:"app"`
	SchemaVersion int       `json:"schemaVersion"`
	CreatedAt     time.Time `json:"createdAt"`
}

type APIError struct {
	Error string `json:"error"`
}
