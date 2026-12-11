import { useState } from 'react';
import { api } from '../api';
import { useStore } from '../store';
import { applyTheme, loadTheme, THEMES } from '../theme';
import type { User } from '../types';
import { Avatar } from './Avatar';
import { ChangePasswordForm } from './ChangePasswordForm';
import { IconCamera, IconCheck, IconKey, IconLogout, IconTrash } from './icons';
import { Modal } from './Modal';

export function AccountDialog({ onClose, onLogout }: { onClose: () => void; onLogout: () => void }) {
  const { state, dispatch, toast } = useStore();
  const [changing, setChanging] = useState(false);
  const [busy, setBusy] = useState(false);
  const [theme, setTheme] = useState(loadTheme);
  const me = state.me;

  const updated = (u: User) => dispatch({ type: 'userUpdated', user: u });

  const pickAvatar = async () => {
    setBusy(true);
    try {
      const u = await api.pickAndSetAvatar();
      if (u) {
        updated(u);
        toast('Đã cập nhật ảnh đại diện');
      }
    } catch (e) {
      toast((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const removeAvatar = async () => {
    setBusy(true);
    try {
      updated(await api.removeAvatar());
      toast('Đã gỡ ảnh đại diện');
    } catch (e) {
      toast((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  const chooseTheme = (id: string) => {
    applyTheme(id);
    setTheme(id);
  };

  return (
    <Modal title="Tài khoản" onClose={onClose}>
      <div className="account-head">
        <button className="avatar-edit" onClick={pickAvatar} disabled={busy} title="Đổi ảnh đại diện">
          <Avatar user={me} size={64} />
          <span className="avatar-edit-badge"><IconCamera size={14} /></span>
        </button>
        <div className="account-info">
          <div className="account-name">{me.displayName}</div>
          <div className="muted">@{me.username}{me.isAdmin && <> · <span className="account-role">Quản trị</span></>}</div>
          <div className="account-avatar-actions">
            <button className="small" onClick={pickAvatar} disabled={busy}>
              <IconCamera size={14} /> {me.avatarVer ? 'Đổi ảnh' : 'Chọn ảnh đại diện'}
            </button>
            {!!me.avatarVer && (
              <button className="small danger-outline" onClick={removeAvatar} disabled={busy}><IconTrash size={14} /> Gỡ ảnh</button>
            )}
          </div>
        </div>
      </div>

      <div className="section-label">Giao diện</div>
      <div className="theme-grid">
        {THEMES.map((t) => (
          <button key={t.id} className={`theme-option ${theme === t.id ? 'selected' : ''}`} onClick={() => chooseTheme(t.id)}
                  aria-pressed={theme === t.id}>
            <span className="theme-preview" aria-hidden="true">
              <span className="tp-side" style={{ background: t.preview.side }}>
                <i style={{ background: t.preview.accent, width: '80%' }} />
                <i style={{ background: t.preview.line, width: '60%' }} />
                <i style={{ background: t.preview.line, width: '70%' }} />
              </span>
              <span className="tp-chat" style={{ background: t.preview.chat }}>
                <i style={{ background: t.preview.other, width: '60%' }} />
                <i className="mine" />
              </span>
              {theme === t.id && <span className="theme-check"><IconCheck size={12} /></span>}
            </span>
            <span className="theme-name">
              {t.name}
              <span className={`theme-sub ${t.id === THEMES[0].id ? 'default' : ''}`}>{t.sub}</span>
            </span>
          </button>
        ))}
      </div>

      <div className="section-label">Bảo mật</div>
      {changing ? (
        <ChangePasswordForm onDone={() => { setChanging(false); toast('Đã đổi mật khẩu'); }} />
      ) : (
        <div className="account-actions">
          <button onClick={() => setChanging(true)}><span className="key-icon"><IconKey size={16} /></span> Đổi mật khẩu</button>
          <button className="danger-outline" onClick={onLogout}><IconLogout size={16} /> Đăng xuất</button>
        </div>
      )}
    </Modal>
  );
}
