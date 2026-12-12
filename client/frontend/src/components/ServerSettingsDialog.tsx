import { useEffect, useState, type FormEvent } from 'react';
import { api } from '../api';
import type { ServerCert } from '../types';
import { Modal } from './Modal';

type State = { kind: 'idle' | 'busy' | 'ok' | 'error'; text?: string };

/**
 * Nhập, kiểm tra và lưu địa chỉ máy chủ (lưu vào cấu hình, nhớ cho lần sau).
 * Máy chủ HTTPS dùng chứng chỉ tự ký: lần đầu hiện mã xác nhận để người dùng so
 * với mã trên máy chủ rồi bấm tin cậy; client ghi nhớ mã và từ chối nếu mã đổi.
 * verify=true: kiểm tra ngay khi mở (màn hình đăng nhập mở khi gặp lỗi chứng chỉ).
 */
export function ServerSettingsDialog({ current, verify, onClose, onSaved }: {
  current: string; verify?: boolean; onClose: () => void; onSaved: (url: string) => void;
}) {
  const [url, setUrl] = useState(current || 'https://');
  const [state, setState] = useState<State>({ kind: 'idle' });
  const [pending, setPending] = useState<ServerCert | null>(null); // chờ người dùng xác nhận mã

  // inspect kiểm tra bảo mật; trả về cert đã tin được, hoặc null nếu cần xác nhận/đã lỗi.
  const inspect = async (): Promise<ServerCert | null> => {
    setPending(null);
    setState({ kind: 'busy', text: 'Đang kiểm tra…' });
    try {
      const cert = await api.serverCertificate(url);
      if (cert.url !== url) setUrl(cert.url);
      if (cert.https && !cert.trusted) {
        setPending(cert);
        setState({ kind: 'idle' });
        return null;
      }
      return cert;
    } catch (e) {
      setState({ kind: 'error', text: (e as Error).message });
      return null;
    }
  };

  const httpWarning = 'Máy chủ chạy HTTP không mã hoá: mật khẩu và tin nhắn có thể bị xem trộm trong mạng. Nên cập nhật máy chủ để bật HTTPS.';

  const check = async () => {
    const cert = await inspect();
    if (!cert) return;
    try {
      await api.checkServer(cert.url);
      setState(cert.https ? { kind: 'ok', text: 'Kết nối an toàn (HTTPS) tới máy chủ.' } : { kind: 'error', text: httpWarning });
    } catch (e) {
      setState({ kind: 'error', text: (e as Error).message });
    }
  };

  const saveURL = async (target: string) => {
    setState({ kind: 'busy', text: 'Đang lưu…' });
    try {
      onSaved(await api.saveServerUrl(target));
    } catch (err) {
      setState({ kind: 'error', text: (err as Error).message });
    }
  };

  const save = async (e: FormEvent) => {
    e.preventDefault();
    const cert = await inspect();
    if (cert) await saveURL(cert.url);
  };

  const trust = async () => {
    if (!pending) return;
    setState({ kind: 'busy', text: 'Đang lưu…' });
    try {
      await api.trustServer(pending.url, pending.fingerprint);
      setPending(null);
      await saveURL(pending.url);
    } catch (err) {
      setState({ kind: 'error', text: (err as Error).message });
    }
  };

  useEffect(() => {
    if (verify && current) inspect();
  }, []);

  return (
    <Modal title="Cài đặt máy chủ" onClose={onClose}>
      <form className="form" onSubmit={save}>
        <label>Địa chỉ máy chủ
          <input value={url} onChange={(e) => { setUrl(e.target.value); setState({ kind: 'idle' }); setPending(null); }}
                 placeholder="https://192.168.1.10:8443" autoFocus required />
        </label>
        <p className="muted">Hỏi quản trị địa chỉ máy chủ chat của công ty, ví dụ <code>https://192.168.1.10:8443</code>.
          Địa chỉ được lưu lại cho các lần mở sau.</p>

        {pending && (
          <div className={pending.changed ? 'cert-box danger' : 'cert-box'}>
            {pending.changed ? (
              <p><strong>Chứng chỉ bảo mật của máy chủ đã thay đổi.</strong> Việc này bình thường nếu máy chủ vừa được
                cài lại; nếu không, có thể có người đang giả mạo máy chủ. Hãy hỏi quản trị trước khi tin cậy.</p>
            ) : (
              <p>Lần đầu kết nối tới máy chủ này. So mã dưới đây với <strong>mã xác nhận</strong> hiển thị trong trình
                quản lý máy chủ (hoặc lúc cài đặt). Nếu trùng khớp thì bấm <em>Tin cậy</em>.</p>
            )}
            <code className="cert-fp">{pending.fingerprint}</code>
            <div className="row-end">
              <button type="button" onClick={() => setPending(null)}>Huỷ</button>
              <button type="button" className={pending.changed ? 'danger' : 'primary'} onClick={trust}
                      disabled={state.kind === 'busy'}>Mã trùng khớp, tin cậy</button>
            </div>
          </div>
        )}

        {state.text && <div className={state.kind === 'error' ? 'error' : state.kind === 'ok' ? 'ok' : 'muted'}>{state.text}</div>}
        {!pending && (
          <div className="row-end">
            <button type="button" onClick={check} disabled={state.kind === 'busy'}>Kiểm tra kết nối</button>
            <button type="submit" className="primary" disabled={state.kind === 'busy'}>Lưu</button>
          </div>
        )}
      </form>
    </Modal>
  );
}
