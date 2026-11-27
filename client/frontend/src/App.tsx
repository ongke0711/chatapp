import { useEffect, useState } from 'react';
import { api, events } from './api';
import { ChangePasswordForm } from './components/ChangePasswordForm';
import { ChatView } from './components/ChatView';
import { IconKey } from './components/icons';
import { LoginScreen } from './components/LoginScreen';
import { Sidebar } from './components/Sidebar';
import { StoreProvider, useStore } from './store';
import type { User } from './types';

export default function App() {
  const [me, setMe] = useState<User | null>(null);
  const [booting, setBooting] = useState(true);
  const [notice, setNotice] = useState('');

  useEffect(() => {
    // Mở app: thử đăng nhập lại bằng token đã lưu.
    api.restoreSession()
      .then((u) => setMe(u))
      .catch((e) => setNotice((e as Error).message))
      .finally(() => setBooting(false));
    return events.onAuthExpired(() => {
      setMe(null);
      setNotice('Phiên đăng nhập đã kết thúc (hết hạn, mật khẩu được đặt lại hoặc tài khoản bị khoá). Vui lòng đăng nhập lại.');
    });
  }, []);

  const logout = async () => {
    await api.logout();
    setNotice('');
    setMe(null);
  };

  if (booting) return <div className="login"><div className="muted">Đang khởi động…</div></div>;
  if (!me) return <LoginScreen key={notice} notice={notice} onLogin={(u) => { setNotice(''); setMe(u); }} />;
  if (me.mustChangePassword) return <ForcedPasswordChange me={me} onDone={setMe} onLogout={logout} />;

  return (
    // key: đổi tài khoản thì dựng lại toàn bộ state
    <StoreProvider key={me.id} me={me}>
      <Layout onLogout={logout} />
    </StoreProvider>
  );
}

/** Đăng nhập bằng mật khẩu tạm do quản trị đặt: phải đổi mật khẩu trước khi vào chat. */
function ForcedPasswordChange({ me, onDone, onLogout }: { me: User; onDone: (u: User) => void; onLogout: () => void }) {
  return (
    <div className="login">
      <div className="login-card">
        <div className="brand-mark small"><IconKey size={22} /></div>
        <h1>Đặt mật khẩu mới</h1>
        <p className="muted">Chào {me.displayName}, bạn đang dùng mật khẩu tạm do quản trị cấp. Hãy đặt mật khẩu mới để tiếp tục.</p>
        <ChangePasswordForm onDone={onDone} oldLabel="Mật khẩu tạm" submitLabel="Lưu và vào chat" />
        <button type="button" className="link" onClick={onLogout}>Đăng xuất</button>
      </div>
    </div>
  );
}

function Layout({ onLogout }: { onLogout: () => void }) {
  const { state } = useStore();
  return (
    <div className="layout">
      <Sidebar onLogout={onLogout} />
      <ChatView />
      {state.toast && <div className="toast">{state.toast}</div>}
    </div>
  );
}
