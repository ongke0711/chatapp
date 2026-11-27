import { useEffect, useState } from 'react';
import { api } from '../api';
import { canManage, useStore } from '../store';
import type { Channel } from '../types';
import { ConfirmButton } from './AdminPanel';
import { Avatar } from './Avatar';
import { IconUserPlus, IconX } from './icons';
import { Modal } from './Modal';
import { UserPicker } from './UserPicker';

/** Cột phải: danh sách thành viên nhóm, thêm/bớt người, rời nhóm. */
export function MembersPanel({ channel, onClose }: { channel: Channel; onClose: () => void }) {
  const { state, toast } = useStore();
  const [ids, setIds] = useState<number[]>([]);
  const [adding, setAdding] = useState(false);
  const manage = canManage(channel, state.me);
  const isGeneral = !!channel.isDefault;

  useEffect(() => {
    let alive = true;
    api.listMembers(channel.id).then((m) => alive && setIds(m)).catch((e) => toast((e as Error).message));
    return () => { alive = false; };
    // memberCount đổi (thêm/bớt người) -> tải lại
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [channel.id, channel.memberCount]);

  const members = ids.map((id) => state.users[id]).filter(Boolean)
    .sort((a, b) => Number(b.online) - Number(a.online) || a.displayName.localeCompare(b.displayName, 'vi'));

  const remove = async (userId: number) => {
    try {
      await api.removeMember(channel.id, userId);
      if (userId !== state.me.id) setIds((cur) => cur.filter((x) => x !== userId));
    } catch (e) {
      toast((e as Error).message);
    }
  };

  return (
    <aside className="members">
      <header className="members-head">
        <strong>Thành viên · {channel.memberCount}</strong>
        <button className="icon-btn" onClick={onClose} title="Đóng" aria-label="Đóng"><IconX size={16} /></button>
      </header>
      {manage && (
        <button className="primary members-add" onClick={() => setAdding(true)}><IconUserPlus size={16} /> Thêm người</button>
      )}
      {isGeneral && <p className="muted members-note">Kênh chung của công ty, gồm tất cả mọi người.</p>}
      <div className="members-list">
        {members.map((u) => (
          <div key={u.id} className="member">
            <Avatar user={u} size={30} showStatus />
            <span className="member-name">
              {u.displayName}{u.id === state.me.id && ' (bạn)'}
              {channel.createdBy === u.id && <span className="tag">Người tạo</span>}
            </span>
            {manage && u.id !== state.me.id && (
              <button className="icon-btn small-icon" title={`Bớt ${u.displayName} khỏi nhóm`} onClick={() => remove(u.id)}>
                <IconX size={14} />
              </button>
            )}
          </div>
        ))}
      </div>
      {!isGeneral && channel.type === 'group' && (
        <div className="members-foot">
          <ConfirmButton label="Rời nhóm" confirm="Rời nhóm này?" onConfirm={() => remove(state.me.id)} />
        </div>
      )}
      {adding && <AddMembersDialog channel={channel} existing={new Set(ids)} onClose={() => setAdding(false)}
                                   onAdded={(added) => setIds((cur) => [...cur, ...added])} />}
    </aside>
  );
}

function AddMembersDialog({ channel, existing, onClose, onAdded }: {
  channel: Channel; existing: Set<number>; onClose: () => void; onAdded: (ids: number[]) => void;
}) {
  const { state, dispatch, toast } = useStore();
  const [selected, setSelected] = useState<Set<number>>(new Set());
  const [busy, setBusy] = useState(false);
  const candidates = Object.values(state.users).filter((u) => !existing.has(u.id) && !u.disabled);

  const submit = async () => {
    setBusy(true);
    try {
      const ch = await api.addMembers(channel.id, [...selected]);
      dispatch({ type: 'channelUpdated', channel: ch });
      onAdded([...selected]);
      toast(`Đã thêm ${selected.size} người vào nhóm ${channel.name}`);
      onClose();
    } catch (e) {
      toast((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal title={`Thêm người vào nhóm ${channel.name}`} onClose={onClose}
           footer={<>
             <button onClick={onClose}>Huỷ</button>
             <button className="primary" onClick={submit} disabled={busy || selected.size === 0}>
               {busy ? 'Đang thêm…' : `Thêm ${selected.size || ''} người`}
             </button>
           </>}>
      <UserPicker users={candidates} selected={selected} onChange={setSelected} empty="Mọi người đều đã ở trong nhóm" />
    </Modal>
  );
}
