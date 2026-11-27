import { useEffect, useMemo, useState, type FormEvent } from 'react';
import { api, MIN_PASSWORD, randomPassword } from '../api';
import { useStore } from '../store';
import type { AdminUser } from '../types';
import { Avatar } from './Avatar';
import { IconCheck, IconCopy, IconKey, IconSearch, IconUserPlus, IconX } from './icons';
import { Modal } from './Modal';

type Tab = 'pending' | 'resets' | 'users';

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
      </div>

      {loading && <div className="muted center">Đang tải…</div>}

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
