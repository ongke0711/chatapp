// Ba giao diện cho toàn ứng dụng. Người dùng chọn trong Tài khoản → Giao diện;
// lựa chọn lưu trong localStorage của máy (không đồng bộ giữa các máy).
// Máy đã chọn một bộ màu cũ (lục bảo, than chì, đỏ rượu) sẽ tự về Navy & Ngà.

export interface Theme {
  id: string;
  name: string;
  /** Mô tả ngắn dưới tên: Mặc định, Sáng, Tối. */
  sub: string;
  /** Màu cho hình xem trước: menu, nền chat, tin người khác, vạch nhấn, gạch chữ trong menu. */
  preview: { side: string; chat: string; other: string; accent: string; line: string };
}

export const THEMES: Theme[] = [
  { id: 'navy-gold', name: 'Navy & Ngà', sub: 'Mặc định',
    preview: { side: '#0f1b33', chat: '#f7f5f0', other: '#ffffff', accent: '#b8935a', line: 'rgba(255,255,255,.25)' } },
  { id: 'pearl', name: 'Ngọc trai', sub: 'Sáng',
    preview: { side: '#f1efea', chat: '#ffffff', other: '#e6e9ee', accent: '#b8935a', line: 'rgba(15,27,51,.18)' } },
  { id: 'night', name: 'Than đêm', sub: 'Tối',
    preview: { side: '#0b0e13', chat: '#151a21', other: '#2a313c', accent: '#c9a66b', line: 'rgba(255,255,255,.2)' } },
];

export const DEFAULT_THEME = THEMES[0].id;
const KEY = 'chatapp.theme';

export function loadTheme(): string {
  try {
    const t = localStorage.getItem(KEY);
    if (t && THEMES.some((x) => x.id === t)) return t;
  } catch { /* localStorage không dùng được */ }
  return DEFAULT_THEME;
}

export function applyTheme(id: string) {
  document.documentElement.dataset.theme = id;
  try { localStorage.setItem(KEY, id); } catch { /* bỏ qua */ }
}
