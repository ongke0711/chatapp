import { useState, type FormEvent } from 'react';
import { api, MIN_PASSWORD } from '../api';
import type { User } from '../types';

/** Form đổi mật khẩu (dùng ở màn hình bắt buộc đổi và trong hộp Tài khoản). */
export function ChangePasswordForm({ onDone, oldLabel = 'Mật khẩu hiện tại', submitLabel = 'Đổi mật khẩu' }: {
  onDone: (u: User) => void; oldLabel?: string; submitLabel?: string;
}) {
  const [oldPw, setOldPw] = useState('');
  const [pw, setPw] = useState('');
  const [pw2, setPw2] = useState('');
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setError('');
    if (pw.length < MIN_PASSWORD) return setError(`Mật khẩu mới cần ít nhất ${MIN_PASSWORD} ký tự`);
    if (pw !== pw2) return setError('Hai lần nhập mật khẩu mới không khớp');
    setBusy(true);
    try {
      onDone(await api.changePassword(oldPw, pw));
      setOldPw(''); setPw(''); setPw2('');
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <form className="form" onSubmit={submit}>
      <label>{oldLabel}
        <input type="password" value={oldPw} onChange={(e) => setOldPw(e.target.value)} required autoFocus />
      </label>
      <label>Mật khẩu mới
        <input type="password" value={pw} onChange={(e) => setPw(e.target.value)} required
               placeholder={`Ít nhất ${MIN_PASSWORD} ký tự`} />
      </label>
      <label>Nhập lại mật khẩu mới
        <input type="password" value={pw2} onChange={(e) => setPw2(e.target.value)} required />
      </label>
      {error && <div className="error">{error}</div>}
      <button type="submit" className="primary" disabled={busy}>{busy ? 'Đang lưu…' : submitLabel}</button>
    </form>
  );
}
