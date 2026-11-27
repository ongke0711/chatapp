// Lớp mỏng bọc các hàm Go do Wails sinh ra và các sự kiện realtime.
import * as Go from '../wailsjs/go/main/App';
import { EventsOn } from '../wailsjs/runtime/runtime';
import type {
  Attachment, Channel, ConnStatus, Message, Presence, ServerError, Settings, UploadProgress, User,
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
  getSettings: () => call<Settings>(Go.GetSettings()),
  login: (server: string, user: string, pass: string) => call<User>(Go.Login(server, user, pass)),
  restoreSession: () => call<User | null>(Go.RestoreSession()),
  connStatus: () => call<ConnStatus | ''>(Go.ConnStatus()),
  logout: () => call<void>(Go.Logout()),
  listUsers: () => call<User[]>(Go.ListUsers()),
  listChannels: () => call<Channel[]>(Go.ListChannels()),
  createChannel: (name: string, memberIds: number[] = []) => call<Channel>(Go.CreateChannel(name, memberIds)),
  openDM: (userId: number) => call<Channel>(Go.OpenDM(userId)),
  history: (channelId: number, before = 0) => call<Message[]>(Go.History(channelId, before)),
  sendMessage: (channelId: number, text: string, attachmentIds: number[], clientRef = '') =>
    call<void>(Go.SendMessage(channelId, text, attachmentIds, clientRef)),
  pickFiles: () => call<string[] | null>(Go.PickFiles()),
  uploadFile: (key: string, path: string) => call<Attachment>(Go.UploadFile(key, path)),
  downloadAttachment: (id: number, name: string) => call<string>(Go.DownloadAttachment(id, name)),
  revealInFolder: (path: string) => call<void>(Go.RevealInFolder(path)),
  notify: (title: string, body: string) => call<void>(Go.Notify(title, body)),
};

// Tên sự kiện khớp với hằng số trong client/app.go.
export const events = {
  onMessage: (cb: (m: Message) => void) => EventsOn('message:new', cb),
  onPresence: (cb: (p: Presence) => void) => EventsOn('presence', cb),
  onChannelNew: (cb: (c: Channel) => void) => EventsOn('channel:new', cb),
  onServerError: (cb: (e: ServerError) => void) => EventsOn('server:error', cb),
  onConnStatus: (cb: (s: ConnStatus) => void) => EventsOn('conn:status', cb),
  onAuthExpired: (cb: () => void) => EventsOn('auth:expired', cb),
  onUploadProgress: (cb: (p: UploadProgress) => void) => EventsOn('upload:progress', cb),
  onFilesDropped: (cb: (paths: string[]) => void) => EventsOn('files:dropped', cb),
};

// URL ảnh xem trước, do Go proxy tới server (xem attachmentHandler trong app.go).
export const attachmentURL = (id: number) => `/attach/${id}`;

export function formatSize(n: number): string {
  if (n < 1024) return `${n} B`;
  if (n < 1024 * 1024) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1024 / 1024).toFixed(1)} MB`;
}

export function baseName(path: string): string {
  return path.split(/[\\/]/).pop() ?? path;
}
