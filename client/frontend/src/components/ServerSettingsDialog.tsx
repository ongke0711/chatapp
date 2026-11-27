import { useState, type FormEvent } from 'react';
import { api } from '../api';
import { Modal } from './Modal';

/** Nhập, kiểm tra và lưu địa chỉ máy chủ (lưu vào cấu hình, nhớ cho lần sau). */
export function ServerSettingsDialog({ current, onClose, onSaved }: {
  current: string; onClose: () => void; onSaved: (url: string) => void;
}) {
  const [url, setUrl] = useState(current || 'http://');
  const [state, setState] = useState<{ kind: 'idle' | 'busy' | 'ok' | 'error'; text?: string }>({ kind: 'idle' });

  const check = async () => {
    setState({ kind: 'busy', text: 'Đang kiểm tra…' });
    try {
      await api.checkServer(url);
      setState({ kind: 'ok', text: 'Kết nối được tới máy chủ.' });
    } catch (e) {
      setState({ kind: 'error', text: (e as Error).message });
    }
  };

  const save = async (e: FormEvent) => {
    e.preventDefault();
    setState({ kind: 'busy', text: 'Đang kiểm tra…' });
    try {
      onSaved(await api.saveServerUrl(url));
    } catch (err) {
      setState({ kind: 'error', text: (err as Error).message });
    }
  };

  return (
    <Modal title="Cài đặt máy chủ" onClose={onClose}>
      <form className="form" onSubmit={save}>
        <label>Địa chỉ máy chủ
          <input value={url} onChange={(e) => { setUrl(e.target.value); setState({ kind: 'idle' }); }}
                 placeholder="http://192.168.1.10:8443" autoFocus required />
        </label>
        <p className="muted">Hỏi quản trị địa chỉ máy chủ chat của công ty, ví dụ <code>http://192.168.1.10:8443</code>.
          Địa chỉ được lưu lại cho các lần mở sau.</p>
        {state.text && <div className={state.kind === 'error' ? 'error' : state.kind === 'ok' ? 'ok' : 'muted'}>{state.text}</div>}
        <div className="row-end">
          <button type="button" onClick={check} disabled={state.kind === 'busy'}>Kiểm tra kết nối</button>
          <button type="submit" className="primary" disabled={state.kind === 'busy'}>Lưu</button>
        </div>
      </form>
    </Modal>
  );
}
