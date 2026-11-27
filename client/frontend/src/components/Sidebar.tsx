import { useState, type FormEvent } from 'react';
import { api } from '../api';
import { useStore } from '../store';
import type { User } from '../types';

const connLabel = { online: 'Đã kết nối', connecting: 'Đang kết nối…', offline: 'Mất kết nối' };

export function Sidebar({ onLogout }: { onLogout: () => void }) {
  const { state, dispatch, selectChannel, toast } = useStore();
  const [adding, setAdding] = useState(false);
  const [newName, setNewName] = useState('');

  const groups = state.channels.filter((c) => c.type === 'group');
  const dmByPeer = new Map(state.channels.filter((c) => c.type === 'dm').map((c) => [c.peerId, c]));
  const people = Object.values(state.users).sort((a, b) => {
    if (a.id === state.me.id) return -1;
    if (b.id === state.me.id) return 1;
    return Number(b.online) - Number(a.online) || a.displayName.localeCompare(b.displayName, 'vi');
  });

  const createChannel = async (e: FormEvent) => {
    e.preventDefault();
    try {
      const ch = await api.createChannel(newName);
      dispatch({ type: 'channelAdded', channel: ch });
      selectChannel(ch.id);
      setAdding(false);
      setNewName('');
    } catch (err) {
      toast((err as Error).message);
    }
  };

  const openDM = async (u: User) => {
    const existing = dmByPeer.get(u.id);
    if (existing) return selectChannel(existing.id);
    try {
      const ch = await api.openDM(u.id);
      dispatch({ type: 'channelAdded', channel: ch });
      selectChannel(ch.id);
    } catch (err) {
      toast((err as Error).message);
    }
  };

  const badge = (id?: number) => {
    const n = id != null ? state.unread[id] : 0;
    return n ? <span className="badge">{n > 99 ? '99+' : n}</span> : null;
  };

  return (
    <aside className="sidebar">
      <div className="me">
        <div>
          <div className="me-name">{state.me.displayName}</div>
          <div className={`conn conn-${state.conn}`}>● {connLabel[state.conn]}</div>
        </div>
        <button className="ghost" onClick={onLogout} title="Đăng xuất">Đăng xuất</button>
      </div>

      <div className="section">
        <div className="section-title">
          Kênh
          <button className="ghost small" onClick={() => setAdding(!adding)} title="Tạo kênh">＋</button>
        </div>
        {adding && (
          <form onSubmit={createChannel} className="new-channel">
            <input autoFocus value={newName} onChange={(e) => setNewName(e.target.value)}
                   placeholder="ten-kenh" onKeyDown={(e) => e.key === 'Escape' && setAdding(false)} />
          </form>
        )}
        {groups.map((c) => (
          <button key={c.id} className={`item ${state.activeId === c.id ? 'active' : ''}`}
                  onClick={() => selectChannel(c.id)}>
            <span># {c.name}</span>{badge(c.id)}
          </button>
        ))}
      </div>

      <div className="section grow">
        <div className="section-title">Tin nhắn riêng</div>
        {people.map((u) => {
          const dm = dmByPeer.get(u.id);
          return (
            <button key={u.id} className={`item ${dm && state.activeId === dm.id ? 'active' : ''}`}
                    onClick={() => openDM(u)}>
              <span>
                <span className={`dot ${u.online ? 'on' : ''}`} />
                {u.displayName}{u.id === state.me.id && ' (bạn)'}
              </span>
              {badge(dm?.id)}
            </button>
          );
        })}
      </div>
    </aside>
  );
}
