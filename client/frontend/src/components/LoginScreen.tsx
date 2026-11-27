import { useEffect, useState, type FormEvent } from 'react';
import { api } from '../api';
import type { User } from '../types';

export function LoginScreen({ onLogin, notice }: { onLogin: (u: User) => void; notice?: string }) {
  const [server, setServer] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [error, setError] = useState(notice ?? '');
  const [busy, setBusy] = useState(false);
  const [profile, setProfile] = useState('');

  useEffect(() => {
    api.getSettings().then((s) => {
      setServer(s.serverUrl || 'http://');
      setUsername(s.username);
      setProfile(s.profile);
    });
  }, []);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    try {
      onLogin(await api.login(server, username, password));
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="login">
      <form className="login-card" onSubmit={submit}>
        <h1>Chat nội bộ</h1>
        <p className="muted">Đăng nhập bằng tài khoản do quản trị cấp{profile && ` · hồ sơ: ${profile}`}</p>
        <label>
          Địa chỉ máy chủ
          <input value={server} onChange={(e) => setServer(e.target.value)}
                 placeholder="http://chat.congty.local:8443" required />
        </label>
        <label>
          Tên đăng nhập
          <input value={username} onChange={(e) => setUsername(e.target.value)} autoFocus required />
        </label>
        <label>
          Mật khẩu
          <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} required />
        </label>
        {error && <div className="error">{error}</div>}
        <button type="submit" className="primary" disabled={busy}>{busy ? 'Đang đăng nhập…' : 'Đăng nhập'}</button>
      </form>
    </div>
  );
}
