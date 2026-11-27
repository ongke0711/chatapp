import { useState } from 'react';
import { useStore } from '../store';
import { Avatar } from './Avatar';
import { ChangePasswordForm } from './ChangePasswordForm';
import { IconLogout } from './icons';
import { Modal } from './Modal';

export function AccountDialog({ onClose, onLogout }: { onClose: () => void; onLogout: () => void }) {
  const { state, toast } = useStore();
  const [changing, setChanging] = useState(false);
  const me = state.me;

  return (
    <Modal title="Tài khoản" onClose={onClose}>
      <div className="account-head">
        <Avatar user={me} size={48} />
        <div>
          <div className="account-name">{me.displayName}</div>
          <div className="muted">@{me.username}{me.isAdmin && ' · Quản trị'}</div>
        </div>
      </div>
      {changing ? (
        <ChangePasswordForm onDone={() => { setChanging(false); toast('Đã đổi mật khẩu'); }} />
      ) : (
        <div className="stack">
          <button onClick={() => setChanging(true)}>Đổi mật khẩu</button>
          <button className="danger-outline" onClick={onLogout}><IconLogout size={16} /> Đăng xuất</button>
        </div>
      )}
    </Modal>
  );
}
