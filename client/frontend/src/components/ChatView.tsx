import { useLayoutEffect, useRef, useState } from 'react';
import { useStore } from '../store';
import type { Message } from '../types';
import { AttachmentView } from './AttachmentView';
import { Avatar } from './Avatar';
import { Composer } from './Composer';
import { IconChat, IconHash, IconUsers } from './icons';
import { MembersPanel } from './MembersPanel';

const timeFmt = new Intl.DateTimeFormat('vi-VN', { hour: '2-digit', minute: '2-digit' });
const dayFmt = new Intl.DateTimeFormat('vi-VN', { weekday: 'long', day: '2-digit', month: '2-digit', year: 'numeric' });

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
            {isGroup ? <span className="title-icon"><IconHash size={18} /></span> : <Avatar user={peer} size={34} showStatus />}
            <div>
              <div className="chat-name">{title}</div>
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
            return (
              <div key={m.id}>
                {newDay && <div className="day"><span>{dayFmt.format(new Date(m.createdAt))}</span></div>}
                <div className={`msg ${mine ? 'mine' : ''} ${head ? 'msg-head' : ''}`}>
                  {!mine && <div className="msg-avatar">{head && <Avatar user={sender} size={34} />}</div>}
                  <div className="msg-body">
                    {head && (
                      <div className="msg-meta">
                        {!mine && <strong>{sender?.displayName ?? `#${m.senderId}`}</strong>}
                        <span className="muted">{timeFmt.format(new Date(m.createdAt))}</span>
                      </div>
                    )}
                    {m.text && <div className="bubble">{m.text}</div>}
                    {m.attachments.map((a) => <AttachmentView key={a.id} att={a} />)}
                  </div>
                </div>
              </div>
            );
          })}
        </div>
        <Composer channelId={channel.id} placeholder={isGroup ? `Nhắn vào #${channel.name}` : `Nhắn cho ${title}`} />
      </main>
      {isGroup && showMembers && <MembersPanel channel={channel} onClose={() => setShowMembers(false)} />}
    </div>
  );
}
