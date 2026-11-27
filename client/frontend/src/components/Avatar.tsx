import type { User } from '../types';

const COLORS = ['#2563eb', '#7c3aed', '#db2777', '#ea580c', '#16a34a', '#0891b2', '#4f46e5', '#b45309', '#0d9488', '#be123c'];

/** Chữ cái đầu của tên gọi (từ cuối, theo cách gọi tên tiếng Việt). */
export function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return '?';
  const last = words[words.length - 1];
  return (last[0] ?? '?').toUpperCase();
}

export function Avatar({ user, size = 32, showStatus }: { user?: User; size?: number; showStatus?: boolean }) {
  const name = user?.displayName ?? '?';
  const color = user ? COLORS[user.id % COLORS.length] : '#9ca3af';
  return (
    <span className="avatar" style={{ width: size, height: size, background: color, fontSize: size * 0.42 }}
          title={name}>
      {initials(name)}
      {showStatus && <span className={`avatar-status ${user?.online ? 'on' : ''}`} />}
    </span>
  );
}
