// Trạng thái ứng dụng: Context + useReducer, không dùng thư viện ngoài.
import { createContext, useContext, useEffect, useReducer, useRef, type Dispatch, type ReactNode } from 'react';
import { api, events } from './api';
import type { AdminPending, Channel, ConnStatus, Message, User } from './types';

export interface State {
  me: User;
  users: Record<number, User>;
  channels: Channel[];
  activeId: number | null;
  messages: Record<number, Message[]>;
  hasMore: Record<number, boolean>;
  unread: Record<number, number>;
  conn: ConnStatus;
  toast: string | null;
  /** Việc chờ quản trị xử lý (chỉ có nghĩa với quản trị). */
  pending: AdminPending;
  /** Tăng mỗi khi có admin.pending: trang Quản trị dùng để tự làm mới. */
  adminTick: number;
}

export type Action =
  | { type: 'loaded'; users: User[]; channels: Channel[] }
  | { type: 'channelAdded'; channel: Channel }
  | { type: 'channelUpdated'; channel: Channel }
  | { type: 'channelRenamed'; channel: Channel }
  | { type: 'messageUpdated'; message: Message }
  | { type: 'userUpdated'; user: User }
  | { type: 'channelRemoved'; id: number }
  | { type: 'select'; id: number }
  | { type: 'history'; channelId: number; messages: Message[]; older: boolean }
  | { type: 'message'; message: Message; countUnread: boolean }
  | { type: 'presence'; userId: number; online: boolean }
  | { type: 'conn'; status: ConnStatus }
  | { type: 'pending'; pending: AdminPending }
  | { type: 'toast'; text: string | null };

const PAGE = 50;

const isGeneral = (c: Channel) => c.type === 'group' && !!c.isDefault;

function reducer(s: State, a: Action): State {
  switch (a.type) {
    case 'loaded': {
      const users: Record<number, User> = {};
      a.users.forEach((u) => (users[u.id] = u));
      const stillThere = a.channels.some((c) => c.id === s.activeId);
      const activeId = stillThere ? s.activeId : (a.channels.find(isGeneral) ?? a.channels[0])?.id ?? null;
      return { ...s, users, channels: a.channels, activeId };
    }
    case 'channelAdded':
      if (s.channels.some((c) => c.id === a.channel.id)) return s;
      return { ...s, channels: [...s.channels, a.channel] };
    case 'channelUpdated':
      return {
        ...s,
        channels: s.channels.map((c) => (c.id === a.channel.id
          ? { ...c, memberCount: a.channel.memberCount, createdBy: a.channel.createdBy } : c)),
      };
    case 'channelRenamed':
      return { ...s, channels: s.channels.map((c) => (c.id === a.channel.id ? { ...c, ...a.channel, peerId: c.peerId } : c)) };
    case 'messageUpdated': {
      const cur = s.messages[a.message.channelId];
      if (!cur) return s;
      return { ...s, messages: { ...s.messages, [a.message.channelId]: cur.map((m) => (m.id === a.message.id ? a.message : m)) } };
    }
    case 'userUpdated': {
      const old = s.users[a.user.id];
      const user = { ...old, ...a.user, online: old?.online ?? a.user.online };
      const me = s.me.id === a.user.id ? { ...s.me, avatarVer: a.user.avatarVer, displayName: a.user.displayName } : s.me;
      return { ...s, me, users: { ...s.users, [a.user.id]: user } };
    }
    case 'channelRemoved': {
      const channels = s.channels.filter((c) => c.id !== a.id);
      const activeId = s.activeId === a.id ? (channels.find(isGeneral) ?? channels[0])?.id ?? null : s.activeId;
      const messages = { ...s.messages };
      const unread = { ...s.unread };
      delete messages[a.id];
      delete unread[a.id];
      return { ...s, channels, activeId, messages, unread };
    }
    case 'select':
      return { ...s, activeId: a.id, unread: { ...s.unread, [a.id]: 0 } };
    case 'history': {
      const cur = s.messages[a.channelId] ?? [];
      const merged = a.older ? [...a.messages, ...cur] : mergeById(cur, a.messages);
      return {
        ...s,
        messages: { ...s.messages, [a.channelId]: merged },
        hasMore: { ...s.hasMore, [a.channelId]: a.older || !(a.channelId in s.hasMore)
          ? a.messages.length >= PAGE : s.hasMore[a.channelId] },
      };
    }
    case 'message': {
      const m = a.message;
      const cur = s.messages[m.channelId];
      // Chưa từng mở kênh này: không lưu, khi mở sẽ tải lịch sử.
      const messages = cur ? { ...s.messages, [m.channelId]: mergeById(cur, [m]) } : s.messages;
      const unread = a.countUnread ? { ...s.unread, [m.channelId]: (s.unread[m.channelId] ?? 0) + 1 } : s.unread;
      return { ...s, messages, unread };
    }
    case 'presence': {
      const u = s.users[a.userId];
      if (!u) return s;
      return { ...s, users: { ...s.users, [a.userId]: { ...u, online: a.online } } };
    }
    case 'conn':
      return { ...s, conn: a.status };
    case 'pending':
      return { ...s, pending: a.pending, adminTick: s.adminTick + 1 };
    case 'toast':
      return { ...s, toast: a.text };
  }
}

// Gộp theo id; bản mới (incoming) thay bản cũ để cập nhật cả tin đã bị xoá khi tải lại.
function mergeById(cur: Message[], incoming: Message[]): Message[] {
  if (incoming.length === 0) return cur;
  const byId = new Map(cur.map((m) => [m.id, m]));
  incoming.forEach((m) => byId.set(m.id, m));
  return [...byId.values()].sort((x, y) => x.id - y.id);
}

interface Ctx {
  state: State;
  dispatch: Dispatch<Action>;
  /** Hiện thông báo ngắn ở góc màn hình. */
  toast: (text: string) => void;
  /** Mở kênh và tải lịch sử nếu chưa có. */
  selectChannel: (id: number) => void;
  loadOlder: (id: number) => Promise<void>;
  channelTitle: (c: Channel) => string;
  /** Tải lại danh sách người dùng và kênh. */
  reload: () => Promise<void>;
}

const StoreCtx = createContext<Ctx | null>(null);

export function useStore(): Ctx {
  const c = useContext(StoreCtx);
  if (!c) throw new Error('useStore ngoài StoreProvider');
  return c;
}

/** Người tạo nhóm hoặc quản trị được thêm/bớt thành viên (kênh mặc định thì không ai). */
export function canManage(c: Channel, me: User): boolean {
  if (c.type !== 'group' || c.isDefault) return false;
  return me.isAdmin || (!!c.createdBy && c.createdBy === me.id);
}

/** Quản trị đổi tên mọi nhóm (kể cả kênh mặc định); người tạo đổi tên nhóm của mình. */
export function canRename(c: Channel, me: User): boolean {
  if (c.type !== 'group') return false;
  return me.isAdmin || (!c.isDefault && !!c.createdBy && c.createdBy === me.id);
}

export function StoreProvider({ me, children }: { me: User; children: ReactNode }) {
  const [state, dispatch] = useReducer(reducer, {
    me, users: {}, channels: [], activeId: null, messages: {}, hasMore: {}, unread: {},
    conn: 'connecting', toast: null, pending: { pendingUsers: 0, resetRequests: 0 }, adminTick: 0,
  });
  // Ref để handler sự kiện luôn đọc state mới nhất.
  const ref = useRef(state);
  ref.current = state;

  const toastTimer = useRef<number>(undefined);
  const toast = (text: string) => {
    dispatch({ type: 'toast', text });
    window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => dispatch({ type: 'toast', text: null }), 4000);
  };

  const loadHistory = async (id: number) => {
    try {
      const msgs = await api.history(id, 0);
      dispatch({ type: 'history', channelId: id, messages: msgs, older: false });
    } catch (e) {
      toast((e as Error).message);
    }
  };

  const reload = async () => {
    try {
      const [users, channels] = await Promise.all([api.listUsers(), api.listChannels()]);
      dispatch({ type: 'loaded', users, channels });
      // Sau khi kết nối lại: bổ sung tin bị lỡ của các kênh đã mở (còn là thành viên).
      const ids = new Set(channels.map((c) => c.id));
      Object.keys(ref.current.messages).map(Number).filter((id) => ids.has(id)).forEach(loadHistory);
    } catch (e) {
      toast((e as Error).message);
    }
  };

  const loadPending = () => {
    if (!me.isAdmin) return;
    api.adminPending().then((p) => dispatch({ type: 'pending', pending: p })).catch(() => {});
  };

  const channelTitle = (c: Channel) => {
    if (c.type === 'group') return c.name;
    const peer = c.peerId ? ref.current.users[c.peerId] : undefined;
    return peer ? peer.displayName : 'Tin nhắn riêng';
  };

  useEffect(() => {
    let gotEvent = false;
    const offs = [
      events.onConnStatus((status) => {
        gotEvent = true;
        dispatch({ type: 'conn', status });
        if (status === 'online') {
          reload();
          loadPending();
        }
      }),
      events.onPresence((p) => dispatch({ type: 'presence', userId: p.userId, online: p.online })),
      events.onChannelNew((c) => {
        dispatch({ type: 'channelAdded', channel: c });
        if (c.type === 'group') toast(`Bạn đã được thêm vào nhóm «${c.name}»`);
      }),
      events.onChannelRemoved((r) => {
        const c = ref.current.channels.find((x) => x.id === r.channelId);
        dispatch({ type: 'channelRemoved', id: r.channelId });
        if (c) toast(`Bạn không còn ở trong nhóm «${c.name}»`);
      }),
      events.onChannelMembers((c) => {
        dispatch({ type: 'channelUpdated', channel: c });
        // Kênh mặc định thay đổi = có người mới được duyệt hoặc bị vô hiệu hoá.
        if (c.isDefault) reload();
      }),
      events.onChannelRenamed((c) => dispatch({ type: 'channelRenamed', channel: c })),
      events.onMessageUpdated((m) => dispatch({ type: 'messageUpdated', message: m })),
      events.onUserUpdated((u) => dispatch({ type: 'userUpdated', user: u })),
      events.onAdminPending((p) => dispatch({ type: 'pending', pending: p })),
      events.onServerError((e) => toast(e.message)),
      events.onMessage((m) => {
        const s = ref.current;
        const fromMe = m.senderId === s.me.id;
        const focused = document.hasFocus();
        const viewing = s.activeId === m.channelId && focused;
        dispatch({ type: 'message', message: m, countUnread: !fromMe && s.activeId !== m.channelId });
        if (!fromMe && !viewing) {
          const sender = s.users[m.senderId]?.displayName ?? 'Tin nhắn mới';
          const ch = s.channels.find((c) => c.id === m.channelId);
          const where = ch && ch.type === 'group' ? ` trong nhóm ${ch.name}` : '';
          const body = m.text || (m.attachments.length ? `📎 ${m.attachments.map((a) => a.name).join(', ')}` : '');
          api.notify(sender + where, body.slice(0, 200)).catch(() => {});
        }
        if (!s.users[m.senderId]) reload(); // người dùng mới được tạo
      }),
    ];
    reload();
    loadPending();
    // Sự kiện conn:status đầu tiên có thể đã phát trước khi đăng ký ở trên
    // (kết nối tới server cục bộ rất nhanh) -> hỏi trạng thái hiện tại.
    // Bỏ qua kết quả nếu trong lúc chờ đã có sự kiện mới hơn.
    api.connStatus()
      .then((status) => { if (status && !gotEvent) dispatch({ type: 'conn', status }); })
      .catch(() => {});
    return () => offs.forEach((off) => off());
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const selectChannel = (id: number) => dispatch({ type: 'select', id });

  // Mở kênh lần đầu (kể cả kênh mặc định sau khi tải): tải lịch sử.
  useEffect(() => {
    if (state.activeId != null && !state.messages[state.activeId]) loadHistory(state.activeId);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [state.activeId]);

  const loadOlder = async (id: number) => {
    const first = ref.current.messages[id]?.[0];
    if (!first) return;
    try {
      const msgs = await api.history(id, first.id);
      dispatch({ type: 'history', channelId: id, messages: msgs, older: true });
    } catch (e) {
      toast((e as Error).message);
    }
  };

  return (
    <StoreCtx.Provider value={{ state, dispatch, toast, selectChannel, loadOlder, channelTitle, reload }}>
      {children}
    </StoreCtx.Provider>
  );
}
