import { useCallback, useEffect, useRef, useState, type CSSProperties } from "react";
import { AlertCircle, Check, Cloud, Ellipsis, FolderOpen, KeyRound, Loader2, Network, Pencil, Plus, RefreshCw, Server, Trash2, WifiOff, X } from "lucide-react";
import { ConfirmDialog } from "./ConfirmDialog";
import { dateTime } from "./format";
import { call } from "./rpc";
import "./RemoteConnections.css";

type RemoteConnectionKind = "unc" | "ssh" | "rclone";
type RemoteConnectionStatus = "offline" | "mounted" | "checking" | "connecting" | "connected" | "missing_tools" | "authentication_required" | "identity_mismatch" | "busy" | "error";

export interface SavedRemoteConnection {
  id: string;
  kind: RemoteConnectionKind;
  name: string;
  label: string;
  path: string;
  drive?: string;
  root: string;
  autoReconnect: boolean;
  mountOnLogin?: boolean;
  hasSavedPassword?: boolean;
  sshHost?: string;
  sshUser?: string;
  sshPort?: number;
  sshKey?: string;
  sshUseSudo?: boolean;
  mounted?: boolean;
  canSave?: boolean;
  active: boolean;
  status: RemoteConnectionStatus;
  message?: string;
  nextRetryAt?: number;
}

const KINDS = {
  unc: { label: "SMB", icon: Network },
  ssh: { label: "SSH / SFTP", icon: Server },
  rclone: { label: "rclone", icon: Cloud },
};

const CONNECTION_STATES: Record<RemoteConnectionStatus, { label: string; tone: string; hint?: string }> = {
  offline: { label: "未连接", tone: "", hint: "请检查网络或 NAS 状态后重连。" },
  mounted: { label: "已挂载", tone: "done" },
  checking: { label: "检测中", tone: "running" },
  connecting: { label: "连接中", tone: "running" },
  connected: { label: "已连接", tone: "done" },
  missing_tools: { label: "缺少组件", tone: "partial", hint: "请在「添加连接」中安装所需组件，然后重连。" },
  authentication_required: { label: "需验证", tone: "partial", hint: "请检查 Windows 凭据、SSH 密钥或 rclone 授权，然后重连。" },
  identity_mismatch: { label: "档案库不匹配", tone: "failed", hint: "请确认网络路径仍指向原来的档案库。" },
  busy: { label: "暂时无法连接", tone: "partial", hint: "请完成当前任务或停止网页部署后重连。" },
  error: { label: "连接失败", tone: "failed", hint: "请检查连接配置后重试。" },
};

function address(connection: SavedRemoteConnection) {
  if (connection.kind === "unc") return connection.path || connection.root;
  return `${connection.name}${connection.path ? `:${connection.path}` : ""}`;
}

function connecting(status: RemoteConnectionStatus) {
  return status === "connecting" || status === "checking";
}

export function RemoteConnections({ onAdd, onConnected, onBusy, onPasswordConnection, toast }: {
  onAdd: () => void;
  onConnected: () => void;
  onBusy: (busy: boolean) => void;
  onPasswordConnection: (item: SavedRemoteConnection, enableAuto?: boolean, enableMountOnLogin?: boolean) => void;
  toast: (message: string, error?: boolean) => void;
}) {
  const [items, setItems] = useState<SavedRemoteConnection[] | null>(null);
  const [mounts, setMounts] = useState<SavedRemoteConnection[]>([]);
  const [readError, setReadError] = useState("");
  const [actionError, setActionError] = useState<{ id: string; message: string } | null>(null);
  const [pending, setPending] = useState("");
  const [rename, setRename] = useState<{ id: string; label: string } | null>(null);
  const [forget, setForget] = useState<SavedRemoteConnection | null>(null);
  const [unmount, setUnmount] = useState<SavedRemoteConnection | null>(null);
  const [mountUnmount, setMountUnmount] = useState<SavedRemoteConnection | null>(null);
  const [waiting, setWaiting] = useState("");
  const waitRef = useRef("");
  const writeRef = useRef(false);
  const version = useRef(0);
  const connectedRef = useRef(onConnected);
  const renameTrigger = useRef<HTMLElement | null>(null);
  const restoreRenameFocus = useRef(false);
  connectedRef.current = onConnected;

  const closeRename = () => {
    restoreRenameFocus.current = true;
    setRename(null);
  };

  useEffect(() => {
    if (!rename && !pending && restoreRenameFocus.current) {
      restoreRenameFocus.current = false;
      renameTrigger.current?.focus({ preventScroll: true });
    }
  }, [rename, pending]);

  const finishConnection = useCallback((next: SavedRemoteConnection[]) => {
    const id = waitRef.current;
    const item = next.find((entry) => entry.id === id);
    if (!id || !item || connecting(item.status)) return;
    waitRef.current = "";
    setWaiting("");
    if (item.active && item.status === "connected") {
      connectedRef.current();
      toast(`已连接「${item.label || address(item)}」`);
    }
  }, [toast]);

  const read = useCallback(async (signal?: AbortSignal) => {
    if (writeRef.current) return;
    const seq = ++version.current;
    try {
      const result = await call<{ connections: SavedRemoteConnection[] | null; mountedConnections?: SavedRemoteConnection[] }>("remoteConnectionList", undefined, signal);
      if (seq !== version.current || signal?.aborted) return;
      const next = result.connections ?? [];
      setItems(next);
      setMounts(result.mountedConnections ?? []);
      setReadError("");
      finishConnection(next);
    } catch (e) {
      if (seq === version.current && !signal?.aborted) setReadError((e as Error).message);
    }
  }, [finishConnection]);

  useEffect(() => {
    const controller = new AbortController();
    let timer = 0;
    const poll = async () => {
      if (!document.hidden) await read(controller.signal);
      if (!controller.signal.aborted) timer = window.setTimeout(poll, waitRef.current ? 1100 : 4500);
    };
    void poll();
    return () => { controller.abort(); window.clearTimeout(timer); };
  }, [read]);

  const perform = async (id: string, method: string, params: unknown, onSuccess: (next: SavedRemoteConnection | null) => void) => {
    if (writeRef.current) return;
    writeRef.current = true;
    version.current++;
    setPending(id);
    onBusy(true);
    setActionError(null);
    try {
      const next = await call<SavedRemoteConnection | null>(method, params);
      setItems((current) => current?.flatMap((entry) => entry.id !== id ? [entry] : next ? [next] : []) ?? current);
      onSuccess(next);
    } catch (e) {
      setActionError({ id, message: (e as Error).message });
    } finally {
      writeRef.current = false;
      setPending("");
      onBusy(false);
      void read();
    }
  };

  const actionWidth = items?.some((item) => !(item.active && item.status === "connected")) ? 188 : 76;

  const reconnect = (id: string) => void perform(id, "remoteConnectionReconnect", { id }, (entry) => {
    if (!entry) return;
    waitRef.current = id;
    setWaiting(id);
    finishConnection([entry]);
  });

  return <section className="saved-connections" aria-label="已保存的网络连接" style={{ "--saved-action-width": `${actionWidth}px` } as CSSProperties}>
    {!!mounts.length && <div className="mounted-connections" aria-label="已挂载的连接">
      <div className="mounted-connections-heading"><h3>已挂载的连接</h3></div>
      {mounts.map((item) => {
        const key = `mount:${item.root}`;
        const entry = CONNECTION_STATES[item.status] ?? CONNECTION_STATES.error;
        const location = address(item);
        return <article className="mounted-connection" key={item.root}>
          <span className="saved-connection-icon"><Server size={16} /></span>
          <div className="saved-connection-name">
            <b data-tip={item.label || location}>{item.label || location}</b>
            <span data-tip={location}>SSH / SFTP · {location}</span>
          </div>
          <div className="mounted-connection-status">
            <span className={`task-state plan-status ${entry.tone}`}>{entry.label}</span>
            <span>{item.active ? "当前库 · 未保存" : "未保存"}</span>
          </div>
          <div className="mounted-connection-actions">
            {item.canSave && <button type="button" className="btn sm mounted-connection-save" disabled={!!pending || !!waiting} onClick={() => {
              const autoReconnect = !item.sshHost || !!item.hasSavedPassword;
              void perform(key, "remoteConnectionSave", { root: item.root, label: item.label, autoReconnect }, () => {
                onConnected();
                toast(autoReconnect ? "已保存当前连接" : "已保存当前连接；开启自动重连时需补录 SSH 密码");
              });
            }}><Plus size={13} /> 保存连接</button>}
            {!item.active && item.status === "mounted" && <button type="button" className="btn sm mounted-connection-save" disabled={!!pending || !!waiting} onClick={() => {
              void perform(key, "switchLibrary", { root: item.root, newRemoteMount: true }, () => {
                onConnected();
                toast("已打开档案库");
              });
            }}><FolderOpen size={13} /> 打开档案库</button>}
            <button type="button" className="btn sm mounted-connection-unmount" disabled={!!pending || !!waiting} onClick={() => {
              if (item.active) {
                setMountUnmount(item);
                return;
              }
              void perform(key, "remoteConnectionUnmount", { root: item.root }, () => toast("已卸载盘符"));
            }}><WifiOff size={13} /> 卸载盘符</button>
          </div>
          {actionError?.id === key && <div className="mounted-connection-error" role="alert">{actionError.message}</div>}
        </article>;
      })}
    </div>}
    <div className="saved-connections-head"><h3>已保存的连接{items && <span className="saved-connection-count">{items.length}</span>}</h3><button type="button" className="btn sm primary" disabled={!!pending || !!waiting} onClick={onAdd}><Plus size={13} /> 添加连接</button></div>
    {readError && <div className="plan-inline-notice" role="alert"><AlertCircle size={14} /><span>{readError}</span><button type="button" className="btn sm ghost" onClick={() => void read()}><RefreshCw size={13} /> 重新读取</button></div>}
    {!items && !readError && <div className="panel plan-loading" role="status" aria-label="正在读取已保存的连接">{[0, 1].map((i) => <div key={i}><span className="skeleton-line w-160" /><span className="skeleton-line w-80" /></div>)}</div>}
    {items && !items.length && !mounts.length && <div className="saved-connections-empty"><Network size={24} /><b>还没有保存的连接</b><span>连接档案库时勾选「保存此连接」，即可在这里快速打开。</span></div>}
    {!!items?.length && <div className="panel saved-connection-list">
      <div className="saved-connection-columns" aria-hidden="true"><span>连接 / 位置</span><span>状态</span><span>自动重连</span><span>开机挂载</span><span>操作</span></div>
      {items.map((item) => {
        const entry = CONNECTION_STATES[item.status] ?? CONNECTION_STATES.error;
        const { label: kind, icon: Icon } = KINDS[item.kind] ?? KINDS.unc;
        const location = address(item);
        const busy = !!pending || !!waiting;
        const inProgress = waiting === item.id || connecting(item.status);
        const ready = item.active && item.status === "connected";
        const needsPassword = !!item.sshHost && (!item.hasSavedPassword || item.status === "authentication_required");
        const autoTip = "此库为当前库时，TAK 启动或连接中断后会尝试重连";
        const bootTip = item.kind === "ssh" ? "登录 Windows 后自动在后台挂载此 SSH 盘符，不依赖 TAK 窗口" : "仅 SSH / SFTP 连接支持开机自动挂载盘符";
        const message = actionError?.id === item.id ? actionError.message : item.message || ((item.active || item.status !== "offline") ? entry.hint : "");
        return <article className={`saved-connection${ready ? " is-current" : ""}`} key={item.id} aria-busy={pending === item.id || inProgress}>
          <div className="saved-connection-row">
            <span className="saved-connection-icon"><Icon size={16} /></span>
            <div className="saved-connection-name"><b data-tip={item.label || location}>{item.label || location}</b><span data-tip={location}>{kind} · {location}</span></div>
            <div className="saved-connection-status"><span className={`task-state plan-status ${inProgress ? "running" : entry.tone}`}>{inProgress ? <Loader2 size={12} className="spin" /> : <span className="plan-status-dot" />}{inProgress && item.status !== "checking" ? "连接中" : entry.label}</span>{item.active && <span className="saved-active">当前库</span>}</div>
            <label className="saved-auto" data-tip={autoTip}><span>自动重连</span><span className={`switch ${item.autoReconnect ? "on" : ""}`}>
              <input type="checkbox" role="switch" aria-label={`${item.label || location} 自动重连`} checked={item.autoReconnect} disabled={busy || inProgress} onChange={(event) => {
                const autoReconnect = event.target.checked;
                if (autoReconnect && needsPassword) onPasswordConnection(item, true);
                else void perform(item.id, "remoteConnectionSetAuto", { id: item.id, autoReconnect }, () => undefined);
              }} /><i />
            </span></label>
            {item.kind === "ssh" ? (
              <label className="saved-auto saved-boot" data-tip={bootTip}><span>开机挂载</span><span className={`switch ${item.mountOnLogin ? "on" : ""}`}>
                <input type="checkbox" role="switch" aria-label={`${item.label || location} 开机自动挂载`} checked={!!item.mountOnLogin} disabled={busy || inProgress} onChange={(event) => {
                  const mountOnLogin = event.target.checked;
                  if (mountOnLogin && needsPassword) onPasswordConnection(item, undefined, true);
                  else void perform(item.id, "remoteConnectionSetMountOnLogin", { id: item.id, mountOnLogin }, () => {
                    toast(mountOnLogin ? "已开启开机自动挂载此 SSH 盘符" : "已关闭开机自动挂载");
                  });
                }} /><i />
              </span></label>
            ) : (
              <span className="saved-boot-na" data-tip={bootTip} aria-label="不支持开机挂载">—</span>
            )}
            <div className="saved-connection-actions">
              {!ready && <button type="button" className="btn sm saved-connection-connect" disabled={busy || inProgress} onClick={() => needsPassword ? onPasswordConnection(item) : reconnect(item.id)}>
                {inProgress ? <Loader2 size={13} className="spin" /> : item.active ? <RefreshCw size={13} /> : <FolderOpen size={13} />}
                {inProgress ? "连接中…" : item.active ? "重新连接" : "打开档案库"}
              </button>}
              <details className="saved-connection-more" onBlur={(event) => {
                if (!event.currentTarget.contains(event.relatedTarget)) event.currentTarget.open = false;
              }} onKeyDown={(event) => {
                if (event.key !== "Escape" || !event.currentTarget.open) return;
                event.stopPropagation();
                event.currentTarget.open = false;
                event.currentTarget.querySelector("summary")?.focus();
              }}>
                <summary className="btn sm" aria-label={`${item.label || location}的更多操作`}><Ellipsis size={15} aria-hidden="true" /> 更多</summary>
                <div className="saved-connection-menu">
                  <button type="button" disabled={busy || inProgress} aria-label={`重命名 ${item.label || location}`} onClick={(event) => {
                    const menu = event.currentTarget.closest("details");
                    renameTrigger.current = menu?.querySelector("summary") ?? null;
                    if (menu) menu.open = false;
                    setRename({ id: item.id, label: item.label || location });
                  }}><Pencil size={14} /> 重命名</button>
                  {item.sshHost && <button type="button" disabled={busy || inProgress} onClick={(event) => {
                    const menu = event.currentTarget.closest("details");
                    if (menu) menu.open = false;
                    onPasswordConnection(item);
                  }}><KeyRound size={14} /> {item.hasSavedPassword ? "更新密码" : "补录密码"}</button>}
                  {item.kind === "ssh" && <button type="button" disabled={busy || inProgress} onClick={(event) => {
                    const menu = event.currentTarget.closest("details");
                    if (menu) menu.open = false;
                    onPasswordConnection(item);
                  }}><FolderOpen size={14} /> 挂载设置</button>}
                  {item.mounted && <button type="button" disabled={busy || inProgress} onClick={(event) => {
                    const menu = event.currentTarget.closest("details");
                    if (menu) menu.open = false;
                    if (item.active) setUnmount(item);
                    else void perform(item.id, "remoteConnectionUnmount", { id: item.id }, () => toast("已卸载盘符"));
                  }}><WifiOff size={14} /> 卸载盘符</button>}
                  <button type="button" className="danger" disabled={busy || inProgress} aria-label={`移除连接 ${item.label || location}`} onClick={(event) => {
                    const menu = event.currentTarget.closest("details");
                    if (menu) menu.open = false;
                    menu?.querySelector("summary")?.focus();
                    setForget(item);
                  }}><Trash2 size={14} /> 移除连接</button>
                </div>
              </details>
            </div>
          </div>
          {(message || item.nextRetryAt) && <div className="saved-connection-message" role={actionError?.id === item.id ? "alert" : "status"}><WifiOff size={13} /><span>{message}{item.nextRetryAt ? ` 下次重试 ${dateTime(item.nextRetryAt).replace(/:\d{2}$/, "")}。` : ""}</span>{item.status === "missing_tools" && <button type="button" className="btn sm ghost" onClick={onAdd}><Plus size={13} /> 查看组件</button>}</div>}
        </article>;
      })}
    </div>}
    {rename && <form className="saved-connection-edit" onKeyDown={(event) => { if (event.key === "Escape") { event.preventDefault(); event.stopPropagation(); if (!pending) closeRename(); } }} onSubmit={(event) => { event.preventDefault(); if (rename.label.trim()) void perform(rename.id, "remoteConnectionRename", { id: rename.id, label: rename.label.trim() }, () => { closeRename(); toast("已更新连接名称"); }); }}>
      <div className="saved-connection-edit-field"><label htmlFor="saved-connection-label">连接名称</label><input id="saved-connection-label" type="text" autoFocus value={rename.label} maxLength={100} disabled={!!pending || !!waiting} onChange={(event) => setRename({ ...rename, label: event.target.value })} /></div>
      <div className="saved-connection-edit-actions"><button type="submit" className="btn sm primary" disabled={!!pending || !!waiting || !rename.label.trim()}>{pending === rename.id ? <Loader2 size={13} className="spin" /> : <Check size={13} />} 保存</button><button type="button" className="btn sm ghost" aria-label="取消重命名" onClick={closeRename} disabled={!!pending}><X size={13} /> 取消</button></div>
    </form>}
    <ConfirmDialog compact open={!!unmount} title="卸载当前盘符？" message="当前档案库会关闭，保存的连接会保留。重新连接后即可继续使用。" confirmLabel="卸载盘符" onCancel={() => setUnmount(null)} onConfirm={() => {
      const item = unmount;
      setUnmount(null);
      if (item) void perform(item.id, "remoteConnectionUnmount", { id: item.id }, () => { onConnected(); toast("已卸载盘符，可以重新连接"); });
    }} />
    <ConfirmDialog compact open={!!mountUnmount} title="卸载当前盘符？" message="当前档案库会关闭，未保存的连接不会保留。已归档的档案库文件不受影响。" confirmLabel="卸载盘符" danger onCancel={() => setMountUnmount(null)} onConfirm={() => {
      const item = mountUnmount;
      setMountUnmount(null);
      if (item) void perform(`mount:${item.root}`, "remoteConnectionUnmount", { root: item.root }, () => { onConnected(); toast("已卸载盘符"); });
    }} />
    <ConfirmDialog compact open={!!forget} title={`移除连接「${forget?.label || (forget ? address(forget) : "")}」？`} message={forget?.active ? "移除后将关闭当前档案库并卸载盘符，档案库文件会保留。" : "移除此连接和自动重连设置，档案库文件会保留。"} confirmLabel="移除连接" danger onCancel={() => setForget(null)} onConfirm={() => { const item = forget; setForget(null); if (item) void perform(item.id, "remoteConnectionForget", { id: item.id }, () => { if (item.active) onConnected(); toast("已移除保存的连接"); }); }} />
  </section>;
}
