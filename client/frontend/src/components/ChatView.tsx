import { useEffect, useLayoutEffect, useRef, useState, type FormEvent } from 'react';
import { api, canDeleteMessage } from '../api';
import { canRename, useStore } from '../store';
import type { Channel, Message } from '../types';
import { AttachmentView } from './AttachmentView';
import { Avatar } from './Avatar';
import { Composer } from './Composer';
import { IconChat, IconEdit, IconTrash, IconUsers } from './icons';
import { MembersPanel } from './MembersPanel';
import { Modal } from './Modal';

const timeFmt = new Intl.DateTimeFormat('vi-VN', { hour: '2-digit', minute: '2-digit' });
const dayFmt = new Intl.DateTimeFormat('vi-VN', { weekday: 'long', day: '2-digit', month: '2-digit', year: 'numeric' });
const shortDayFmt = new Intl.DateTimeFormat('vi-VN', { weekday: 'long', day: '2-digit', month: '2-digit' });

/** Nhãn ngăn cách ngày: "Hôm nay · Thứ Sáu, 11/12", "Hôm qua · …", ngày khác ghi đủ năm. */
function dayLabel(iso: string, now: number) {
  const d = new Date(iso);
  const today = new Date(now);
  const yesterday = new Date(now - 86_400_000);
  if (d.toDateString() === today.toDateString()) return `Hôm nay · ${shortDayFmt.format(d)}`;
  if (d.toDateString() === yesterday.toDateString()) return `Hôm qua · ${shortDayFmt.format(d)}`;
  return dayFmt.format(d);
}

// Gộp các tin liên tiếp của cùng người trong vòng 5 phút.
function startsGroup(prev: Message | undefined, m: Message) {
  if (!prev || prev.senderId !== m.senderId) return true;
  return new Date(m.createdAt).getTime() - new Date(prev.createdAt).getTime() > 5 * 60_000;
}

const sameDay = (a: string, b: string) => new Date(a).toDateString() === new Date(b).toDateString();

export function ChatView() {
  const { state, loadOlder, channelTitle } = useStore();
  const channel = state.channels.find((c) => c.id === state.activeId);
  const messages = (channel && state.messages[channel.id]) || [];
  const listRef = useRef<HTMLDivElement>(null);
  const stick = useRef(true); // đang ở cuối danh sách?
  const prevHeight = useRef(0);
  const [loadingOlder, setLoadingOlder] = useState(false);
  const [showMembers, setShowMembers] = useState(false);
  const [renaming, setRenaming] = useState(false);
  // Đồng hồ cập nhật mỗi 30 s để nút xoá tự ẩn khi tin quá 60 phút.
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const t = window.setInterval(() => setNow(Date.now()), 30_000);
    return () => window.clearInterval(t);
  }, []);

  // Giữ vị trí cuộn: tự xuống cuối khi có tin mới nếu đang ở cuối;
  // giữ nguyên chỗ đang đọc khi tải tin cũ.
  useLayoutEffect(() => {
    const el = listRef.current;
    if (!el) return;
    if (stick.current) el.scrollTop = el.scrollHeight;
    else if (prevHeight.current && el.scrollHeight > prevHeight.current && el.scrollTop < 50)
      el.scrollTop += el.scrollHeight - prevHeight.current;
    prevHeight.current = el.scrollHeight;
  }, [messages]);

  useLayoutEffect(() => {
    stick.current = true;
    prevHeight.current = 0;
  }, [channel?.id]);

  if (!channel) {
    return (
      <main className="chat empty">
        <IconChat size={40} />
        <p>Chọn một nhóm hoặc một người để bắt đầu trò chuyện</p>
      </main>
    );
  }

  const onScroll = () => {
    const el = listRef.current!;
    stick.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
  };

  const older = async () => {
    setLoadingOlder(true);
    prevHeight.current = listRef.current?.scrollHeight ?? 0;
    stick.current = false;
    await loadOlder(channel.id);
    setLoadingOlder(false);
  };

  const isGroup = channel.type === 'group';
  const title = isGroup ? channel.name : channelTitle(channel);
  const peer = !isGroup && channel.peerId ? state.users[channel.peerId] : undefined;

  return (
    <div className="chat-wrap">
      <main className="chat">
        <header className="chat-header">
          <div className="chat-title">
            {isGroup ? <span className="title-icon"><IconUsers size={18} /></span> : <Avatar user={peer} size={34} showStatus />}
            <div>
              <div className="chat-name">
                {title}
                {canRename(channel, state.me) && (
                  <button className="icon-btn small-icon rename-btn" onClick={() => setRenaming(true)}
                          title="Đổi tên nhóm" aria-label="Đổi tên nhóm"><IconEdit size={14} /></button>
                )}
              </div>
              <div className="muted">
                {isGroup ? `${channel.memberCount} thành viên`
                  : peer?.disabled ? 'Tài khoản đã bị vô hiệu hoá'
                  : peer?.online ? 'Đang trực tuyến' : 'Ngoại tuyến'}
              </div>
            </div>
          </div>
          {isGroup && (
            <button className={`icon-btn ${showMembers ? 'on' : ''}`} onClick={() => setShowMembers(!showMembers)}
                    title="Thành viên nhóm" aria-label="Thành viên nhóm"><IconUsers /></button>
          )}
        </header>
        <div className="messages" ref={listRef} onScroll={onScroll}>
          {state.hasMore[channel.id] && (
            <button className="ghost load-older" onClick={older} disabled={loadingOlder}>
              {loadingOlder ? 'Đang tải…' : 'Xem tin cũ hơn'}
            </button>
          )}
          {messages.length === 0 && <div className="muted center">Chưa có tin nhắn nào. Hãy gửi lời chào!</div>}
          {messages.map((m, i) => {
            const prev = messages[i - 1];
            const newDay = !prev || !sameDay(prev.createdAt, m.createdAt);
            const head = newDay || startsGroup(prev, m);
            const sender = state.users[m.senderId];
            const mine = m.senderId === state.me.id;
            const deletable = canDeleteMessage(m, state.me, now);
            return (
              <div key={m.id}>
                {newDay && <div className="day"><span>{dayLabel(m.createdAt, now)}</span></div>}
                <div className={`msg ${mine ? 'mine' : ''} ${head ? 'msg-head' : ''} ${m.deleted ? 'msg-deleted' : ''}`}>
                  {!mine && <div className="msg-avatar">{head && <Avatar user={sender} size={34} />}</div>}
                  <div className="msg-body">
                    {head && (
                      <div className="msg-meta">
                        {!mine && <strong>{sender?.displayName ?? `#${m.senderId}`}</strong>}
                        <span className="muted">{timeFmt.format(new Date(m.createdAt))}</span>
                      </div>
                    )}
                    {m.deleted ? (
                      <div className="bubble bubble-deleted">Tin nhắn đã bị xoá</div>
                    ) : (
                      <>
                        {m.text && <div className="bubble">{m.text}</div>}
                        {m.attachments.map((a) => (
                          <AttachmentView key={a.id} att={a}
                                          onDelete={deletable ? () => api.deleteAttachment(m.id, a.id) : undefined} />
                        ))}
                      </>
                    )}
                  </div>
                  {deletable && <MessageActions message={m} />}
                </div>
              </div>
            );
          })}
        </div>
        <Composer channelId={channel.id} placeholder={isGroup ? `Nhắn vào nhóm ${channel.name}` : `Nhắn cho ${title}`} />
      </main>
      {isGroup && showMembers && <MembersPanel channel={channel} onClose={() => setShowMembers(false)} />}
      {renaming && <RenameDialog channel={channel} onClose={() => setRenaming(false)} />}
    </div>
  );
}

/** Nút xoá hiện khi rê chuột vào tin; bấm hai lần để xác nhận. */
function MessageActions({ message }: { message: Message }) {
  const { state, dispatch, toast } = useStore();
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    if (!asking) return;
    const t = window.setTimeout(() => setAsking(false), 4000);
    return () => window.clearTimeout(t);
  }, [asking]);

  const remove = async () => {
    setBusy(true);
    try {
      dispatch({ type: 'messageUpdated', message: await api.deleteMessage(message.id) });
    } catch (e) {
      toast((e as Error).message);
    } finally {
      setBusy(false);
      setAsking(false);
    }
  };

  const others = message.senderId !== state.me.id;
  return (
    <div className={`msg-actions ${asking ? 'visible' : ''}`}>
      {asking ? (
        <button className="small danger" onClick={remove} disabled={busy}>
          {others ? 'Xoá tin của người khác?' : 'Xoá tin này?'}
        </button>
      ) : (
        <button className="icon-btn small-icon" onClick={() => setAsking(true)} title="Xoá tin nhắn" aria-label="Xoá tin nhắn">
          <IconTrash size={15} />
        </button>
      )}
    </div>
  );
}

function RenameDialog({ channel, onClose }: { channel: Channel; onClose: () => void }) {
  const { dispatch, toast } = useStore();
  const [name, setName] = useState(channel.name);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    try {
      const ch = await api.renameChannel(channel.id, name.trim());
      dispatch({ type: 'channelRenamed', channel: ch });
      toast(`Đã đổi tên nhóm thành «${ch.name}»`);
      onClose();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title="Đổi tên nhóm" onClose={onClose}>
      <form className="form" onSubmit={submit}>
        <label>Tên mới
          <input value={name} onChange={(e) => setName(e.target.value)} autoFocus required maxLength={40} />
        </label>
        {channel.isDefault && <p className="muted">Đây là kênh chung gồm tất cả mọi người; đổi tên không ảnh hưởng thành viên.</p>}
        {error && <div className="error">{error}</div>}
        <div className="row-end">
          <button type="button" onClick={onClose}>Huỷ</button>
          <button type="submit" className="primary" disabled={busy || !name.trim() || name.trim() === channel.name}>
            {busy ? 'Đang lưu…' : 'Lưu'}
          </button>
        </div>
      </form>
    </Modal>
  );
}
