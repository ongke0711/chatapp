// Lớp mỏng bọc các hàm Go do Wails sinh ra và các sự kiện realtime.
import * as Go from '../wailsjs/go/main/App';
import { ClipboardSetText, EventsOn } from '../wailsjs/runtime/runtime';
import type {
  AdminPending, AdminUser, Attachment, Channel, ChannelRef, ConnStatus, Message, Presence, RestoreResult,
  ServerCert, ServerError, Settings, UploadProgress, User,
} from './types';

// Wails trả về lỗi Go dưới dạng string; chuẩn hóa thành Error.
async function call<T>(p: Promise<unknown>): Promise<T> {
  try {
    return (await p) as T;
  } catch (e) {
    throw new Error(typeof e === 'string' ? e : (e as Error)?.message ?? String(e));
  }
}

export const api = {
  // máy chủ, đăng nhập, tài khoản
  getSettings: () => call<Settings>(Go.GetSettings()),
  checkServer: (server: string) => call<void>(Go.CheckServer(server)),
  saveServerUrl: (server: string) => call<string>(Go.SaveServerURL(server)),
  serverCertificate: (server: string) => call<ServerCert>(Go.ServerCertificate(server)),
  trustServer: (server: string, fingerprint: string) => call<void>(Go.TrustServer(server, fingerprint)),
  login: (server: string, user: string, pass: string) => call<User>(Go.Login(server, user, pass)),
  register: (server: string, user: string, displayName: string, pass: string) =>
    call<void>(Go.Register(server, user, displayName, pass)),
  requestPasswordReset: (server: string, user: string) => call<void>(Go.RequestPasswordReset(server, user)),
  changePassword: (oldPw: string, newPw: string) => call<User>(Go.ChangePassword(oldPw, newPw)),
  restoreSession: () => call<User | null>(Go.RestoreSession()),
  connStatus: () => call<ConnStatus | ''>(Go.ConnStatus()),
  logout: () => call<void>(Go.Logout()),

  // chat
  listUsers: () => call<User[]>(Go.ListUsers()),
  listChannels: () => call<Channel[]>(Go.ListChannels()),
  createChannel: (name: string, memberIds: number[] = []) => call<Channel>(Go.CreateChannel(name, memberIds)),
  listMembers: (channelId: number) => call<number[]>(Go.ListMembers(channelId)),
  addMembers: (channelId: number, userIds: number[]) => call<Channel>(Go.AddMembers(channelId, userIds)),
  removeMember: (channelId: number, userId: number) => call<void>(Go.RemoveMember(channelId, userId)),
  renameChannel: (channelId: number, name: string) => call<Channel>(Go.RenameChannel(channelId, name)),
  openDM: (userId: number) => call<Channel>(Go.OpenDM(userId)),
  deleteMessage: (id: number) => call<Message>(Go.DeleteMessage(id)),
  deleteAttachment: (messageId: number, attachmentId: number) => call<Message>(Go.DeleteAttachment(messageId, attachmentId)),
  pickAndSetAvatar: () => call<User | null>(Go.PickAndSetAvatar()),
  removeAvatar: () => call<User>(Go.RemoveAvatar()),
  history: (channelId: number, before = 0) => call<Message[]>(Go.History(channelId, before)),
  sendMessage: (channelId: number, text: string, attachmentIds: number[], clientRef = '') =>
    call<void>(Go.SendMessage(channelId, text, attachmentIds, clientRef)),
  pickFiles: () => call<string[] | null>(Go.PickFiles()),
  uploadFile: (key: string, path: string) => call<Attachment>(Go.UploadFile(key, path)),
  downloadAttachment: (id: number, name: string) => call<string>(Go.DownloadAttachment(id, name)),
  revealInFolder: (path: string) => call<void>(Go.RevealInFolder(path)),
  notify: (title: string, body: string) => call<void>(Go.Notify(title, body)),

  // quản trị
  adminUsers: () => call<AdminUser[]>(Go.AdminUsers()),
  adminPending: () => call<AdminPending>(Go.AdminPending()),
  adminCreateUser: (username: string, displayName: string, password: string, isAdmin: boolean) =>
    call<User>(Go.AdminCreateUser(username, displayName, password, isAdmin)),
  approveUser: (id: number) => call<void>(Go.ApproveUser(id)),
  adminSetPassword: (id: number, password: string) => call<void>(Go.AdminSetPassword(id, password)),
  deleteUser: (id: number) => call<void>(Go.DeleteUser(id)),
  adminBackup: () => call<string>(Go.AdminBackup()),
  pickBackupFile: () => call<string>(Go.PickBackupFile()),
  adminRestore: (path: string) => call<RestoreResult>(Go.AdminRestore(path)),

  copy: (text: string) => ClipboardSetText(text),
};

// Tên sự kiện khớp với hằng số trong client/app.go.
export const events = {
  onMessage: (cb: (m: Message) => void) => EventsOn('message:new', cb),
  onPresence: (cb: (p: Presence) => void) => EventsOn('presence', cb),
  onChannelNew: (cb: (c: Channel) => void) => EventsOn('channel:new', cb),
  onChannelRemoved: (cb: (r: ChannelRef) => void) => EventsOn('channel:removed', cb),
  onChannelMembers: (cb: (c: Channel) => void) => EventsOn('channel:members', cb),
  onAdminPending: (cb: (p: AdminPending) => void) => EventsOn('admin:pending', cb),
  onMessageUpdated: (cb: (m: Message) => void) => EventsOn('message:updated', cb),
  onChannelRenamed: (cb: (c: Channel) => void) => EventsOn('channel:updated', cb),
  onUserUpdated: (cb: (u: User) => void) => EventsOn('user:updated', cb),
  onServerError: (cb: (e: ServerError) => void) => EventsOn('server:error', cb),
  onConnStatus: (cb: (s: ConnStatus) => void) => EventsOn('conn:status', cb),
  onAuthExpired: (cb: () => void) => EventsOn('auth:expired', cb),
  onUploadProgress: (cb: (p: UploadProgress) => void) => EventsOn('upload:progress', cb),
  onFilesDropped: (cb: (paths: string[]) => void) => EventsOn('files:dropped', cb),
};

// URL ảnh xem trước, do Go proxy tới server (xem attachmentHandler trong app.go).
export const attachmentURL = (id: number) => `/attach/${id}`;

/** URL ảnh đại diện (Go proxy tới server); v đổi theo avatarVer để không dùng ảnh cache cũ. */
export const avatarURL = (u: { id: number; avatarVer?: number }) => `/avatar/${u.id}?v=${u.avatarVer ?? 0}`;

/** Người gửi được xoá tin của mình trong 60 phút; quản trị xoá mọi lúc (khớp protocol.DeleteWindow). */
export const DELETE_WINDOW_MS = 60 * 60_000;

export function canDeleteMessage(m: Message, me: User, now = Date.now()): boolean {
  if (m.deleted) return false;
  if (me.isAdmin) return true;
  return m.senderId === me.id && now - new Date(m.createdAt).getTime() < DELETE_WINDOW_MS;
}

export function formatSize(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

export function baseName(path: string): string {
  return path.split(/[\\/]/).pop() ?? path;
}

/** Hiển thị địa chỉ máy chủ gọn: bỏ http://. */
export const shortServer = (url: string) => url.replace(/^https?:\/\//, '');

/** Mật khẩu tạm ngẫu nhiên, dễ đọc qua điện thoại (bỏ ký tự dễ nhầm). */
export function randomPassword(len = 10): string {
  const chars = 'abcdefghjkmnpqrstuvwxyz23456789';
  const buf = new Uint32Array(len);
  crypto.getRandomValues(buf);
  return Array.from(buf, (n) => chars[n % chars.length]).join('');
}

export const MIN_PASSWORD = 8;
