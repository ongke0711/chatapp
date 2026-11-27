import { useState } from 'react';
import { api, attachmentURL, formatSize } from '../api';
import { useStore } from '../store';
import type { Attachment, Message } from '../types';
import { IconX } from './icons';

const icon = (name: string) => {
  const ext = name.split('.').pop()?.toLowerCase() ?? '';
  if (['doc', 'docx', 'odt', 'rtf'].includes(ext)) return '📝';
  if (['txt', 'log', 'md', 'json', 'xml'].includes(ext)) return '🗒️';
  if (['xls', 'xlsx', 'csv', 'ods'].includes(ext)) return '📊';
  if (['ppt', 'pptx', 'odp'].includes(ext)) return '📽️';
  if (['zip', '7z', 'rar'].includes(ext)) return '🗜️';
  if (ext === 'pdf') return '📕';
  return '📄';
};

/** onDelete: có khi người xem được xoá file này (người gửi trong 60 phút, hoặc quản trị). */
export function AttachmentView({ att, onDelete }: { att: Attachment; onDelete?: () => Promise<Message> }) {
  const { dispatch, toast } = useStore();
  const [saved, setSaved] = useState('');
  const [busy, setBusy] = useState(false);
  const [asking, setAsking] = useState(false);

  const remove = async () => {
    if (!onDelete) return;
    if (!asking) {
      setAsking(true);
      window.setTimeout(() => setAsking(false), 4000);
      return;
    }
    setBusy(true);
    try {
      dispatch({ type: 'messageUpdated', message: await onDelete() });
    } catch (e) {
      toast((e as Error).message);
      setBusy(false);
    }
  };

  const download = async () => {
    setBusy(true);
    try {
      const path = await api.downloadAttachment(att.id, att.name);
      if (path) setSaved(path);
    } catch (e) {
      toast((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="attachment">
      {att.isImage && (
        <img src={attachmentURL(att.id)} alt={att.name} loading="lazy" onClick={download}
             title="Bấm để lưu ảnh" />
      )}
      <div className="file-card">
        <span className="file-icon">{icon(att.name)}</span>
        <div className="file-meta">
          <div className="file-name" title={att.name}>{att.name}</div>
          <div className="muted">{formatSize(att.size)}</div>
        </div>
        {saved ? (
          <button className="ghost small" onClick={() => api.revealInFolder(saved)}>Mở thư mục</button>
        ) : (
          <button className="ghost small" onClick={download} disabled={busy}>{busy ? 'Đang tải…' : 'Tải về'}</button>
        )}
        {onDelete && (asking ? (
          <button className="small danger" onClick={remove} disabled={busy}>Xoá file?</button>
        ) : (
          <button className="icon-btn small-icon file-del" onClick={remove} title="Xoá file đính kèm" aria-label="Xoá file đính kèm">
            <IconX size={14} />
          </button>
        ))}
      </div>
    </div>
  );
}
