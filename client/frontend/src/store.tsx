// Trạng thái ứng dụng: Context + useReducer, không dùng thư viện ngoài.
import { createContext, useContext, useEffect, useReducer, useRef, type Dispatch, type ReactNode } from 'react';
import { api, events } from './api';
import type { Channel, ConnStatus, Message, User } from './types';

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
}

export type Action =
  | { type: 'loaded'; users: User[]; channels: Channel[] }
  | { type: 'channelAdded'; channel: Channel }
  | { type: 'select'; id: number }
  | { type: 'history'; channelId: number; messages: Message[]; older: boolean }
  | { type: 'message'; message: Message; countUnread: boolean }
  | { type: 'presence'; userId: number; online: boolean }
  | { type: 'conn'; status: ConnStatus }
  | { type: 'toast'; text: string | null };

const PAGE = 50;

function reducer(s: State, a: Action): State {
  switch (a.type) {
    case 'loaded': {
      const users: Record<number, User> = {};
      a.users.forEach((u) => (users[u.id] = u));
      const activeId = s.activeId ?? a.channels.find((c) => c.type === 'group')?.id ?? null;
      return { ...s, users, channels: a.channels, activeId };
    }
    case 'channelAdded':
      if (s.channels.some((c) => c.id === a.channel.id)) return s;
      return { ...s, channels: [...s.channels, a.channel] };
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
    case 'toast':
      return { ...s, toast: a.text };
  }
}

function mergeById(cur: Message[], incoming: Message[]): Message[] {
  const seen = new Set(cur.map((m) => m.id));
  const add = incoming.filter((m) => !seen.has(m.id));
  if (add.length === 0) return cur;
  return [...cur, ...add].sort((x, y) => x.id - y.id);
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
}

const StoreCtx = createContext<Ctx | null>(null);

export function useStore(): Ctx {
  const c = useContext(StoreCtx);
  if (!c) throw new Error('useStore ngoài StoreProvider');
  return c;
}

export function StoreProvider({ me, children }: { me: User; children: ReactNode }) {
  const [state, dispatch] = useReducer(reducer, {
    me, users: {}, channels: [], activeId: null, messages: {}, hasMore: {}, unread: {},
    conn: 'connecting', toast: null,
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
      // Sau khi kết nối lại: bổ sung tin bị lỡ của các kênh đã mở.
      Object.keys(ref.current.messages).forEach((id) => loadHistory(Number(id)));
    } catch (e) {
      toast((e as Error).message);
    }
  };

  const channelTitle = (c: Channel) => {
    if (c.type === 'group') return `# ${c.name}`;
    const peer = c.peerId ? ref.current.users[c.peerId] : undefined;
    return peer ? peer.displayName : 'Tin nhắn riêng';
  };

  useEffect(() => {
    let gotEvent = false;
    const offs = [
      events.onConnStatus((status) => {
        gotEvent = true;
        dispatch({ type: 'conn', status });
        if (status === 'online') reload();
      }),
      events.onPresence((p) => dispatch({ type: 'presence', userId: p.userId, online: p.online })),
      events.onChannelNew((c) => dispatch({ type: 'channelAdded', channel: c })),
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
          const where = ch && ch.type === 'group' ? ` trong #${ch.name}` : '';
          const body = m.text || (m.attachments.length ? `📎 ${m.attachments.map((a) => a.name).join(', ')}` : '');
          api.notify(sender + where, body.slice(0, 200)).catch(() => {});
        }
        if (!s.users[m.senderId]) reload(); // người dùng mới được tạo
      }),
    ];
    reload();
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
    <StoreCtx.Provider value={{ state, dispatch, toast, selectChannel, loadOlder, channelTitle }}>
      {children}
    </StoreCtx.Provider>
  );
}
