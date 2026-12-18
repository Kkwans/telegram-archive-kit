import { useEffect, useMemo, useRef, useState } from "react";
import {
  AlertCircle,
  ArrowLeft,
  Check,
  CheckCircle2,
  Copy,
  Database,
  ExternalLink,
  Globe,
  Images,
  LayoutTemplate,
  ListChecks,
  LoaderCircle,
  MessageSquareText,
  Monitor,
  Play,
  Plus,
  QrCode,
  RefreshCw,
  Search,
  Server,
  Settings2,
  Shield,
  Square,
  Wifi,
  X,
} from "lucide-react";
import type { PageCtx } from "./pages";
import { OfflineViewerButton, webThemes } from "./OfflineViewerButton";
import { Select } from "./Select";
import { call } from "./rpc";
import { bytes } from "./format";
import { chatDisplayName } from "./chatDisplay";
import "./WebPublication.css";

type Selection = { slug: string; id: string };
type Chat = Selection & { name: string; messages: number; ready: boolean };
type WebTheme = keyof typeof webThemes;
const themeKeys = Object.keys(webThemes) as WebTheme[];
type PublishConfig = {
  scope: { all: boolean; chats: Selection[] | null };
  themes?: WebTheme[];
  adapter: string;
  lanIPv6: boolean;
  tailscale: boolean;
  port: number;
  auto: boolean;
  keepOnExit: boolean;
  restartOnFailure: boolean;
  restartLimit: number;
};
type SettingsDraft = Partial<Omit<PublishConfig, "scope" | "themes">>;
type PublishMethod = "webPublishSave" | "webPublishStart" | "webPublishStop";
type Endpoint = { kind: "lan" | "tailscale"; url?: string; error?: string; portBlocked?: boolean };
type PortOwner = { pid: number; name: string; path?: string; started?: string; addresses: string[]; canEnd: boolean; reason?: string };
type PortCheck = { port: number; owners?: PortOwner[]; error?: string };
type PublishStatus = {
  config: PublishConfig;
  library: string;
  requested: boolean;
  phase: "stopped" | "starting" | "waiting" | "running";
  message?: string;
  chatError?: string;
  lanError?: string;
  tailError?: string;
  published: number;
  catalogReady: boolean;
  networkReady: boolean;
  portLocked: boolean;
  controlLocked: boolean;
  chats: Chat[];
  adapters: { id: string; name: string; ip?: string; ipv6?: string }[];
  endpoints: Endpoint[];
};

const phaseText = { stopped: "未部署", starting: "正在启动", waiting: "等待连接", running: "部署运行中" };
const networkName = { lan: "局域网", tailscale: "Tailscale" };
const PAGE_SIZE = 60;

function publishedThemes(config?: PublishConfig): WebTheme[] {
  const themes = [...new Set(config?.themes)].filter((id) => themeKeys.includes(id));
  return themes.length ? themes : ["classic"];
}

function sameThemes(left: WebTheme[], right: WebTheme[]) {
  return left[0] === right[0] && left.length === right.length && left.every((id) => right.includes(id));
}

function themeAddress(root: string, theme?: WebTheme) {
  return theme ? root + webThemes[theme].file : root;
}

function PublicationThemes({ themes, dirty, disabled, onChange }: {
  themes: WebTheme[];
  dirty: boolean;
  disabled: boolean;
  onChange: (themes: WebTheme[]) => void;
}) {
  return (
    <section className="panel publish-themes" aria-labelledby="publish-themes-title">
      <header className="panel-head">
        <h3 id="publish-themes-title"><LayoutTemplate size={15} /> 网页主题</h3>
        <span className="publish-theme-note">可多选，至少保留一套。所有主题共用端口和聊天范围，访问权限相同。</span>
        <span className="publish-theme-count" role="status">{dirty && "草稿 · "}已选 {themes.length} 套</span>
      </header>
      <div className="publish-theme-options">
        {themeKeys.map((id) => {
          const { name, description } = webThemes[id];
          const selected = themes.includes(id);
          const isDefault = themes[0] === id;
          const only = selected && themes.length === 1;
          const others = themes.filter((entry) => entry !== id);
          const tip = only ? "至少保留一套主题，请先勾选其他主题" : selected
            ? `取消勾选${name}${isDefault ? `，默认入口将改为${webThemes[others[0]].name}` : ""}`
            : `勾选${name}，与其他已选主题一起部署`;
          return (
            <div key={id} className={`publish-theme-option${selected ? " selected" : ""}`}>
              <label data-tip={disabled ? undefined : tip}>
                <input
                  type="checkbox" aria-label={`部署${name}`} aria-describedby={`publish-description-${id}`}
                  checked={selected} disabled={disabled || only}
                  onChange={() => onChange(selected ? others : [...themes, id])}
                />
                <span><b>{name}</b><small id={`publish-description-${id}`}>{description}</small></span>
              </label>
              {selected && (
                <button
                  type="button" className={isDefault ? "publish-theme-default" : "publish-theme-set"} disabled={disabled}
                  aria-disabled={isDefault || disabled} tabIndex={isDefault ? -1 : 0}
                  aria-label={isDefault ? `${name}是默认入口` : `将${name}设为默认入口`}
                  data-tip={isDefault ? `访问根地址 / 时打开${name}` : `让根地址 / 打开${name}，其他主题仍可单独访问`}
                  onClick={() => { if (!isDefault) onChange([id, ...others]); }}
                >{isDefault ? "默认入口" : "设为默认"}</button>
              )}
            </div>
          );
        })}
      </div>
    </section>
  );
}

function adapterKey(id: string) {
  return id.replace(/^\{|\}$/g, "").toLowerCase();
}

function PortDiagnostics({ check, port, blocked, ending, onCheck, onEnd, onClose }: {
  check?: PortCheck;
  port: number;
  blocked: boolean;
  ending: boolean;
  onCheck?: () => void;
  onEnd: (owner: PortOwner) => void;
  onClose?: () => void;
}) {
  const result = check?.port === port ? check : undefined;
  return (
    <section id="publish-port-result" className={`publish-port-result${blocked ? " is-blocked" : ""}`} aria-label={`端口 ${port} 检查结果`} aria-busy={!result}>
      <div className="publish-port-summary">
        <div>
          <b>{!result ? <LoaderCircle size={15} className="spin" aria-hidden="true" /> : blocked ? <AlertCircle size={15} aria-hidden="true" /> : null}{blocked ? `无法监听端口 ${port}` : `TCP 端口 ${port}`}</b>
          <span role="status">
            {!result ? "正在读取 Windows 监听列表…" : result.error || (
              result.owners?.length ? `${result.owners.length} 个程序正在监听此端口` : blocked
                ? "未发现监听程序。若仍无法部署，请换一个端口。"
                : "当前没有程序监听此端口。"
            )}
          </span>
        </div>
        {(onCheck || onClose) && (
          <div className="publish-port-actions">
            {onCheck && <button className="btn sm ghost" disabled={!result || ending} onClick={onCheck}><RefreshCw size={13} /> 重新检查</button>}
            {onClose && <button className="btn sm ghost publish-icon-button" disabled={ending} onClick={onClose} aria-label="关闭端口检查" data-tip="关闭端口检查"><X size={14} /></button>}
          </div>
        )}
      </div>
      {!!result?.owners?.length && (
        <ul className="publish-port-owners">
          {result.owners.map((owner) => (
            <li key={owner.pid}>
              <div className="publish-port-owner">
                <b data-tip={owner.path}>{owner.name} <small>PID {owner.pid}</small></b>
                <small data-tip={owner.addresses.join(" · ")}>{owner.addresses.join(" · ")}</small>
              </div>
              {owner.canEnd ? (
                <button className="btn sm ghost publish-end-process" disabled={ending} onClick={() => onEnd(owner)}>解除占用</button>
              ) : (
                <small className="publish-owner-reason">{owner.reason}</small>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

function PublicationSwitch({ label, hint, checked, disabled, onChange, className = "" }: {
  label: string;
  hint?: string;
  checked: boolean;
  disabled?: boolean;
  onChange: (value: boolean) => void;
  className?: string;
}) {
  return (
    <label className={`publish-switch ${className}`}>
      <span className="publish-switch-copy"><b>{label}</b>{hint && <small>{hint}</small>}</span>
      <input className="publish-control-input" type="checkbox" role="switch" aria-label={label} checked={checked} disabled={disabled} onChange={(event) => onChange(event.target.checked)} />
      <span className="publish-switch-track" aria-hidden="true" />
    </label>
  );
}

function ChatIdentity({ chat, displayName, mediaCount }: { chat: Chat; displayName: string; mediaCount?: number }) {
  return (
    <>
      <span className="publish-chat-avatar" aria-hidden="true">{Array.from(displayName.trim())[0] || "·"}</span>
      <span className="publish-chat-copy">
        <b data-tip={displayName}>{displayName}</b>
        <small>
          {chat.ready
            ? `${chat.messages.toLocaleString()} 条消息${typeof mediaCount === "number" ? ` · ${mediaCount.toLocaleString()} 媒体` : ""}`
            : "尚未生成网页"}
        </small>
      </span>
    </>
  );
}

export function WebPublication({ ctx }: { ctx: PageCtx }) {
  const [status, setStatus] = useState<PublishStatus>();
  const [scopeDraft, setScopeDraft] = useState<PublishConfig["scope"]>();
  const [themeDraft, setThemeDraft] = useState<WebTheme[]>();
  const [settingsDraft, setSettingsDraft] = useState<SettingsDraft>({});
  const savedThemes = publishedThemes(status?.config);
  const draft = status && {
    ...status.config,
    ...settingsDraft,
    scope: scopeDraft ?? status.config.scope,
    themes: themeDraft ?? savedThemes,
  };
  const [operation, setOperation] = useState<PublishMethod>();
  const busy = !!operation;
  const [rebuildingAll, setRebuildingAll] = useState(false);
  const [query, setQuery] = useState("");
  const [readinessFilter, setReadinessFilter] = useState<"all" | "ready" | "unready">("all");
  const [limit, setLimit] = useState(PAGE_SIZE);
  const [loadError, setLoadError] = useState("");
  const [addressTheme, setAddressTheme] = useState<WebTheme>();
  const [qr, setQR] = useState<{ url: string; src?: string }>();
  const [view, setView] = useState<"console" | "settings">("console");
  const [manualPort, setManualPort] = useState<number>();
  const [check, setCheck] = useState<PortCheck>();
  const [checkRevision, setCheckRevision] = useState(0);
  const [confirmOwner, setConfirmOwner] = useState<{ port: number; owner: PortOwner }>();
  const [ending, setEnding] = useState(false);
  const confirmDialog = useRef<HTMLDialogElement>(null);
  const portCheckButton = useRef<HTMLButtonElement>(null);
  const qrDialog = useRef<HTMLDialogElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const sequence = useRef(0);
  const blockedPort = status?.endpoints.some((endpoint) => endpoint.portBlocked) ? status.config.port : undefined;
  const diagnosticPort = view === "console" ? blockedPort : (
    manualPort === draft?.port || blockedPort === draft?.port ? draft?.port : undefined
  );

  function resetPublication() {
    setScopeDraft(undefined);
    setThemeDraft(undefined);
  }

  function applyStatus(next: PublishStatus) {
    setStatus(next);
    setAddressTheme((current) => current && publishedThemes(next.config).includes(current) ? current : undefined);
  }

  useEffect(() => {
    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout>;
    async function poll() {
      const request = sequence.current;
      try {
        const next = await call<PublishStatus>("webPublishStatus", undefined, controller.signal);
        if (controller.signal.aborted || request !== sequence.current) return;
        applyStatus(next);
        setLoadError("");
      } catch (error) {
        if (!controller.signal.aborted) setLoadError((error as Error).message);
      } finally {
        if (!controller.signal.aborted) timer = setTimeout(poll, 1500);
      }
    }
    resetPublication();
    setSettingsDraft({});
    setAddressTheme(undefined);
    setOperation(undefined);
    setStatus(undefined);
    setQR(undefined);
    setManualPort(undefined);
    setConfirmOwner(undefined);
    void poll();
    return () => {
      sequence.current++;
      controller.abort();
      clearTimeout(timer);
    };
  }, [ctx.boot?.libraryKey]);

  const qrURL = qr?.url;
  const qrAvailable = status?.endpoints.some((entry) => entry.url && !entry.portBlocked && themeAddress(entry.url, addressTheme) === qrURL);
  useEffect(() => {
    if (!qrURL) return;
    if (!qrAvailable) {
      setQR(undefined);
      return;
    }
    const dialog = qrDialog.current;
    if (dialog && !dialog.open) dialog.showModal();
    const controller = new AbortController();
    call<string>("webPublishQR", { url: qrURL }, controller.signal).then(
      (src) => { if (!controller.signal.aborted) setQR({ url: qrURL, src }); },
      (error: Error) => {
        if (controller.signal.aborted) return;
        setQR(undefined);
        ctx.toast(error.message, "error");
      },
    );
    return () => controller.abort();
  }, [qrURL, qrAvailable, ctx.toast]);

  useEffect(() => {
    if (confirmOwner && !confirmDialog.current?.open) confirmDialog.current?.showModal();
  }, [confirmOwner]);

  useEffect(() => {
    setCheck(undefined);
    if (diagnosticPort === undefined) return;
    const controller = new AbortController();
    call<PortOwner[]>("webPublishCheckPort", { port: diagnosticPort }, controller.signal).then(
      (owners) => { if (!controller.signal.aborted) setCheck({ port: diagnosticPort, owners }); },
      (error: Error) => { if (!controller.signal.aborted) setCheck({ port: diagnosticPort, error: error.message }); },
    );
    return () => controller.abort();
  }, [diagnosticPort, checkRevision]);

  function requestPortCheck(port: number) {
    if (view === "settings" && port !== blockedPort) setManualPort(port);
    setCheckRevision((revision) => revision + 1);
  }

  async function endOwner(target: NonNullable<typeof confirmOwner>) {
    const { port, owner } = target;
    setConfirmOwner(undefined);
    setEnding(true);
    try {
      await call("webPublishEndPortOwner", { port, pid: owner.pid, started: owner.started });
      ctx.toast(`已结束 ${owner.name}（PID ${owner.pid}）`, "success");
    } catch (error) {
      ctx.toast((error as Error).message, "error");
    } finally {
      setCheckRevision((revision) => revision + 1);
      setEnding(false);
    }
  }

  function navigate(next: typeof view) {
    setManualPort(undefined);
    if (next === "console") setSettingsDraft({});
    setView(next);
    requestAnimationFrame(() => {
      title.current?.scrollIntoView({ block: "start" });
      title.current?.focus({ preventScroll: true });
    });
  }

  const chatMetaBySlug = useMemo(() => {
    const map = new Map<string, (typeof ctx.chats)[number]>();
    for (const c of ctx.chats) map.set(c.slug, c);
    return map;
  }, [ctx.chats]);

  const selected = useMemo(() => new Map((draft?.scope.chats ?? []).map((chat) => [chat.slug, chat.id])), [draft?.scope.chats]);

  const scopeStats = useMemo(() => {
    const list = status?.chats ?? [];
    let readyCount = 0;
    let unreadyCount = 0;
    let totalMessages = 0;
    let totalMedia = 0;
    let totalImages = 0;
    let totalVideos = 0;
    let totalBytes = 0;
    let totalPages = 0;
    let activeScopeMessages = 0;
    let activeScopeMedia = 0;

    for (const c of list) {
      const row = chatMetaBySlug.get(c.slug);
      const inScope = c.ready && (draft?.scope.all || selected.get(c.slug) === c.id);
      if (c.ready) {
        readyCount++;
        totalMessages += c.messages || row?.messages || 0;
        totalMedia += row?.media || 0;
        totalImages += row?.images || 0;
        totalVideos += row?.videos || 0;
        totalBytes += row?.totalBytes || 0;
        totalPages += row?.pages || 0;
      } else {
        unreadyCount++;
      }
      if (inScope) {
        activeScopeMessages += c.messages || row?.messages || 0;
        activeScopeMedia += row?.media || 0;
      }
    }
    return {
      total: list.length,
      readyCount,
      unreadyCount,
      totalMessages,
      totalMedia,
      totalImages,
      totalVideos,
      totalBytes,
      totalPages,
      activeScopeMessages,
      activeScopeMedia,
    };
  }, [status?.chats, chatMetaBySlug, draft?.scope.all, selected]);

  const filtered = useMemo(() => {
    const term = query.trim().toLocaleLowerCase();
    return (status?.chats ?? []).filter((chat) => {
      if (readinessFilter === "ready" && !chat.ready) return false;
      if (readinessFilter === "unready" && chat.ready) return false;
      if (!term) return true;
      const row = chatMetaBySlug.get(chat.slug);
      const disp = row ? chatDisplayName(row) : chat.name;
      return disp.toLocaleLowerCase().includes(term) || chat.name.toLocaleLowerCase().includes(term);
    });
  }, [query, readinessFilter, status?.chats, chatMetaBySlug]);

  function update(patch: SettingsDraft) {
    setSettingsDraft((previous) => ({ ...previous, ...patch }));
  }

  async function save(method: PublishMethod) {
    if (!status || !draft) return;
    const request = ++sequence.current;
    setOperation(method);
    try {
      // Network settings and the overview each save only their own edits.
      const config = view === "settings" ? { ...status.config, ...settingsDraft, themes: savedThemes } : draft;
      const next = await call<PublishStatus>(method, method === "webPublishStop" ? undefined : config);
      if (request !== sequence.current) return;
      applyStatus(next);
      if (view === "settings") setSettingsDraft({});
      else if (method !== "webPublishStop") resetPublication();
      setQR(undefined);
      if (method === "webPublishSave") ctx.toast(next.requested ? "部署设置已应用" : "部署设置已保存", "success");
      if (method === "webPublishStop") ctx.toast("网页部署已停止", "success");
    } catch (error) {
      if (request === sequence.current) ctx.toast((error as Error).message, "error");
    } finally {
      if (request === sequence.current) {
        sequence.current++;
        setOperation(undefined);
      }
    }
  }

  async function rebuildAllWeb() {
    setRebuildingAll(true);
    try {
      const { taskId } = await call<{ taskId: string }>("startRefreshAllWeb", { libraryKey: ctx.boot?.libraryKey });
      ctx.toast("已加入重建全部网页任务", "success", { label: "查看任务", run: () => ctx.openTask(taskId) });
    } catch (error) {
      ctx.toast((error as Error).message, "error");
    } finally {
      setRebuildingAll(false);
    }
  }

  async function rebuildSingleChat(chat: Chat) {
    try {
      await call("startRefreshWeb", { libraryKey: ctx.boot?.libraryKey, slug: chat.slug });
      ctx.toast(`已加入重建「${chat.name}」网页任务`, "success");
    } catch (error) {
      ctx.toast((error as Error).message, "error");
    }
  }

  async function act(url: string, action: "copy" | "open" | "qr") {
    try {
      if (action === "copy") {
        await navigator.clipboard.writeText(url);
        ctx.toast("访问地址已复制", "success");
      } else if (action === "open") {
        await call("webPublishOpen", { url });
      } else {
        setQR({ url });
      }
    } catch (error) {
      ctx.toast((error as Error).message, "error");
    }
  }

  const lastPubSlug = useRef<string | null>(null);
  useEffect(() => {
    lastPubSlug.current = null;
  }, [query, readinessFilter]);

  function toggle(chat: Chat, shiftKey = false) {
    setScopeDraft((previous) => {
      const scope = previous ?? status?.config.scope;
      if (!scope || scope.all || !chat.ready) return previous;
      const current = scope.chats ?? [];
      const curMap = new Map(current.map((item) => [item.slug, item]));
      const shouldSelect = !(curMap.get(chat.slug)?.id === chat.id);
      const readyVisible = filtered.filter((c) => c.ready);
      let targets = [chat];
      if (shiftKey && lastPubSlug.current) {
        const a = readyVisible.findIndex((c) => c.slug === lastPubSlug.current);
        const b = readyVisible.findIndex((c) => c.slug === chat.slug);
        if (a >= 0 && b >= 0) {
          targets = readyVisible.slice(Math.min(a, b), Math.max(a, b) + 1);
        }
      }
      for (const t of targets) {
        if (shouldSelect) curMap.set(t.slug, { slug: t.slug, id: t.id });
        else curMap.delete(t.slug);
      }
      lastPubSlug.current = chat.slug;
      return { all: false, chats: [...curMap.values()] };
    });
  }

  function selectAllReady() {
    if (!draft || draft.scope.all) return;
    const readyList = (status?.chats ?? []).filter((c) => c.ready).map((c) => ({ slug: c.slug, id: c.id }));
    setScopeDraft({ all: false, chats: readyList });
  }

  function clearSelectedChats() {
    if (draft && !draft.scope.all) setScopeDraft({ all: false, chats: [] });
  }

  if (!status || !draft) {
    return (
      <div className="page publish-page">
        <div className="page-head">
          <div>
            <h1>网页部署</h1>
            <p>在局域网或 Tailscale 上随时浏览离线档案网页与独立媒体库</p>
          </div>
        </div>
        <section className="panel publish-empty" role="status">
          <LoaderCircle size={18} className="spin" />
          <span>{loadError || "正在读取档案库和访问网络…"}</span>
        </section>
      </div>
    );
  }

  const chosen = status.chats.filter((chat) => chat.ready && (draft.scope.all || selected.get(chat.slug) === chat.id)).length;
  const eligible = scopeStats.readyCount;
  const unreadyCount = scopeStats.unreadyCount;
  const networkConfigured = Boolean(draft.adapter || draft.tailscale);
  const scopeDirty = JSON.stringify(status.config.scope) !== JSON.stringify(draft.scope);
  const themesDirty = !sameThemes(savedThemes, draft.themes);
  const settingsDirty = Object.entries(settingsDraft).some(([key, value]) => status.config[key as keyof SettingsDraft] !== value);
  const dirty = view === "settings" ? settingsDirty : scopeDirty || themesDirty;
  const pending = view === "settings" ? "部署设置" : [themesDirty && "网页主题", scopeDirty && "发布范围"].filter(Boolean).join("和");
  const operationText = operation === "webPublishStop" ? "正在停止部署…" : operation === "webPublishStart"
    ? "正在启动部署…" : status.requested ? "正在应用设置…" : "正在保存设置…";
  const validPort = Number.isInteger(draft.port) && draft.port >= 1 && draft.port <= 65535;
  const validLimit = !draft.restartOnFailure || (Number.isInteger(draft.restartLimit) && draft.restartLimit >= 1 && draft.restartLimit <= 10);
  const canStart = Boolean(status.library && chosen && validPort && validLimit && networkConfigured);
  const settingsLocked = busy || status.controlLocked;
  const restartLocked = settingsLocked || status.requested;
  const matchingAdapters = status.adapters.filter((adapter) => draft.adapter === "auto" || adapterKey(adapter.id) === adapterKey(draft.adapter));
  const endpoints = status.endpoints.filter((endpoint) => !endpoint.portBlocked);
  const adapters = [
    { value: "auto", label: "自动选择已连接网卡" },
    ...status.adapters.map((adapter) => ({
      value: adapterKey(adapter.id) === adapterKey(draft.adapter) ? draft.adapter : adapter.id,
      label: `${adapter.name} · ${adapter.ip || adapter.ipv6}`,
    })),
    { value: "", label: "关闭局域网访问" },
  ];
  if (draft.adapter && !adapters.some((adapter) => adapter.value === draft.adapter)) {
    adapters.push({ value: draft.adapter, label: "已选网卡暂不可用" });
  }

  const adapterSummary = !draft.adapter
    ? "已关闭"
    : draft.adapter === "auto"
      ? matchingAdapters[0]
        ? `自动（${matchingAdapters[0].name} · ${matchingAdapters[0].ip || matchingAdapters[0].ipv6 || "已连接"}）`
        : "自动选择已连接网卡"
      : matchingAdapters[0]
        ? `${matchingAdapters[0].name} · ${matchingAdapters[0].ip || matchingAdapters[0].ipv6 || ""}`
        : "已选网卡暂不可用";

  const activeAdapterCount = endpoints.filter((e) => Boolean(e.url)).length;
  const defaultName = webThemes[savedThemes[0]].name;
  const addressName = addressTheme ? webThemes[addressTheme].name : `默认入口 · ${defaultName}`;

  return (
    <div className={view === "settings" ? "page publish-page publish-page-settings" : "page publish-page"}>
      <header className="page-head">
        <div>
          <h1 ref={title} tabIndex={-1}>{view === "console" ? "网页部署" : "部署设置"}</h1>
          <p>{view === "console" ? "通过局域网或 Tailscale 浏览档案网页和媒体库" : "管理局域网网卡、监听端口、Tailscale 访问与后台保活策略"}</p>
        </div>
        <div className="actions">
          {view === "settings" ? (
            <button type="button" className="btn ghost" onClick={() => navigate("console")}>
              <ArrowLeft size={14} /> 返回部署概览
            </button>
          ) : (
            <>
              <OfflineViewerButton ctx={ctx} />
              <button type="button" className="btn ghost" onClick={() => navigate("settings")}>
                <Settings2 size={14} /> 部署设置
              </button>
              {status.requested ? (
                <button type="button" className="btn danger" disabled={busy} onClick={() => void save("webPublishStop")}>
                  {operation === "webPublishStop" ? <LoaderCircle size={14} className="spin" /> : <Square size={13} />} 停止部署
                </button>
              ) : (
                <button type="button" className="btn primary" disabled={busy || !canStart} onClick={() => void save("webPublishStart")}>
                  {operation === "webPublishStart" ? <LoaderCircle size={14} className="spin" /> : <Play size={13} />} 启动部署
                </button>
              )}
            </>
          )}
        </div>
      </header>

      {view === "console" ? (
        <>
          {/* 4-Card Web Deployment Overview KPIs */}
          <section className="stat-grid publish-stats" aria-label="网页部署概览">
            <div className="stat publish-stat-card">
              <span><Globe size={13} /> 服务状态</span>
              <div>
                <b className={status.phase === "running" ? "ok" : status.phase === "waiting" || blockedPort ? "warn" : ""}>
                  {status.phase === "waiting" && blockedPort !== undefined ? "端口被占用" : phaseText[status.phase]}
                </b>
                <em>TCP :{draft.port}</em>
              </div>
              <small>
                {status.phase === "running"
                  ? `${activeAdapterCount} 个入口在线 · 已发布 ${status.published.toLocaleString()} 个聊天`
                  : networkConfigured
                    ? `${draft.adapter ? "局域网" : ""}${draft.adapter && draft.tailscale ? " + " : ""}${draft.tailscale ? "Tailscale" : ""} 就绪`
                    : "尚未配置访问网络"}
              </small>
            </div>

            <div className="stat publish-stat-card">
              <span><CheckCircle2 size={13} /> 可发布聊天</span>
              <div>
                <b>{eligible.toLocaleString()}</b>
                <em>/ {scopeStats.total.toLocaleString()} 个</em>
              </div>
              <small className={unreadyCount > 0 ? "warn" : ""}>
                {draft.scope.all
                  ? (unreadyCount > 0 ? `另有 ${unreadyCount} 个聊天尚未生成网页` : "全部聊天均已生成离线网页")
                  : `当前指定发布 ${chosen.toLocaleString()} 个聊天`}
              </small>
            </div>

            <div className="stat publish-stat-card">
              <span><MessageSquareText size={13} /> 可访问消息</span>
              <div>
                <b>{(draft.scope.all ? scopeStats.totalMessages : scopeStats.activeScopeMessages).toLocaleString()}</b>
                <em>条</em>
              </div>
              <small>
                共 {scopeStats.totalPages.toLocaleString()} 页离线 HTML · 支持站内全文搜索
              </small>
            </div>

            <div className="stat publish-stat-card">
              <span><Images size={13} /> 网页媒体库</span>
              <div>
                <b>{(draft.scope.all ? scopeStats.totalMedia : scopeStats.activeScopeMedia).toLocaleString()}</b>
                <em>个文件</em>
              </div>
              <small>
                {scopeStats.totalBytes > 0
                  ? `已核对 ${bytes(scopeStats.totalBytes)} · ${scopeStats.totalImages.toLocaleString()} 图 / ${scopeStats.totalVideos.toLocaleString()} 视频`
                  : `${scopeStats.totalImages.toLocaleString()} 图 · ${scopeStats.totalVideos.toLocaleString()} 视频`}
              </small>
            </div>
          </section>

          {/* 2-Column Balanced Overview: Access Endpoints (Left) + Config & Capabilities Summary (Right) */}
          <div className="publish-overview-grid">
            <section className="panel publish-status" aria-label="访问地址">
              <div className="publish-status-head">
                <div className="publish-status-title">
                  <h2><Wifi size={15} /> 访问地址与入口</h2>
                  <span data-tip={status.library}><Database size={12} /> {status.library || "尚未打开档案库"}</span>
                </div>
                <div className="publish-state-group">
                  <span className={`publish-state ${status.phase}`} role="status">
                    <span className={`publish-dot ${status.phase}`} />
                    {status.phase === "waiting" && blockedPort !== undefined ? "端口待处理" : phaseText[status.phase]}
                  </span>
                </div>
              </div>

              {status.message && <div className="publish-notice" role="status">{status.message}</div>}

              {activeAdapterCount > 0 && (
                <div className="publish-address-themes publish-filter-pills" role="group" aria-label="切换已发布主题的访问地址">
                  <button
                    type="button" className={!addressTheme ? "on" : ""} aria-pressed={!addressTheme}
                    data-tip={`根地址 / 当前打开${defaultName}，更换默认主题后会随之切换`}
                    onClick={() => setAddressTheme(undefined)}
                  >默认 · {defaultName}</button>
                  <div className="publish-fixed-addresses">
                    <span>固定入口</span>
                    {savedThemes.map((id) => (
                      <button
                        type="button" key={id} className={addressTheme === id ? "on" : ""} aria-pressed={addressTheme === id}
                        data-tip={`查看${webThemes[id].name}的固定地址 /${webThemes[id].file}`}
                        onClick={() => setAddressTheme(id)}
                      >{webThemes[id].name}</button>
                    ))}
                  </div>
                </div>
              )}
              {endpoints.length > 0 ? (
                <div className="publish-endpoints">
                  {endpoints.map((endpoint, index) => {
                    const url = endpoint.url && themeAddress(endpoint.url, addressTheme);
                    const label = `${networkName[endpoint.kind]} ${url?.includes("[") ? "IPv6" : "IPv4"} ${addressName}`;
                    return (
                      <div className="publish-endpoint" key={endpoint.url || `${endpoint.kind}-${index}`}>
                        <span className="publish-endpoint-label">
                          {endpoint.kind === "lan" ? <Wifi size={15} /> : <Shield size={15} />}
                          <span>{networkName[endpoint.kind]}</span>
                          {endpoint.url && <small>{endpoint.url.includes("[") ? "IPv6" : "IPv4"}</small>}
                        </span>
                        {url ? (
                          <>
                            <button type="button" className="publish-address" data-tip={`在浏览器打开 ${url}`} onClick={() => void act(url, "open")}>
                              <code>{url}</code>
                            </button>
                            <div className="publish-endpoint-actions">
                              <button className="btn sm ghost" aria-label={`复制 ${label} 地址`} data-tip={`复制 ${addressName} 地址`} onClick={() => void act(url, "copy")}>
                                <Copy size={14} />
                              </button>
                              <button className="btn sm ghost" aria-label={`打开 ${label} 地址`} data-tip={`在浏览器打开 ${addressName}`} onClick={() => void act(url, "open")}>
                                <ExternalLink size={14} />
                              </button>
                              <button className="btn sm ghost" aria-label={`${label} 二维码`} data-tip={`显示 ${addressName} 二维码`} onClick={() => void act(url, "qr")}>
                                <QrCode size={14} />
                              </button>
                            </div>
                          </>
                        ) : (
                          <span className="publish-endpoint-error">{endpoint.error}</span>
                        )}
                      </div>
                    );
                  })}
                </div>
              ) : blockedPort === undefined && (!status.requested || !status.message) && (
                <div className="publish-standby">
                  <div className="publish-standby-icon"><Globe size={22} /></div>
                  <div className="publish-standby-copy">
                    <strong>{status.requested ? "正在准备访问入口…" : "本地 HTTP 网页服务尚未启动"}</strong>
                    <p>
                      {status.requested
                        ? "正在绑定监听端口并生成局域网 / Tailscale 地址。"
                        : networkConfigured
                          ? `点击右上角「启动部署」后，将在端口 :${draft.port} 启动只读档案网页，支持手机、平板或同网络电脑扫码访问。`
                          : "请先在「部署设置」中选择局域网网卡或开启 Tailscale 访问。"}
                    </p>
                  </div>
                  {!status.requested && (
                    <div className="publish-standby-actions">
                      {networkConfigured ? (
                        <button type="button" className="btn sm primary" disabled={busy || !canStart} onClick={() => void save("webPublishStart")}>
                          <Play size={12} /> 立即启动
                        </button>
                      ) : (
                        <button type="button" className="btn sm primary" onClick={() => navigate("settings")}>
                          <Settings2 size={12} /> 配置访问网络
                        </button>
                      )}
                    </div>
                  )}
                </div>
              )}

              {blockedPort !== undefined && (
                <PortDiagnostics
                  port={blockedPort}
                  check={check}
                  blocked
                  ending={ending}
                  onCheck={() => requestPortCheck(blockedPort)}
                  onEnd={(owner) => setConfirmOwner({ port: blockedPort, owner })}
                />
              )}
            </section>

            <section className="panel publish-summary-card" aria-label="当前运行配置">
              <header className="panel-head">
                <h3><Server size={15} /> 运行配置</h3>
                <button type="button" className="btn sm ghost" onClick={() => navigate("settings")}>
                  <Settings2 size={12} /> 调整配置
                </button>
              </header>
              <div className="publish-config-list">
                <div className="publish-config-row">
                  <span>{status.phase === "running" ? "已发布主题" : "已保存主题"}</span>
                  <strong className="publish-config-themes">
                    {savedThemes.map((id, index) => <span key={id}>{webThemes[id].name}{index === 0 && <em className="publish-mini-tag on">默认</em>}</span>)}
                  </strong>
                </div>
                <div className="publish-config-row">
                  <span>局域网网卡</span>
                  <strong title={adapterSummary}>{adapterSummary}</strong>
                </div>
                <div className="publish-config-row">
                  <span>监听端口与协议</span>
                  <strong>
                    TCP :{draft.port}
                    <em className={`publish-mini-tag ${draft.lanIPv6 ? "on" : ""}`}>{draft.lanIPv6 ? "IPv4 + IPv6" : "仅 IPv4"}</em>
                  </strong>
                </div>
                <div className="publish-config-row">
                  <span>Tailscale 远端访问</span>
                  <strong>
                    <em className={`publish-mini-tag ${draft.tailscale ? "on" : ""}`}>{draft.tailscale ? "已启用" : "未启用"}</em>
                    {draft.tailscale && status.tailError && <small className="warn">{status.tailError}</small>}
                  </strong>
                </div>
                <div className="publish-config-row">
                  <span>后台保活策略</span>
                  <strong>
                    {draft.keepOnExit ? "退出客户端后继续运行" : "随客户端退出停止"}
                    {draft.auto ? " · 开机自启" : ""}
                    {draft.restartOnFailure ? ` · 异常重启(≤${draft.restartLimit}次)` : ""}
                  </strong>
                </div>
              </div>
            </section>
          </div>

          <PublicationThemes
            themes={draft.themes} dirty={themesDirty} disabled={settingsLocked}
            onChange={(next) => setThemeDraft(sameThemes(next, savedThemes) ? undefined : next)}
          />

          {/* Full-Width Scope & Chat Readiness Explorer */}
          <section className="panel publish-scope">
            <header className="panel-head">
              <h3><ListChecks size={15} /> 发布范围与聊天就绪状态</h3>
              <div className="panel-head-actions">
                <span className="publish-selection-count">
                  {status.catalogReady ? `${draft.scope.all ? "纳入部署" : "已勾选"} ${chosen.toLocaleString()} / ${scopeStats.total.toLocaleString()} 个聊天` : "读取中…"}
                </span>
                {unreadyCount > 0 && (
                  <button
                    type="button"
                    className="btn sm ghost"
                    disabled={rebuildingAll}
                    onClick={() => void rebuildAllWeb()}
                    data-tip="为尚未生成网页的聊天统一补齐离线网页与媒体索引"
                  >
                    <RefreshCw size={12} className={rebuildingAll ? "spin" : ""} /> 补齐全部网页 ({unreadyCount})
                  </button>
                )}
              </div>
            </header>

            <div className="publish-body">
              <div className="publish-scope-controls">
                <div className="publish-scope-options" role="radiogroup" aria-label="发布范围">
                  <label data-tip="所有已生成网页的聊天都会自动纳入部署，后续新归档或更新的聊天也会自动同步发布">
                    <input className="publish-control-input" type="radio" name="publish-scope" checked={draft.scope.all} disabled={settingsLocked} onChange={() => setScopeDraft({ ...draft.scope, all: true })} />
                    <span>整个档案库</span>
                  </label>
                  <label data-tip="仅部署手动勾选的聊天网页">
                    <input className="publish-control-input" type="radio" name="publish-scope" checked={!draft.scope.all} disabled={settingsLocked} onChange={() => setScopeDraft({ all: false, chats: draft.scope.chats ?? [] })} />
                    <span>指定聊天</span>
                  </label>
                </div>

                {status.catalogReady && !status.chatError && status.chats.length > 0 && (
                  <>
                    <div className="publish-filter-pills" role="group" aria-label="按就绪状态筛选">
                      <button type="button" className={readinessFilter === "all" ? "on" : ""} onClick={() => { setReadinessFilter("all"); setLimit(PAGE_SIZE); }}>
                        全部 <small>{scopeStats.total}</small>
                      </button>
                      <button type="button" className={readinessFilter === "ready" ? "on" : ""} onClick={() => { setReadinessFilter("ready"); setLimit(PAGE_SIZE); }}>
                        已就绪 <small>{eligible}</small>
                      </button>
                      {unreadyCount > 0 && (
                        <button type="button" className={readinessFilter === "unready" ? "on" : ""} onClick={() => { setReadinessFilter("unready"); setLimit(PAGE_SIZE); }}>
                          待生成网页 <small>{unreadyCount}</small>
                        </button>
                      )}
                    </div>

                    <label className="publish-search">
                      <Search size={13} />
                      <input
                        aria-label="搜索聊天"
                        placeholder="搜索聊天名称…"
                        value={query}
                        onChange={(event) => { setQuery(event.target.value); setLimit(PAGE_SIZE); }}
                      />
                      {query && (
                        <button type="button" className="media-search-clear" aria-label="清除搜索" onClick={() => setQuery("")}>
                          <X size={12} />
                        </button>
                      )}
                    </label>

                    {!draft.scope.all && (
                      <div className="publish-bulk-select">
                        <button type="button" className="btn sm ghost" disabled={settingsLocked || eligible === 0} onClick={selectAllReady}>全选已就绪</button>
                        <button type="button" className="btn sm ghost" disabled={settingsLocked || chosen === 0} onClick={clearSelectedChats}>清空</button>
                      </div>
                    )}
                  </>
                )}
              </div>

              {!status.catalogReady ? (
                <p className="publish-note publish-loading" role="status"><LoaderCircle size={14} className="spin" /> 正在读取可发布聊天…</p>
              ) : status.chatError ? (
                <p className="publish-note" role="status">{status.chatError}</p>
              ) : (
                <>
                  {filtered.length > 0 ? (
                    <ul className="publish-chat-list" aria-label="聊天列表">
                      {filtered.slice(0, limit).map((chat) => {
                        const row = chatMetaBySlug.get(chat.slug);
                        const disp = row ? chatDisplayName(row) : chat.name;
                        const pressed = draft.scope.all ? chat.ready : selected.get(chat.slug) === chat.id;
                        return (
                          <li key={chat.slug}>
                            {!draft.scope.all && chat.ready ? (
                              <button type="button" className="publish-chat publish-chat-button" aria-label={disp} aria-pressed={pressed} disabled={settingsLocked} onMouseDown={(e) => { if (e.shiftKey) e.preventDefault(); }} onClick={(e) => toggle(chat, e.shiftKey)}>
                                <ChatIdentity chat={chat} displayName={disp} mediaCount={row?.media} />
                                <span className="publish-chat-indicator" aria-hidden="true">
                                  {pressed ? <><Check size={13} /> 已选</> : <Plus size={14} />}
                                </span>
                              </button>
                            ) : chat.ready ? (
                              <div
                                className="publish-chat publish-chat-ready"
                                role="button"
                                tabIndex={0}
                                onClick={() => { ctx.setSelected(chat.slug); ctx.go("chats"); }}
                                onKeyDown={(e) => {
                                  if (e.key === "Enter" || e.key === " ") {
                                    e.preventDefault();
                                    ctx.setSelected(chat.slug);
                                    ctx.go("chats");
                                  }
                                }}
                              >
                                <ChatIdentity chat={chat} displayName={disp} mediaCount={row?.media} />
                                <span className="publish-ready-pill"><Check size={11} /> 已就绪</span>
                              </div>
                            ) : (
                              <div className="publish-chat publish-chat-unready">
                                <ChatIdentity chat={chat} displayName={disp} mediaCount={row?.media} />
                                <button type="button" className="btn sm ghost" onClick={() => void rebuildSingleChat(chat)}>
                                  <RefreshCw size={11} /> 重建网页
                                </button>
                              </div>
                            )}
                          </li>
                        );
                      })}
                    </ul>
                  ) : (
                    <p className="publish-note">{query || readinessFilter !== "all" ? "当前筛选条件下没有匹配的聊天" : "当前档案库还没有聊天"}</p>
                  )}

                  {filtered.length > limit && (
                    <div className="publish-more-row">
                      <button type="button" className="btn sm ghost" onClick={() => setLimit((n) => n + PAGE_SIZE)}>
                        显示更多（剩余 {filtered.length - limit} 个）
                      </button>
                    </div>
                  )}
                </>
              )}
            </div>
          </section>
        </>
      ) : (
        <div className="publish-settings-panel">
          <section className="panel publish-network" aria-labelledby="publish-network-title">
            <header className="panel-head">
              <Wifi size={16} aria-hidden="true" />
              <div>
                <h3 id="publish-network-title">访问网络</h3>
                {status.requested && !networkConfigured && <p>要关闭所有访问入口，请停止部署。</p>}
              </div>
            </header>
            <div className="publish-body">
              <div className="publish-network-fields">
                <div className="field">
                  <span>局域网网卡</span>
                  <Select value={draft.adapter} options={adapters} onChange={(adapter) => update({ adapter })} ariaLabel="局域网网卡" disabled={settingsLocked} />
                </div>
                <div className="field">
                  <label htmlFor="publish-port">网页访问端口</label>
                  <div className="publish-port-control">
                    <input
                      id="publish-port"
                      type="number"
                      min={1}
                      max={65535}
                      value={draft.port || ""}
                      disabled={settingsLocked || status.portLocked}
                      aria-invalid={!validPort}
                      aria-describedby={!validPort || status.portLocked ? "publish-port-hint" : undefined}
                      onChange={(event) => { setManualPort(undefined); update({ port: Number(event.target.value) }); }}
                    />
                    <button type="button" className="btn ghost" ref={portCheckButton} disabled={!validPort || ending} aria-controls={diagnosticPort === undefined ? undefined : "publish-port-result"} onClick={() => requestPortCheck(draft.port)}>检查占用</button>
                  </div>
                  {(!validPort || status.portLocked) && <small id="publish-port-hint">{!validPort ? "端口范围为 1–65535。" : "停止部署后可修改端口。"}</small>}
                </div>
              </div>
              {diagnosticPort !== undefined && (
                <PortDiagnostics
                  port={diagnosticPort}
                  check={check}
                  blocked={diagnosticPort === blockedPort}
                  ending={ending}
                  onEnd={(owner) => setConfirmOwner({ port: diagnosticPort, owner })}
                  onClose={diagnosticPort !== blockedPort ? () => { setManualPort(undefined); portCheckButton.current?.focus(); } : undefined}
                />
              )}
              <div className="publish-network-switches">
                <PublicationSwitch
                  label="允许 IPv6 访问"
                  hint={!networkConfigured ? "启用局域网或 Tailscale 后可设置" : "关闭后仅监听并展示 IPv4 地址（同时作用于局域网与 Tailscale）"}
                  checked={draft.lanIPv6}
                  disabled={settingsLocked || !networkConfigured}
                  onChange={(lanIPv6) => update({ lanIPv6 })}
                />
                <PublicationSwitch
                  label="允许 Tailscale 访问"
                  hint={draft.tailscale ? status.tailError : undefined}
                  checked={draft.tailscale}
                  disabled={settingsLocked}
                  onChange={(tailscale) => update({ tailscale })}
                />
              </div>
              {!status.networkReady && <p className="publish-note publish-loading" role="status"><LoaderCircle size={14} className="spin" /> 正在检测访问网络…</p>}
              {draft.adapter && status.networkReady && matchingAdapters.length === 0 && (
                <p className="publish-note" role="status">{draft.adapter === "auto" ? status.lanError || "连接 Wi-Fi 或网线后，部署会自动获取局域网地址。" : "所选网卡当前不可用，可切换到自动选择。"}</p>
              )}
            </div>
          </section>

          <section className="panel publish-background" aria-labelledby="publish-background-title">
            <header className="panel-head"><h3 id="publish-background-title"><Monitor size={15} /> 后台运行</h3></header>
            <div className="publish-body publish-lifecycle">
              <PublicationSwitch label="退出客户端后继续部署" hint="从托盘退出后，网页仍可访问" checked={draft.keepOnExit} disabled={settingsLocked} onChange={(keepOnExit) => update({ keepOnExit })} />
              <PublicationSwitch label="登录 Windows 后自动部署" hint="恢复上次开启的部署" checked={draft.auto} disabled={settingsLocked} onChange={(auto) => update({ auto })} />
              <div className="publish-recovery">
                <PublicationSwitch label="故障时自动重启" hint={status.requested ? "停止部署后可更改重启设置" : "后台进程异常退出时尝试恢复"} checked={draft.restartOnFailure} disabled={restartLocked} onChange={(restartOnFailure) => update({ restartOnFailure })} />
                {draft.restartOnFailure && (
                  <label className="publish-limit">
                    <span>重启上限</span>
                    <span className="publish-limit-control">
                      <input type="number" aria-label="重启上限" min={1} max={10} value={draft.restartLimit || ""} disabled={restartLocked} onChange={(event) => update({ restartLimit: Number(event.target.value) })} />
                      <span>次 · 间隔 5 秒</span>
                    </span>
                  </label>
                )}
                {!validLimit && <p className="publish-note" role="status">重启上限须在 1 到 10 次之间</p>}
              </div>
            </div>
          </section>
        </div>
      )}

      {status.controlLocked && view === "settings" && <p className="publish-settings-lock" role="status">{status.message || "后台部署进程正在恢复，连接后即可修改设置。"}</p>}
      {(dirty || busy) && (
        <div className="publish-footer">
          <span aria-live="polite">{busy ? <><LoaderCircle size={13} className="spin" /> {operationText}</> : `${pending}尚未${status.requested ? "应用" : "保存"}`}</span>
          <button className="btn ghost" disabled={busy || !dirty} onClick={() => view === "settings" ? setSettingsDraft({}) : resetPublication()}><RefreshCw size={13} /> 恢复设置</button>
          <button className="btn primary" disabled={settingsLocked || !dirty || !validPort || !validLimit || (status.requested && !networkConfigured)} onClick={() => void save("webPublishSave")}>{status.requested ? "应用设置" : "保存设置"}</button>
        </div>
      )}

      {qr && (
        <dialog className="publish-qr" ref={qrDialog} onClose={() => setQR(undefined)} aria-modal="true" aria-labelledby="publish-qr-title">
          <header><h2 id="publish-qr-title">扫码打开 {addressName}</h2><button className="btn sm ghost publish-icon-button" aria-label="关闭二维码" data-tip="关闭二维码" onClick={() => qrDialog.current?.close()}><X size={16} /></button></header>
          <div className="publish-qr-image" aria-busy={!qr.src}>
            {qr.src ? <img src={qr.src} alt={`${addressName}访问地址二维码`} width={220} height={220} /> : <LoaderCircle size={20} className="spin" aria-label="正在生成二维码" />}
          </div>
          <code>{qr.url}</code>
        </dialog>
      )}
      {confirmOwner && (
        <dialog className="publish-confirm" role="alertdialog" ref={confirmDialog} onClose={() => setConfirmOwner(undefined)} aria-modal="true" aria-labelledby="publish-confirm-title" aria-describedby="publish-confirm-target publish-confirm-message">
          <header>
            <AlertCircle size={18} aria-hidden="true" />
            <h2 id="publish-confirm-title">结束程序以释放端口？</h2>
          </header>
          <div className="publish-confirm-body">
            <div id="publish-confirm-target" className="publish-confirm-target">
              <strong>{confirmOwner.owner.name}</strong>
              <span>PID {confirmOwner.owner.pid} · TCP 端口 {confirmOwner.port}</span>
            </div>
            <p id="publish-confirm-message">结束程序会中断连接，未保存的工作可能丢失。</p>
          </div>
          <footer className="modal-actions">
            <button className="btn ghost" autoFocus onClick={() => confirmDialog.current?.close()}>取消</button>
            <button className="btn danger" onClick={() => void endOwner(confirmOwner)}>结束程序</button>
          </footer>
        </dialog>
      )}
    </div>
  );
}
