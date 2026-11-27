import { useMemo, useState } from 'react';
import type { User } from '../types';
import { Avatar } from './Avatar';
import { IconSearch } from './icons';

/** Danh sách người có ô tích để chọn, kèm ô tìm kiếm. */
export function UserPicker({ users, selected, onChange, empty = 'Không còn ai để chọn' }: {
  users: User[]; selected: Set<number>; onChange: (s: Set<number>) => void; empty?: string;
}) {
  const [q, setQ] = useState('');
  const list = useMemo(() => {
    const norm = (s: string) => s.normalize('NFD').replace(/[̀-ͯ]/g, '').replace(/đ/gi, 'd').toLowerCase();
    const nq = norm(q.trim());
    return users
      .filter((u) => !nq || norm(u.displayName).includes(nq) || u.username.includes(nq))
      .sort((a, b) => a.displayName.localeCompare(b.displayName, 'vi'));
  }, [users, q]);

  const toggle = (id: number) => {
    const next = new Set(selected);
    if (next.has(id)) next.delete(id); else next.add(id);
    onChange(next);
  };

  return (
    <div className="picker">
      <label className="search">
        <IconSearch size={16} />
        <input value={q} onChange={(e) => setQ(e.target.value)} placeholder="Tìm theo tên…" />
      </label>
      <div className="picker-list">
        {list.length === 0 && <div className="muted center">{users.length ? 'Không tìm thấy' : empty}</div>}
        {list.map((u) => (
          <label key={u.id} className={`picker-item ${selected.has(u.id) ? 'checked' : ''}`}>
            <input type="checkbox" checked={selected.has(u.id)} onChange={() => toggle(u.id)} />
            <Avatar user={u} size={28} showStatus />
            <span className="picker-name">{u.displayName}<span className="muted"> @{u.username}</span></span>
          </label>
        ))}
      </div>
      {selected.size > 0 && <div className="muted">Đã chọn {selected.size} người</div>}
    </div>
  );
}
