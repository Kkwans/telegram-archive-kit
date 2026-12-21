import { useCallback, useEffect, useState } from "react";
import { createPortal } from "react-dom";
import {
  AlertTriangle,
  Ban,
  Check,
  FileText,
  Image as ImageIcon,
  Loader2,
  Music,
  RotateCcw,
  Video,
  X,
} from "lucide-react";
import { bytes, dateTime } from "./format";
import { call } from "./rpc";
import "./PendingMediaDialog.css";

interface PendingMediaItem {
  id: string;
  name: string;
  kind: string;
  size: number;
  reason?: string;
}

interface SkippedMediaEntry {
  id: string;
  name?: string;
  kind?: string;
  size?: number;
  reason?: string;
  skippedAt: number;
}

interface PendingMediaReport {
  slug: string;
  pending: PendingMediaItem[];
  skipped: SkippedMediaEntry[];
}

function MediaIcon({ kind }: { kind?: string }) {
  const k = (kind || "").toLowerCase();
  if (k === "image" || k === "photo") return <ImageIcon size={14} />;
  if (k === "video") return <Video size={14} />;
  if (k === "audio" || k === "voice") return <Music size={14} />;
  return <FileText size={14} />;
}

export function PendingMediaDialog({
  slug,
  chatName,
  taskId,
  libraryKey,
  onClose,
  toast,
}: {
  slug: string;
  chatName: string;
  taskId?: string;
  libraryKey?: string;
  onClose: () => void;
  toast: (msg: string, err?: boolean) => void;
}) {
  const [report, setReport] = useState<PendingMediaReport | null>(null);
  const [loading, setLoading] = useState(true);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [tab, setTab] = useState<"pending" | "skipped">("pending");
  const [selectedPending, setSelectedPending] = useState<Set<string>>(new Set());
  const [selectedSkipped, setSelectedSkipped] = useState<Set<string>>(new Set());

  const load = useCallback(async () => {
    setLoading(true);
    setError("");
    try {
      const res = await call<PendingMediaReport>("pendingMediaList", {
        slug,
        taskId: taskId || "",
        libraryKey: libraryKey || "",
      });
      setReport(res);
      if ((res.pending?.length ?? 0) === 0 && (res.skipped?.length ?? 0) > 0) {
        setTab("skipped");
      }
    } catch (e) {
      setError((e as Error).message);
    } finally {
      setLoading(false);
    }
  }, [slug, taskId, libraryKey]);

  useEffect(() => {
    void load();
  }, [load]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        e.stopPropagation();
        onClose();
      }
    };
    window.addEventListener("keydown", onKey, true);
    return () => window.removeEventListener("keydown", onKey, true);
  }, [onClose]);

  const pending = report?.pending ?? [];
  const skipped = report?.skipped ?? [];

  const skipItems = async (items: PendingMediaItem[]) => {
    if (!items.length || busy) return;
    setBusy(true);
    setError("");
    try {
      const res = await call<PendingMediaReport>("skipMediaItems", {
        slug,
        taskId: taskId || "",
        libraryKey: libraryKey || "",
        items: items.map((item) => ({
          id: item.id,
          name: item.name,
          kind: item.kind,
          size: item.size,
          reason: item.reason || "",
        })),
      });
      setReport(res);
      setSelectedPending(new Set());
      toast(`已将 ${items.length} 个媒体加入永久跳过列表`);
    } catch (e) {
      setError((e as Error).message);
      toast((e as Error).message, true);
    } finally {
      setBusy(false);
    }
  };

  const restoreIds = async (ids: string[]) => {
    if (!ids.length || busy) return;
    setBusy(true);
    setError("");
    try {
      const res = await call<PendingMediaReport>("restoreSkippedMedia", {
        slug,
        taskId: taskId || "",
        libraryKey: libraryKey || "",
        ids,
      });
      setReport(res);
      setSelectedSkipped(new Set());
      toast(`已从永久跳过列表恢复 ${ids.length} 个媒体`);
    } catch (e) {
      setError((e as Error).message);
      toast((e as Error).message, true);
    } finally {
      setBusy(false);
    }
  };

  const togglePending = (id: string) => {
    setSelectedPending((cur) => {
      const next = new Set(cur);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };
  const toggleSkipped = (id: string) => {
    setSelectedSkipped((cur) => {
      const next = new Set(cur);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const allPendingSelected = pending.length > 0 && selectedPending.size === pending.length;
  const allSkippedSelected = skipped.length > 0 && selectedSkipped.size === skipped.length;

  return createPortal(
    <div className="modal-backdrop" role="presentation" onMouseDown={(e) => { if (e.target === e.currentTarget) onClose(); }}>
      <div className="modal pending-media-modal" role="dialog" aria-modal="true" aria-labelledby="pending-media-title">
        <div className="pending-media-head">
          <div>
            <h2 id="pending-media-title">未完成媒体详情 · {chatName}</h2>
            <p>加入永久跳过列表后，下次同步将不再下载这些媒体，也不会因此将任务置为「部分完成」；随时可在「已永久跳过」中恢复。</p>
          </div>
          <button type="button" className="icon-btn" aria-label="关闭未完成媒体详情" onClick={onClose}>
            <X size={15} />
          </button>
        </div>

        <div className="pending-media-tabs">
          <div className="tabs-pill" role="tablist" aria-label="媒体列表分类">
            <button type="button" role="tab" aria-selected={tab === "pending"} className={tab === "pending" ? "on" : ""} onClick={() => setTab("pending")}>
              待补齐 <b>{pending.length}</b>
            </button>
            <button type="button" role="tab" aria-selected={tab === "skipped"} className={tab === "skipped" ? "on" : ""} onClick={() => setTab("skipped")}>
              已永久跳过 <b>{skipped.length}</b>
            </button>
          </div>
          <div className="pending-media-bulk">
            {tab === "pending" && pending.length > 0 && (
              <>
                <button type="button" className="btn sm ghost" disabled={busy} onClick={() => setSelectedPending(allPendingSelected ? new Set() : new Set(pending.map((p) => p.id)))}>
                  <Check size={12} /> {allPendingSelected ? "取消全选" : "全选"}
                </button>
                <button
                  type="button"
                  className="btn sm danger"
                  disabled={busy || selectedPending.size === 0}
                  onClick={() => void skipItems(pending.filter((p) => selectedPending.has(p.id)))}
                >
                  <Ban size={12} /> 永久跳过选中 ({selectedPending.size})
                </button>
              </>
            )}
            {tab === "skipped" && skipped.length > 0 && (
              <>
                <button type="button" className="btn sm ghost" disabled={busy} onClick={() => setSelectedSkipped(allSkippedSelected ? new Set() : new Set(skipped.map((s) => s.id)))}>
                  <Check size={12} /> {allSkippedSelected ? "取消全选" : "全选"}
                </button>
                <button
                  type="button"
                  className="btn sm primary"
                  disabled={busy || selectedSkipped.size === 0}
                  onClick={() => void restoreIds(Array.from(selectedSkipped))}
                >
                  <RotateCcw size={12} /> 恢复选中 ({selectedSkipped.size})
                </button>
              </>
            )}
          </div>
        </div>

        {error && (
          <div className="task-info-error" role="alert">
            <AlertTriangle size={14} />
            <span>{error}</span>
          </div>
        )}

        <div className="pending-media-body">
          {loading ? (
            <div className="pending-media-empty"><Loader2 size={18} className="spin" /> 正在扫描未完成媒体…</div>
          ) : tab === "pending" ? (
            pending.length === 0 ? (
              <div className="pending-media-empty">当前没有待补齐的未完成媒体。</div>
            ) : (
              <table className="table pending-media-table">
                <colgroup>
                  <col style={{ width: 42 }} />
                  <col style={{ width: "auto" }} />
                  <col style={{ width: 88 }} />
                  <col style={{ width: 92 }} />
                  <col style={{ width: 96 }} />
                </colgroup>
                <thead>
                  <tr>
                    <th className="center" scope="col">选</th>
                    <th scope="col">文件 / 失败原因</th>
                    <th className="center" scope="col">消息 ID</th>
                    <th className="center" scope="col">大小</th>
                    <th className="center" scope="col">操作</th>
                  </tr>
                </thead>
                <tbody>
                  {pending.map((item) => {
                    const checked = selectedPending.has(item.id);
                    return (
                    <tr
                      key={item.id}
                      className={`pending-media-row${checked ? " is-selected" : ""}`}
                      onClick={() => { if (!busy) togglePending(item.id); }}
                    >
                      <td className="center" onClick={(e) => e.stopPropagation()}>
                        <input type="checkbox" aria-label={`选择 ${item.name}`} checked={checked} disabled={busy} onChange={() => togglePending(item.id)} />
                      </td>
                      <td>
                        <div className="pending-media-file">
                          <span className={`pending-media-icon is-${item.kind}`}><MediaIcon kind={item.kind} /></span>
                          <div className="pending-media-meta">
                            <b data-tip={item.name}>{item.name}</b>
                            {item.reason && <small data-tip={item.reason}>{item.reason}</small>}
                          </div>
                        </div>
                      </td>
                      <td className="center">#{item.id}</td>
                      <td className="center">{item.size > 0 ? bytes(item.size) : "未知"}</td>
                      <td className="center" onClick={(e) => e.stopPropagation()}>
                        <button type="button" className="btn sm ghost pending-action-btn" disabled={busy} data-tip="加入永久跳过列表" onClick={() => void skipItems([item])}>
                          <Ban size={12} /> 跳过
                        </button>
                      </td>
                    </tr>
                    );
                  })}
                </tbody>
              </table>
            )
          ) : skipped.length === 0 ? (
            <div className="pending-media-empty">当前聊天没有永久跳过的媒体。</div>
          ) : (
            <table className="table pending-media-table">
              <colgroup>
                <col style={{ width: 42 }} />
                <col style={{ width: "auto" }} />
                <col style={{ width: 88 }} />
                <col style={{ width: 92 }} />
                <col style={{ width: 132 }} />
                <col style={{ width: 88 }} />
              </colgroup>
              <thead>
                <tr>
                  <th className="center" scope="col">选</th>
                  <th scope="col">文件 / 原原因</th>
                  <th className="center" scope="col">消息 ID</th>
                  <th className="center" scope="col">大小</th>
                  <th className="center" scope="col">跳过时间</th>
                  <th className="center" scope="col">操作</th>
                </tr>
              </thead>
              <tbody>
                {skipped.map((item) => {
                  const checked = selectedSkipped.has(item.id);
                  return (
                  <tr
                    key={item.id}
                    className={`pending-media-row${checked ? " is-selected" : ""}`}
                    onClick={() => { if (!busy) toggleSkipped(item.id); }}
                  >
                    <td className="center" onClick={(e) => e.stopPropagation()}>
                      <input type="checkbox" aria-label={`选择 ${item.name || item.id}`} checked={checked} disabled={busy} onChange={() => toggleSkipped(item.id)} />
                    </td>
                    <td>
                      <div className="pending-media-file">
                        <span className={`pending-media-icon is-${item.kind || "file"}`}><MediaIcon kind={item.kind} /></span>
                        <div className="pending-media-meta">
                          <b data-tip={item.name || `消息 #${item.id}`}>{item.name || `消息 #${item.id}`}</b>
                          {item.reason && <small data-tip={item.reason}>{item.reason}</small>}
                        </div>
                      </div>
                    </td>
                    <td className="center">#{item.id}</td>
                    <td className="center">{item.size && item.size > 0 ? bytes(item.size) : "未知"}</td>
                    <td className="center muted">{item.skippedAt ? dateTime(new Date(item.skippedAt).toISOString()).replace(/:\d{2}$/, "") : "—"}</td>
                    <td className="center" onClick={(e) => e.stopPropagation()}>
                      <button type="button" className="btn sm ghost pending-action-btn" disabled={busy} onClick={() => void restoreIds([item.id])}>
                        <RotateCcw size={12} /> 恢复
                      </button>
                    </td>
                  </tr>
                  );
                })}
              </tbody>
            </table>
          )}
        </div>

        <div className="modal-actions">
          <button type="button" className="btn ghost" onClick={onClose}>关闭</button>
        </div>
      </div>
    </div>,
    document.body
  );
}
