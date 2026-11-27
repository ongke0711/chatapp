// Kiểu dữ liệu phía frontend, khớp JSON của shared/protocol (Go).

export interface User {
  id: number;
  username: string;
  displayName: string;
  online: boolean;
}

export interface Channel {
  id: number;
  type: 'group' | 'dm';
  name: string;
  peerId?: number;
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

export interface Settings {
  serverUrl: string;
  username: string;
  hasToken: boolean;
  profile: string;
}

export type ConnStatus = 'connecting' | 'online' | 'offline';
