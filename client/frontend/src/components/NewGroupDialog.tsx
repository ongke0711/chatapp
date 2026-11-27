import { useState, type FormEvent } from 'react';
import { api } from '../api';
import { useStore } from '../store';
import { Modal } from './Modal';
import { UserPicker } from './UserPicker';

export function NewGroupDialog({ onClose }: { onClose: () => void }) {
  const { state, dispatch, selectChannel } = useStore();
  const [name, setName] = useState('');
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const candidates = Object.values(state.users).filter((u) => u.id !== state.me.id && !u.disabled);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError('');
    try {
      const ch = await api.createChannel(name.trim().replace(/\s+/g, '-'), [...selected]);
      dispatch({ type: 'channelAdded', channel: ch });
      selectChannel(ch.id);
      onClose();
    } catch (err) {
      setError((err as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title="Tạo nhóm chat" onClose={onClose}>
      <form className="form" onSubmit={submit}>
        <label>Tên nhóm
          <input value={name} onChange={(e) => setName(e.target.value)} placeholder="vd. du-an-a, ke-toan" autoFocus required />
        </label>
        <div className="field-label">Thêm thành viên (có thể thêm sau)</div>
        <UserPicker users={candidates} selected={selected} onChange={setSelected} />
        {error && <div className="error">{error}</div>}
        <div className="row-end">
          <button type="button" onClick={onClose}>Huỷ</button>
          <button type="submit" className="primary" disabled={busy || !name.trim()}>
            {busy ? 'Đang tạo…' : `Tạo nhóm${selected.size ? ` (${selected.size + 1} người)` : ''}`}
          </button>
        </div>
      </form>
    </Modal>
  );
}
