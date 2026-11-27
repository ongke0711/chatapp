import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { api, baseName, events, formatSize } from '../api';
import { useStore } from '../store';
import { IconClip, IconSend, IconX } from './icons';

interface Pending {
  key: string;
  name: string;
  sent: number;
  total: number;
  attachmentId?: number;
  error?: string;
}

let seq = 0;

export function Composer({ channelId, placeholder }: { channelId: number; placeholder: string }) {
  const { toast, state } = useStore();
  const [text, setText] = useState('');
  const [pending, setPending] = useState<Pending[]>([]);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const channelRef = useRef(channelId);
  channelRef.current = channelId;

  // Đổi kênh: bỏ nháp đính kèm, focus ô nhập.
  useEffect(() => {
    setPending([]);
    setText('');
    inputRef.current?.focus();
  }, [channelId]);

  const update = (key: string, patch: Partial<Pending>) =>
    setPending((ps) => ps.map((p) => (p.key === key ? { ...p, ...patch } : p)));

  const upload = (paths: string[]) => {
    for (const path of paths) {
      const key = `u${++seq}`;
      setPending((ps) => [...ps, { key, name: baseName(path), sent: 0, total: 0 }]);
      api.uploadFile(key, path)
        .then((att) => update(key, { attachmentId: att.id, sent: att.size, total: att.size }))
        .catch((e) => update(key, { error: (e as Error).message }));
    }
  };

  useEffect(() => {
    const offs = [
      events.onUploadProgress((p) => update(p.key, { sent: p.sent, total: p.total })),
      events.onFilesDropped((paths) => upload(paths)),
    ];
    return () => offs.forEach((off) => off());
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const pick = async () => {
    try {
      const paths = await api.pickFiles();
      if (paths?.length) upload(paths);
    } catch (e) {
      toast((e as Error).message);
    }
  };

  const uploading = pending.some((p) => p.attachmentId == null && !p.error);
  const ready = pending.filter((p) => p.attachmentId != null);
  const canSend = state.conn === 'online' && !uploading && (text.trim() !== '' || ready.length > 0);

  const send = async () => {
    if (!canSend) return;
    try {
      await api.sendMessage(channelId, text.trim(), ready.map((p) => p.attachmentId!));
      setText('');
      setPending([]);
    } catch (e) {
      toast((e as Error).message);
    }
  };

  const onKey = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    // Không gửi khi đang gõ dở bằng bộ gõ (IME); Shift+Enter để xuống dòng.
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
      e.preventDefault();
      send();
    }
  };

  return (
    <div className="composer" style={{ ['--wails-drop-target' as string]: 'drop' }}>
      {pending.length > 0 && (
        <div className="pending">
          {pending.map((p) => (
            <div key={p.key} className={`chip ${p.error ? 'chip-error' : ''}`} title={p.error ?? p.name}>
              <span className="chip-name">{p.name}</span>
              <span className="muted">
                {p.error ? 'lỗi' : p.attachmentId != null ? formatSize(p.total)
                  : p.total ? `${Math.round((p.sent / p.total) * 100)}%` : '…'}
              </span>
              <button className="icon-btn small-icon" title="Bỏ file này" aria-label="Bỏ file này"
                      onClick={() => setPending((ps) => ps.filter((x) => x.key !== p.key))}><IconX size={12} /></button>
            </div>
          ))}
        </div>
      )}
      <div className="composer-row">
        <button className="icon-btn" onClick={pick} title="Đính kèm file, ảnh, tài liệu (hoặc kéo-thả vào cửa sổ)"
                aria-label="Đính kèm file"><IconClip size={20} /></button>
        <textarea ref={inputRef} rows={1} value={text} placeholder={placeholder}
                  onChange={(e) => setText(e.target.value)} onKeyDown={onKey} />
        <button className="send-btn" onClick={send} disabled={!canSend} title="Gửi (Enter)" aria-label="Gửi">
          <IconSend size={18} />
        </button>
      </div>
      <div className="composer-hint muted">Enter để gửi · Shift+Enter xuống dòng · kéo-thả file để đính kèm</div>
    </div>
  );
}
