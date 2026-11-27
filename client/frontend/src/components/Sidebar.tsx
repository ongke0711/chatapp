import { useState } from 'react';
import { api } from '../api';
import { useStore } from '../store';
import type { User } from '../types';
import { AccountDialog } from './AccountDialog';
import { AdminPanel } from './AdminPanel';
import { Avatar } from './Avatar';
import logo from '../assets/logo.png';
import { IconPlus, IconSettings, IconShield, IconUsers } from './icons';
import { NewGroupDialog } from './NewGroupDialog';

const connLabel = { online: 'Đã kết nối', connecting: 'Đang kết nối…', offline: 'Mất kết nối' };

export function Sidebar({ onLogout }: { onLogout: () => void }) {
  const { state, dispatch, selectChannel, toast } = useStore();
  const [dialog, setDialog] = useState<'group' | 'account' | 'admin' | null>(null);

  const groups = state.channels.filter((c) => c.type === 'group');
  const dmByPeer = new Map(state.channels.filter((c) => c.type === 'dm').map((c) => [c.peerId, c]));
  const people = Object.values(state.users)
    .filter((u) => !u.disabled || dmByPeer.has(u.id)) // người bị vô hiệu hoá chỉ hiện nếu đã có cuộc trò chuyện
    .sort((a, b) => {
      if (a.id === state.me.id) return -1;
      if (b.id === state.me.id) return 1;
      return Number(b.online) - Number(a.online) || a.displayName.localeCompare(b.displayName, 'vi');
    });
  const pendingTotal = state.pending.pendingUsers + state.pending.resetRequests;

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
      <div className="side-brand">
        <img className="brand-logo" src={logo} alt="" draggable={false} />
        <span className="brand-text">
          <span className="brand-title">Gửi tin nhắn nội bộ</span>
          <span className="brand-tag">Kết nối · Chia sẻ · Bảo mật</span>
        </span>
      </div>

      <button className="me" onClick={() => setDialog('account')} title="Tài khoản">
        <Avatar user={{ ...state.me, online: state.conn === 'online' }} size={36} showStatus />
        <span className="me-text">
          <span className="me-name">{state.me.displayName}</span>
          <span className={`conn conn-${state.conn}`}>{connLabel[state.conn]}</span>
        </span>
      </button>

      <nav className="side-scroll">
        <div className="section-title">
          <span>Nhóm</span>
          <button className="side-icon-btn" onClick={() => setDialog('group')} title="Tạo nhóm mới" aria-label="Tạo nhóm mới">
            <IconPlus size={16} />
          </button>
        </div>
        {groups.map((c) => (
          <button key={c.id} className={`item ${state.activeId === c.id ? 'active' : ''}`} onClick={() => selectChannel(c.id)}>
            <span className="item-main"><span className="item-icon group-icon"><IconUsers size={15} /></span><span className="item-name">{c.name}</span></span>
            {badge(c.id)}
          </button>
        ))}

        <div className="section-title"><span>Tin nhắn riêng</span></div>
        {people.map((u) => {
          const dm = dmByPeer.get(u.id);
          return (
            <button key={u.id} className={`item ${dm && state.activeId === dm.id ? 'active' : ''} ${u.disabled ? 'item-disabled' : ''}`}
                    onClick={() => openDM(u)} disabled={u.disabled && !dm}>
              <span className="item-main">
                <Avatar user={u} size={26} showStatus />
                <span className="item-name">{u.displayName}{u.id === state.me.id && ' (bạn)'}</span>
              </span>
              {badge(dm?.id)}
            </button>
          );
        })}
      </nav>

      <div className="side-foot">
        {state.me.isAdmin && (
          <button className="foot-btn" onClick={() => setDialog('admin')}>
            <IconShield size={16} /> Quản trị
            {pendingTotal > 0 && <span className="badge">{pendingTotal}</span>}
          </button>
        )}
        <button className="foot-btn" onClick={() => setDialog('account')}><IconSettings size={16} /> Tài khoản</button>
      </div>

      {dialog === 'group' && <NewGroupDialog onClose={() => setDialog(null)} />}
      {dialog === 'account' && <AccountDialog onClose={() => setDialog(null)} onLogout={onLogout} />}
      {dialog === 'admin' && <AdminPanel onClose={() => setDialog(null)} />}
    </aside>
  );
}
