// Kiểu dữ liệu phía frontend, khớp JSON của shared/protocol (Go).

export interface User {
  id: number;
  username: string;
  displayName: string;
  online: boolean;
  isAdmin: boolean;
  /** Đang dùng mật khẩu tạm do quản trị đặt: phải đổi trước khi chat. */
  mustChangePassword?: boolean;
  /** Tài khoản đã bị vô hiệu hoá (vẫn giữ để hiện tên ở tin nhắn cũ). */
  disabled?: boolean;
  /** > 0: có ảnh đại diện; đổi mỗi lần cập nhật. */
  avatarVer?: number;
}

export type AccountStatus = 'pending' | 'active' | 'disabled';

export interface AdminUser extends User {
  status: AccountStatus;
  resetRequested: boolean;
  createdAt: string;
}

export interface AdminPending {
  pendingUsers: number;
  resetRequests: number;
}

export interface ChannelRef {
  channelId: number;
}

export interface Channel {
  id: number;
  type: 'group' | 'dm';
  name: string;
  peerId?: number;
  /** Người tạo nhóm; 0/không có: kênh mặc định hoặc nhóm cũ (chỉ quản trị quản lý). */
  createdBy?: number;
  memberCount: number;
  /** Kênh mặc định gồm mọi người (trước đây tên là general). */
  isDefault?: boolean;
}

export interface Attachment {
  id: number;
  name: string;
  size: number;
  mime: string;
  isImage: boolean;
}

export interface Message {
  id: number;
  channelId: number;
  senderId: number;
  text: string;
  attachments: Attachment[];
  createdAt: string; // ISO 8601
  /** Tin đã bị xoá. */
  deleted?: boolean;
}

export interface RestoreResult {
  backupCreatedAt: string;
  previousDataDir: string;
}

export interface Presence {
  userId: number;
  online: boolean;
}

export interface ServerError {
  message: string;
  clientRef?: string;
}

export interface UploadProgress {
  key: string;
  sent: number;
  total: number;
}

/** Kết quả kiểm tra bảo mật địa chỉ máy chủ (xem App.ServerCertificate). */
export interface ServerCert {
  url: string;          // địa chỉ đã chuẩn hoá, có thể đã chuyển sang https://
  https: boolean;       // false: máy chủ chạy HTTP không mã hoá
  fingerprint: string;  // mã xác nhận, so với mã hiển thị trên máy chủ
  trusted: boolean;
  changed: boolean;     // đã xác nhận một mã khác trước đây
}

export interface Settings {
  serverUrl: string;
  username: string;
  hasToken: boolean;
  profile: string;
}

export type ConnStatus = 'connecting' | 'online' | 'offline';
