import { useState } from 'react';
import { avatarURL } from '../api';
import type { User } from '../types';

const COLORS = ['#2563eb', '#7c3aed', '#db2777', '#ea580c', '#16a34a', '#0891b2', '#4f46e5', '#b45309', '#0d9488', '#be123c'];

/** Chữ cái đầu của tên gọi (từ cuối, theo cách gọi tên tiếng Việt). */
export function initials(name: string): string {
  const words = name.trim().split(/\s+/).filter(Boolean);
  if (words.length === 0) return '?';
  const last = words[words.length - 1];
  return (last[0] ?? '?').toUpperCase();
}

/** Ảnh đại diện nếu có (avatarVer > 0), không thì chữ cái đầu trên nền màu. */
export function Avatar({ user, size = 32, showStatus }: { user?: User; size?: number; showStatus?: boolean }) {
  const name = user?.displayName ?? '?';
  const color = user ? COLORS[user.id % COLORS.length] : '#9ca3af';
  const src = user && user.avatarVer ? avatarURL(user) : '';
  const [failed, setFailed] = useState('');
  const showImg = src && failed !== src;
  return (
    <span className="avatar" style={{ width: size, height: size, background: showImg ? 'transparent' : color, fontSize: size * 0.42 }}
          title={name}>
      {showImg ? <img src={src} alt="" draggable={false} onError={() => setFailed(src)} /> : initials(name)}
      {showStatus && <span className={`avatar-status ${user?.online ? 'on' : ''}`} />}
    </span>
  );
}
