import { useEffect, useState, type FormEvent } from 'react';
import { api, MIN_PASSWORD, shortServer } from '../api';
import logo from '../assets/logo.png';
import type { User } from '../types';
import { IconServer, IconSettings } from './icons';
import { ServerSettingsDialog } from './ServerSettingsDialog';

type Mode = 'login' | 'register' | 'forgot';

export function LoginScreen({ onLogin, notice }: { onLogin: (u: User) => void; notice?: string }) {
  const [mode, setMode] = useState<Mode>('login');
  const [server, setServer] = useState('');
  const [loaded, setLoaded] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [verifyServer, setVerifyServer] = useState(false);
  const [username, setUsername] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [password, setPassword] = useState('');
  const [password2, setPassword2] = useState('');
  const [error, setError] = useState(notice ?? '');
  const [info, setInfo] = useState('');
  const [busy, setBusy] = useState(false);
  const [profile, setProfile] = useState('');

  useEffect(() => {
    api.getSettings().then((s) => {
      setServer(s.serverUrl);
      setUsername(s.username);
      setProfile(s.profile);
      setLoaded(true);
      if (!s.serverUrl) setSettingsOpen(true); // chưa có địa chỉ nào: hỏi ngay
    });
  }, []);

  const switchMode = (m: Mode) => {
    setMode(m);
    setError('');
    setInfo('');
    setPassword('');
    setPassword2('');
  };

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setError('');
    setInfo('');
    if (!server) {
      setSettingsOpen(true);
      return;
    }
    if (mode === 'register') {
      if (password.length < MIN_PASSWORD) return setError(`Mật khẩu cần ít nhất ${MIN_PASSWORD} ký tự`);
      if (password !== password2) return setError('Hai lần nhập mật khẩu không khớp');
    }
    setBusy(true);
    try {
      if (mode === 'login') {
        onLogin(await api.login(server, username, password));
      } else if (mode === 'register') {
        await api.register(server, username, displayName, password);
        switchMode('login');
        setInfo('Đã gửi đăng ký. Bạn đăng nhập được sau khi quản trị duyệt tài khoản.');
      } else {
        await api.requestPasswordReset(server, username);
        switchMode('login');
        setInfo('Đã gửi yêu cầu. Quản trị sẽ đặt mật khẩu tạm và báo lại cho bạn; '
          + 'lần đăng nhập tới bạn sẽ được yêu cầu đổi mật khẩu.');
      }
    } catch (err) {
      setError((err as Error).message);
      // Lỗi có thể do chứng chỉ máy chủ chưa xác nhận / vừa đổi (vd. máy chủ cũ vừa
      // chuyển sang HTTPS): mở Cài đặt máy chủ để người dùng xác nhận mã.
      api.serverCertificate(server).then((c) => {
        if (c.https && !c.trusted) {
          setVerifyServer(true);
          setSettingsOpen(true);
        }
      }).catch(() => {});
    } finally {
      setBusy(false);
    }
  };

  const titles: Record<Mode, string> = { login: 'Đăng nhập', register: 'Tạo tài khoản mới', forgot: 'Quên mật khẩu' };
  const submitLabel: Record<Mode, [string, string]> = {
    login: ['Đăng nhập', 'Đang đăng nhập…'],
    register: ['Gửi đăng ký', 'Đang gửi…'],
    forgot: ['Gửi yêu cầu cho quản trị', 'Đang gửi…'],
  };

  return (
    <div className="login">
      <div className="login-brand">
        <img className="brand-mark brand-logo-img" src={logo} alt="" draggable={false} />
        <div className="brand-name">Gửi tin nhắn nội bộ</div>
        <div className="brand-sub">Trò chuyện và chia sẻ tài liệu trong công ty</div>
      </div>

      <form className="login-card" onSubmit={submit}>
        <button type="button" className="icon-btn login-settings" onClick={() => setSettingsOpen(true)}
                title="Cài đặt máy chủ" aria-label="Cài đặt máy chủ"><IconSettings /></button>
        <h1>{titles[mode]}</h1>
        {mode === 'register' && <p className="muted">Tài khoản mới cần quản trị duyệt trước khi dùng.</p>}
        {mode === 'forgot' && <p className="muted">Nhập tên đăng nhập, quản trị sẽ đặt lại mật khẩu cho bạn.</p>}
        {profile && <p className="muted">Hồ sơ thử nghiệm: {profile}</p>}

        <label>Tên đăng nhập
          <input value={username} onChange={(e) => setUsername(e.target.value)} autoFocus required
                 autoCapitalize="none" spellCheck={false} placeholder={mode === 'register' ? 'vd. lan.nguyen' : ''} />
        </label>
        {mode === 'register' && (
          <label>Tên hiển thị
            <input value={displayName} onChange={(e) => setDisplayName(e.target.value)} placeholder="vd. Nguyễn Thị Lan" />
          </label>
        )}
        {mode !== 'forgot' && (
          <label>Mật khẩu
            <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} required
                   placeholder={mode === 'register' ? `Ít nhất ${MIN_PASSWORD} ký tự` : ''} />
          </label>
        )}
        {mode === 'register' && (
          <label>Nhập lại mật khẩu
            <input type="password" value={password2} onChange={(e) => setPassword2(e.target.value)} required />
          </label>
        )}

        {error && <div className="error">{error}</div>}
        {info && <div className="info">{info}</div>}
        <button type="submit" className="primary big" disabled={busy || !loaded}>
          {busy ? submitLabel[mode][1] : submitLabel[mode][0]}
        </button>

        <div className="login-links">
          {mode === 'login' ? (
            <>
              <button type="button" className="link" onClick={() => switchMode('register')}>Tạo tài khoản mới</button>
              <button type="button" className="link" onClick={() => switchMode('forgot')}>Quên mật khẩu?</button>
            </>
          ) : (
            <button type="button" className="link" onClick={() => switchMode('login')}>← Quay lại đăng nhập</button>
          )}
        </div>

        <button type="button" className="server-line" onClick={() => setSettingsOpen(true)}>
          <IconServer size={14} />
          {server ? <>Máy chủ: {shortServer(server)}</> : <>Chưa đặt địa chỉ máy chủ — bấm để cài đặt</>}
        </button>
      </form>

      {settingsOpen && (
        <ServerSettingsDialog current={server} verify={verifyServer}
                              onClose={() => { setSettingsOpen(false); setVerifyServer(false); }}
                              onSaved={(url) => { setServer(url); setSettingsOpen(false); setVerifyServer(false); setError(''); }} />
      )}
    </div>
  );
}
