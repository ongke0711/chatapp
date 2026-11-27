// Bộ màu cho menu bên trái và màn hình đăng nhập. Người dùng chọn trong Tài khoản → Giao diện;
// lựa chọn lưu trong localStorage của máy (không đồng bộ giữa các máy).

export interface Theme {
  id: string;
  name: string;
  /** Màu xem trước: nền menu, nền phụ, điểm nhấn. */
  swatch: [string, string, string];
}

export const THEMES: Theme[] = [
  { id: 'navy-gold', name: 'Navy đêm & vàng', swatch: ['#0b1530', '#13224a', '#c9a45c'] },
  { id: 'emerald', name: 'Lục bảo & champagne', swatch: ['#062b23', '#0b3d31', '#d4b483'] },
  { id: 'graphite', name: 'Than chì & xanh hoàng gia', swatch: ['#111827', '#1a2233', '#60a5fa'] },
  { id: 'burgundy', name: 'Đỏ rượu vang & vàng hồng', swatch: ['#2a0f1c', '#3a1426', '#e0b48a'] },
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
