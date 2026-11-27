import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { api, baseName, events, formatSize, MIN_PASSWORD, randomPassword } from '../api';
import { useStore } from '../store';
import type { AdminUser } from '../types';
import { Avatar } from './Avatar';
import { IconCheck, IconCopy, IconDatabase, IconDownload, IconKey, IconSearch, IconUpload, IconUserPlus, IconX } from './icons';
import { Modal } from './Modal';

type Tab = 'pending' | 'resets' | 'users' | 'backup';

const dateFmt = new Intl.DateTimeFormat('vi-VN', { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit' });

export function AdminPanel({ onClose }: { onClose: () => void }) {
  const { state, toast } = useStore();
  const [users, setUsers] = useState<AdminUser[]>([]);
  const [loading, setLoading] = useState(true);
  const [tab, setTab] = useState<Tab>('pending');
  const [q, setQ] = useState('');
  const [creating, setCreating] = useState(false);

  const load = async () => {
    try {
      setUsers(await api.adminUsers());
    } catch (e) {
      toast((e as Error).message);
    } finally {
      setLoading(false);
    }
  };

  // Tải khi mở và mỗi khi có đăng ký / yêu cầu mới.
  useEffect(() => { load(); /* eslint-disable-next-line react-hooks/exhaustive-deps */ }, [state.adminTick]);

  const pending = users.filter((u) => u.status === 'pending');
  const resets = users.filter((u) => u.status === 'active' && u.resetRequested);
  const accounts = useMemo(() => {
    const nq = q.trim().toLowerCase();
    return users.filter((u) => u.status !== 'pending'
      && (!nq || u.displayName.toLowerCase().includes(nq) || u.username.includes(nq)));
  }, [users, q]);

  const run = async (fn: () => Promise<void>, done: string) => {
    try {
      await fn();
      toast(done);
      await load();
    } catch (e) {
      toast((e as Error).message);
    }
  };

  return (
    <Modal title="Quản trị tài khoản" onClose={onClose} wide>
      <div className="tabs">
        <button className={tab === 'pending' ? 'active' : ''} onClick={() => setTab('pending')}>
          Chờ duyệt {pending.length > 0 && <span className="badge">{pending.length}</span>}
        </button>
        <button className={tab === 'resets' ? 'active' : ''} onClick={() => setTab('resets')}>
          Quên mật khẩu {resets.length > 0 && <span className="badge">{resets.length}</span>}
        </button>
        <button className={tab === 'users' ? 'active' : ''} onClick={() => setTab('users')}>
          Tất cả tài khoản <span className="muted">({accounts.length})</span>
        </button>
        <button className={tab === 'backup' ? 'active' : ''} onClick={() => setTab('backup')}>
          <IconDatabase size={14} /> Sao lưu
        </button>
      </div>

      {tab === 'backup' && <BackupTab />}

      {loading && tab !== 'backup' && <div className="muted center">Đang tải…</div>}

      {!loading && tab === 'pending' && (
        <div className="admin-list">
          {pending.length === 0 && <div className="muted center">Không có tài khoản nào chờ duyệt.</div>}
          {pending.map((u) => (
            <div key={u.id} className="admin-row">
              <UserCell u={u} extra={`Đăng ký lúc ${dateFmt.format(new Date(u.createdAt))}`} />
              <div className="row-actions">
                <button className="primary small" onClick={() => run(() => api.approveUser(u.id), `Đã duyệt ${u.displayName}`)}>
                  <IconCheck size={14} /> Duyệt
                </button>
                <ConfirmButton label="Từ chối" confirm="Xoá đăng ký?"
                               onConfirm={() => run(() => api.deleteUser(u.id), `Đã từ chối ${u.username}`)} />
              </div>
            </div>
          ))}
        </div>
      )}

      {!loading && tab === 'resets' && (
        <div className="admin-list">
          {resets.length === 0 && <div className="muted center">Không có yêu cầu đặt lại mật khẩu nào.</div>}
          {resets.map((u) => (
            <div key={u.id} className="admin-row column">
              <UserCell u={u} extra="Đã yêu cầu đặt lại mật khẩu" />
              <PasswordSetter user={u} onDone={load} />
            </div>
          ))}
        </div>
      )}

      {!loading && tab === 'users' && (
        <>
          <div className="admin-toolbar">
            <label className="search grow">
              <IconSearch size={16} />
              <input value={q} onChange={(e) => setQ(e.target.value)} placeholder="Tìm tài khoản…" />
            </label>
            <button className="primary" onClick={() => setCreating(!creating)}><IconUserPlus size={16} /> Tạo tài khoản</button>
          </div>
          {creating && <CreateUserForm onDone={() => { setCreating(false); load(); }} />}
          <div className="admin-list">
            {accounts.map((u) => <AccountRow key={u.id} u={u} self={u.id === state.me.id} run={run} reload={load} />)}
          </div>
        </>
      )}
    </Modal>
  );
}

function UserCell({ u, extra }: { u: AdminUser; extra?: string }) {
  return (
    <div className="user-cell">
      <Avatar user={u} size={34} showStatus={u.status === 'active'} />
      <div>
        <div className="user-cell-name">
          {u.displayName}
          {u.isAdmin && <span className="tag">Quản trị</span>}
          {u.status === 'disabled' && <span className="tag tag-muted">Đã vô hiệu hoá</span>}
          {u.mustChangePassword && <span className="tag tag-warn">Mật khẩu tạm</span>}
        </div>
        <div className="muted">@{u.username}{extra && ` · ${extra}`}</div>
      </div>
    </div>
  );
}

function AccountRow({ u, self, run, reload }: {
  u: AdminUser; self: boolean; run: (fn: () => Promise<void>, done: string) => Promise<void>; reload: () => void;
}) {
  const [resetting, setResetting] = useState(false);
  return (
    <div className={`admin-row ${resetting ? 'column' : ''}`}>
      <UserCell u={u} />
      {u.status === 'active' && !self && !resetting && (
        <div className="row-actions">
          <button className="small" onClick={() => setResetting(true)}><IconKey size={14} /> Đặt lại mật khẩu</button>
          <ConfirmButton label="Vô hiệu hoá" confirm="Chắc chắn?"
                         onConfirm={() => run(() => api.deleteUser(u.id), `Đã vô hiệu hoá ${u.displayName}`)} />
        </div>
      )}
      {self && <span className="muted">Tài khoản của bạn</span>}
      {resetting && <PasswordSetter user={u} onDone={() => { setResetting(false); reload(); }} onCancel={() => setResetting(false)} />}
    </div>
  );
}

/** Đặt mật khẩu tạm (sinh sẵn ngẫu nhiên), sau đó hiện để quản trị sao chép gửi cho người dùng. */
function PasswordSetter({ user, onDone, onCancel }: { user: AdminUser; onDone: () => void; onCancel?: () => void }) {
  const { toast } = useStore();
  const [pw, setPw] = useState(() => randomPassword());
  const [done, setDone] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    if (pw.length < MIN_PASSWORD) return toast(`Mật khẩu cần ít nhất ${MIN_PASSWORD} ký tự`);
    setBusy(true);
    try {
      await api.adminSetPassword(user.id, pw);
      setDone(pw);
    } catch (err) {
      toast((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  if (done) {
    return (
      <div className="pw-done">
        <span>Mật khẩu tạm của <b>{user.displayName}</b>: <code className="pw">{done}</code></span>
        <button className="small" onClick={() => api.copy(done).then(() => toast('Đã sao chép'))}><IconCopy size={14} /> Sao chép</button>
        <span className="muted">Gửi cho người dùng; họ sẽ phải đổi khi đăng nhập.</span>
        <button className="small primary" onClick={onDone}>Xong</button>
      </div>
    );
  }
  return (
    <form className="pw-setter" onSubmit={submit}>
      <input value={pw} onChange={(e) => setPw(e.target.value)} aria-label="Mật khẩu tạm" spellCheck={false} />
      <button type="button" className="small" onClick={() => setPw(randomPassword())}>Tạo ngẫu nhiên</button>
      <button type="submit" className="small primary" disabled={busy}>Đặt mật khẩu tạm</button>
      {onCancel && <button type="button" className="small" onClick={onCancel}>Huỷ</button>}
    </form>
  );
}

function CreateUserForm({ onDone }: { onDone: () => void }) {
  const { toast } = useStore();
  const [username, setUsername] = useState('');
  const [displayName, setDisplayName] = useState('');
  const [pw, setPw] = useState(() => randomPassword());
  const [isAdmin, setIsAdmin] = useState(false);
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    try {
      const u = await api.adminCreateUser(username, displayName, pw, isAdmin);
      await api.copy(`Tên đăng nhập: ${u.username}\nMật khẩu: ${pw}`);
      toast(`Đã tạo ${u.displayName} (đã sao chép tên đăng nhập và mật khẩu)`);
      onDone();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <form className="create-user" onSubmit={submit}>
      <input value={username} onChange={(e) => setUsername(e.target.value)} placeholder="Tên đăng nhập" required autoFocus
             autoCapitalize="none" spellCheck={false} />
      <input value={displayName} onChange={(e) => setDisplayName(e.target.value)} placeholder="Tên hiển thị" />
      <input value={pw} onChange={(e) => setPw(e.target.value)} placeholder="Mật khẩu" required spellCheck={false} />
      <label className="check"><input type="checkbox" checked={isAdmin} onChange={(e) => setIsAdmin(e.target.checked)} /> Quản trị</label>
      <button type="submit" className="primary" disabled={busy}>Tạo</button>
      {error && <div className="error full">{error}</div>}
    </form>
  );
}

const fullFmt = new Intl.DateTimeFormat('vi-VN', { day: '2-digit', month: '2-digit', year: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });

/** Sao lưu toàn bộ dữ liệu (tin nhắn, tài khoản, file) ra một file .zip và phục hồi từ file đó. */
function BackupTab() {
  const { toast } = useStore();
  const [busy, setBusy] = useState<'' | 'backup' | 'restore'>('');
  const [lastBackup, setLastBackup] = useState('');
  const [restoreFile, setRestoreFile] = useState('');
  const [confirmText, setConfirmText] = useState('');
  const [progress, setProgress] = useState<{ sent: number; total: number } | null>(null);
  const [result, setResult] = useState('');

  useEffect(() => events.onUploadProgress((p) => { if (p.key === 'restore') setProgress(p); }), []);

  const backup = async () => {
    setBusy('backup');
    try {
      const path = await api.adminBackup();
      if (path) {
        setLastBackup(path);
        toast('Đã sao lưu xong');
      }
    } catch (e) {
      toast((e as Error).message);
    } finally {
      setBusy('');
    }
  };

  const pick = async () => {
    try {
      const path = await api.pickBackupFile();
      if (path) { setRestoreFile(path); setConfirmText(''); setResult(''); }
    } catch (e) {
      toast((e as Error).message);
    }
  };

  const restore = async () => {
    setBusy('restore');
    setProgress(null);
    try {
      const r = await api.adminRestore(restoreFile);
      setResult(`Đã phục hồi bản sao lưu lúc ${fullFmt.format(new Date(r.backupCreatedAt))}. `
        + `Dữ liệu trước khi phục hồi được giữ trên máy chủ tại: ${r.previousDataDir}`);
      setRestoreFile('');
      setConfirmText('');
    } catch (e) {
      toast((e as Error).message);
    } finally {
      setBusy('');
      setProgress(null);
    }
  };

  return (
    <div className="backup">
      <section className="backup-card">
        <div className="backup-icon"><IconDownload size={20} /></div>
        <div className="backup-main">
          <h3>Sao lưu dữ liệu</h3>
          <p className="muted">Tải về một file .zip gồm toàn bộ tài khoản, nhóm, tin nhắn, file đính kèm và ảnh đại diện.
            Có thể sao lưu khi máy chủ đang chạy. Nên sao lưu định kỳ và cất file ở nơi an toàn (chứa dữ liệu nội bộ).</p>
          {lastBackup && <p className="ok">Đã lưu: {lastBackup} <button className="link" onClick={() => api.revealInFolder(lastBackup)}>Mở thư mục</button></p>}
        </div>
        <button className="primary" onClick={backup} disabled={!!busy}>
          {busy === 'backup' ? 'Đang sao lưu…' : 'Sao lưu ngay'}
        </button>
      </section>

      <section className="backup-card warn">
        <div className="backup-icon"><IconUpload size={20} /></div>
        <div className="backup-main">
          <h3>Phục hồi từ bản sao lưu</h3>
          <p className="muted">Thay <b>toàn bộ</b> dữ liệu hiện tại bằng dữ liệu trong file sao lưu. Tin nhắn gửi sau thời điểm sao lưu sẽ mất
            khỏi ứng dụng (máy chủ vẫn giữ bản cũ trong thư mục <code>before-restore-…</code>). Mọi người sẽ bị ngắt kết nối và
            có thể phải đăng nhập lại.</p>
          {restoreFile && (
            <div className="restore-confirm">
              <div>File: <b>{baseName(restoreFile)}</b></div>
              <label>Gõ <b>PHUC HOI</b> để xác nhận
                <input value={confirmText} onChange={(e) => setConfirmText(e.target.value)} spellCheck={false} autoFocus />
              </label>
              {progress && progress.total > 0 && (
                <div className="muted">Đang gửi {formatSize(progress.sent)} / {formatSize(progress.total)}
                  {progress.sent >= progress.total && ' · máy chủ đang kiểm tra và phục hồi…'}</div>
              )}
              <div className="row-end">
                <button onClick={() => setRestoreFile('')} disabled={busy === 'restore'}>Huỷ</button>
                <button className="danger" onClick={restore}
                        disabled={busy === 'restore' || confirmText.trim().toUpperCase() !== 'PHUC HOI'}>
                  {busy === 'restore' ? 'Đang phục hồi…' : 'Phục hồi'}
                </button>
              </div>
            </div>
          )}
          {result && <p className="info">{result}</p>}
        </div>
        {!restoreFile && <button onClick={pick} disabled={!!busy}>Chọn file…</button>}
      </section>
    </div>
  );
}

/** Nút hai bước: bấm lần đầu hiện câu hỏi xác nhận, bấm lần nữa mới thực hiện. */
export function ConfirmButton({ label, confirm, onConfirm }: { label: string; confirm: string; onConfirm: () => void }) {
  const [asking, setAsking] = useState(false);
  useEffect(() => {
    if (!asking) return;
    const t = window.setTimeout(() => setAsking(false), 4000);
    return () => window.clearTimeout(t);
  }, [asking]);
  return asking ? (
    <button className="small danger" onClick={() => { setAsking(false); onConfirm(); }}>{confirm}</button>
  ) : (
    <button className="small danger-outline" onClick={() => setAsking(true)}><IconX size={14} /> {label}</button>
  );
}
