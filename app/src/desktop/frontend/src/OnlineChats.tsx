import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { openContextMenu } from "./ContextMenu";
import {
  AlertCircle,
  CheckCircle2,
  CloudDownload,
  Copy,
  Crown,
  FolderOpen,
  Hash,
  Loader2,
  MessageSquare,
  Pin,
  RefreshCw,
  Search,
  UserRound,
} from "lucide-react";
import { call } from "./rpc";
import { applyRangeSelect } from "./selection";
import { ChatAvatar } from "./ChatAvatar";
import { bytes, dateTime } from "./format";
import { Select } from "./Select";
import { AllOnlineUpdateDialog, OnlineUpdateDialog, onlineTargetFromChat, type OnlineUpdateTarget } from "./OnlineUpdateDialog";
import type { PageCtx } from "./pages";
import type { OnlineChat, OnlineChats } from "./types";
import { chatPlanOwners, filterOnlineChats, matchesOnlineChatFilter, ONLINE_CHAT_FILTERS, onlineChatOwnership, onlineChatTypeMeta, ownershipCountLabel, type OnlineChatFilter } from "./onlineChatFilters";

function countOnlineChats(chats: OnlineChat[]): Record<OnlineChatFilter, number> {
  return {
    all: chats.length,
    private: chats.filter((chat) => matchesOnlineChatFilter(chat, "private")).length,
    group: chats.filter((chat) => matchesOnlineChatFilter(chat, "group")).length,
    channel: chats.filter((chat) => matchesOnlineChatFilter(chat, "channel")).length,
    archived: chats.filter((chat) => matchesOnlineChatFilter(chat, "archived")).length,
    local: chats.filter((chat) => matchesOnlineChatFilter(chat, "local")).length,
  };
}

function shortWhen(seconds: number | undefined, today: string): string {
  if (!seconds) return "";
  const d = new Date(seconds * 1000);
  const now = new Date();
  const sameDay = d.toDateString() === today;
  const pad = (n: number) => String(n).padStart(2, "0");
  if (sameDay) return `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (d.toDateString() === yesterday.toDateString()) return "昨天";
  if (d.getFullYear() === now.getFullYear()) return `${d.getMonth() + 1} 月 ${d.getDate()} 日`;
  return `${d.getFullYear()}/${d.getMonth() + 1}/${d.getDate()}`;
}

function fullWhen(seconds?: number): string {
  if (!seconds) return "--";
  const d = new Date(seconds * 1000);
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

const OnlineChatRow = memo(function OnlineChatRow({
  chat: c,
  selected,
  checked,
  duplicateName,
  today,
  plans,
  onSelect,
  onToggle,
}: {
  chat: OnlineChat;
  selected: boolean;
  checked: boolean;
  duplicateName: boolean;
  today: string;
  plans: string[];
  onSelect: (peer: string) => void;
  onToggle: (peer: string, shiftKey: boolean) => void;
}) {
  const meta = onlineChatTypeMeta(c.type);
  const planText = plans.length > 0 ? `计划 · ${plans.join("、")}` : "";
  return (
    <div className={`online-row-wrap ${selected ? "is-selected" : ""} ${checked ? "is-checked" : ""}`}>
      <label className="online-row-check" onMouseDown={(e) => { if (e.shiftKey) e.preventDefault(); }}>
        <input
          type="checkbox"
          checked={checked}
          onClick={(e) => onToggle(c.peer, e.shiftKey)}
          onChange={() => undefined}
          aria-label={`选择 ${c.name}`}
        />
      </label>
      <button
        type="button"
        aria-pressed={selected}
        className={`online-row ${selected ? "on" : ""}`}
        onClick={() => onSelect(c.peer)}
        onContextMenu={(e) => {
          openContextMenu(e, [
            { type: "label", label: c.name },
            {
              label: "查看该聊天",
              icon: <MessageSquare size={14} />,
              onSelect: () => onSelect(c.peer),
            },
            {
              label: checked ? "取消勾选" : "勾选此聊天",
              icon: <CheckCircle2 size={14} />,
              onSelect: () => onToggle(c.peer, false),
            },
            { type: "divider" },
            {
              label: "复制聊天名称",
              icon: <Copy size={14} />,
              onSelect: () => void navigator.clipboard?.writeText(c.name),
            },
            {
              label: "复制 Chat ID",
              icon: <Copy size={14} />,
              onSelect: () => void navigator.clipboard?.writeText(String(c.id)),
            },
            ...(c.username ? [{
              label: `复制 @${c.username}`,
              icon: <Copy size={14} />,
              onSelect: () => void navigator.clipboard?.writeText(`@${c.username}`),
            }] : []),
          ]);
        }}
      >
        <ChatAvatar name={c.name} peer={c.peer} avatar={c.avatar} />
        <span className="online-row-main">
          <span className="online-row-top">
            <b>{c.name}</b>
            {c.pinned && <Pin size={11} className="online-pin" />}
            {c.archived && <span className="online-type archived">归档夹</span>}
          </span>
          <span className="online-row-sub">
            <span className="online-row-identity">
              <span className="online-row-kind">{meta.label}</span>
              {duplicateName && <span className="online-row-id" title={`Chat ID: ${c.id}`}>ID {c.id}</span>}
              {c.username && <span className="online-username">@{c.username}</span>}
            </span>
          </span>
        </span>
        <span className="online-row-side">
          <span className="online-row-side-top">
            <span className="online-time">{shortWhen(c.lastDate, today)}</span>
            {!!c.unread && <span className="online-unread">{c.unread > 99 ? "99+" : c.unread}</span>}
          </span>
          {(planText || c.archivedLocally) && (
            <span className="online-row-badges">
              {planText && (
                <span className="online-row-plans" data-tip={`归属计划：${plans.join("、")}`}>
                  {planText}
                </span>
              )}
              {c.archivedLocally && (
                <span className="online-local-pill" title="已归档到本地">
                  <CheckCircle2 size={11} />
                  <span>已归档</span>
                </span>
              )}
            </span>
          )}
        </span>
      </button>
    </div>
  );
});

const OnlineChatList = memo(function OnlineChatList({
  chats,
  selectedPeer,
  loading,
  hasData,
  emptyTitle,
  emptyHint,
  checkedPeers,
  duplicateNames,
  today,
  planOwners,
  onSelect,
  onToggle,
}: {
  chats: OnlineChat[];
  selectedPeer: string;
  loading: boolean;
  hasData: boolean;
  emptyTitle?: string;
  emptyHint?: string;
  checkedPeers: Set<string>;
  duplicateNames: Set<string>;
  today: string;
  planOwners: Record<string, string[]>;
  onSelect: (peer: string) => void;
  onToggle: (peer: string, shiftKey: boolean) => void;
}) {
  return (
    <div className="online-list" role="region" aria-label="在线聊天列表">
      {loading && !hasData ? (
        Array.from({ length: 9 }).map((_, i) => (
          <div key={i} className="online-row skeleton">
            <span className="online-avatar skeleton-block" />
            <span className="online-row-main"><i className="skeleton-line w-160" /><i className="skeleton-line w-220" /></span>
          </div>
        ))
      ) : chats.length === 0 ? (
        <div className="online-list-empty">
          <Search size={22} />
          <b>{emptyTitle || "没有匹配的会话"}</b>
          <span>{emptyHint || "换一个关键词或筛选条件。"}</span>
        </div>
      ) : (
        chats.map((chat) => (
          <OnlineChatRow
            key={chat.peer}
            chat={chat}
            selected={chat.peer === selectedPeer}
            checked={checkedPeers.has(chat.peer)}
            duplicateName={duplicateNames.has(chat.name.trim().toLowerCase())}
            today={today}
            plans={planOwners[chat.peer] ?? []}
            onSelect={onSelect}
            onToggle={onToggle}
          />
        ))
      )}
      {loading && hasData && <div className="online-loading-more"><Loader2 size={14} className="spin" /> 正在刷新…</div>}
    </div>
  );
});

export function OnlineChatsPage({ ctx }: { ctx: PageCtx }) {
  const [data, setData] = useState<OnlineChats | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [filter, setFilter] = useState<OnlineChatFilter>("all");
  const [onlyOwned, setOnlyOwned] = useState(false);
  const [folderId, setFolderId] = useState<number | null>(null);
  const [query, setQuery] = useState("");
  const [sort, setSort] = useState("recent");
  const [selectedPeer, setSelectedPeer] = useState("");
  const [previewTarget, setPreviewTarget] = useState<OnlineUpdateTarget | null>(null);
  const [checkedPeers, setCheckedPeers] = useState<Set<string>>(new Set());
  const [batchOpen, setBatchOpen] = useState(false);
  const [planOwners, setPlanOwners] = useState<Record<string, string[]>>({});
  const selectAllRef = useRef<HTMLInputElement>(null);
  const request = useRef(0);

  const loadPlanOwners = async () => {
    try {
      const result = await call<{ plans?: Array<{ name: string; targets: Array<{ peer: string }> }> }>("syncPlanList");
      setPlanOwners(chatPlanOwners(result.plans ?? []));
    } catch { /* plan ownership is optional in the online list */ }
  };

  const load = async (announce = false, useCache = false) => {
    const seq = ++request.current;
    let liveApplied = false;
    void loadPlanOwners();
    setLoading(true);
    setError("");
    if (useCache) {
      // Show the snapshot as soon as it arrives, without delaying the live request.
      void call<OnlineChats | null>("onlineChatsCached")
        .then((cached) => {
          if (seq !== request.current || liveApplied || !cached?.chats?.length) return;
          setData(cached);
        })
        .catch(() => undefined);
    }
    try {
      const res = await call<OnlineChats>("onlineChats", { timeout: 35 });
      if (seq !== request.current) return;
      liveApplied = true;
      setData(res);
      if (res.error) setError(res.error);
      if (announce && res.source !== "cache" && !res.error) ctx.toast(`已刷新 ${res.chats.length} 个在线会话`);
    } catch (e) {
      if (seq !== request.current) return;
      setError((e as Error).message);
    } finally {
      if (seq === request.current) setLoading(false);
    }
  };

  useEffect(() => {
    let cancelled = false;
    // Deferring one microtask also avoids duplicating the request in StrictMode's
    // development-only mount/cleanup cycle.
    void Promise.resolve().then(() => { if (!cancelled) void load(false, true); });
    return () => {
      cancelled = true;
      request.current++;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const avatarSeed = data?.fetchedAt;
  useEffect(() => {
    if (data?.chats) ctx.applyOnlineSnapshot(data.chats);
  }, [data?.chats, ctx.applyOnlineSnapshot]);
  useEffect(() => {
    // Avatar downloads and live dialog retrieval share a backend lock. Waiting
    // until the refresh settles prevents cached avatars from delaying it.
    if (!data || loading || !ctx.boot?.hasSession) return;
    const peers = data.chats.slice(0, 16).filter((c) => c.hasPhoto && !c.avatar).map((c) => c.peer);
    if (peers.length === 0) return;
    let cancelled = false;
    void call<Record<string, string>>("onlineAvatars", { peers, timeout: 30 })
      .then((avatars) => {
        if (cancelled || Object.keys(avatars).length === 0) return;
        setData((prev) => prev ? {
          ...prev,
          chats: prev.chats.map((c) => avatars[c.peer] ? { ...c, avatar: avatars[c.peer] } : c),
        } : prev);
      })
      .catch(() => undefined);
    return () => { cancelled = true; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [avatarSeed, loading, ctx.boot?.hasSession]);

  const chats = useMemo(() => (data?.chats ?? []).map((chat) => ctx.onlineAvatarImages[chat.peer]
    ? { ...chat, avatar: ctx.onlineAvatarImages[chat.peer] }
    : chat), [data?.chats, ctx.onlineAvatarImages]);

  const duplicateNames = useMemo(() => {
    const counts = new Map<string, number>();
    for (const c of chats) {
      const k = c.name.trim().toLowerCase();
      if (!k) continue;
      counts.set(k, (counts.get(k) || 0) + 1);
    }
    const dupes = new Set<string>();
    for (const [k, n] of counts) {
      if (n > 1) dupes.add(k);
    }
    return dupes;
  }, [chats]);

  const counts = useMemo(() => countOnlineChats(chats), [chats]);
  const ownership = useMemo(() => {
    const owned: OnlineChat[] = [];
    const unknown: OnlineChat[] = [];
    for (const chat of chats) {
      const state = onlineChatOwnership(chat);
      if (state === "owned") owned.push(chat);
      if (state === "unknown") unknown.push(chat);
    }
    return {
      owned,
      unknown,
      ownedPeers: new Set(owned.map((chat) => chat.peer)),
      unknownPeers: new Set(unknown.map((chat) => chat.peer)),
    };
  }, [chats]);
  const filterCounts = useMemo(() => onlyOwned ? countOnlineChats(ownership.owned) : counts, [onlyOwned, ownership, counts]);
  const unknownCounts = useMemo(() => countOnlineChats(onlyOwned ? ownership.unknown : []), [onlyOwned, ownership]);

  const folders = data?.folders ?? [];
  const activeFolder = folderId == null ? null : folders.find((f) => f.id === folderId) ?? null;
  const folderPeers = useMemo(() => new Set(activeFolder?.peers ?? []), [activeFolder]);

  useEffect(() => {
    if (folderId != null && data && !folders.some((f) => f.id === folderId)) setFolderId(null);
  }, [data, folders, folderId]);

  useEffect(() => {
    if (!ctx.onlineRequest) return;
    setFolderId(null);
    setOnlyOwned(false);
    setFilter(ONLINE_CHAT_FILTERS.find(({ key }) => key === ctx.onlineRequest?.filter)?.key ?? "all");
  }, [ctx.onlineRequest?.seq]);

  const { visible, unknownInScope } = useMemo(() => {
    const { chats: list, unknownOwnership: unknownInScope } = filterOnlineChats(chats, {
      filter, folderPeers: activeFolder ? folderPeers : null, onlyOwned, query,
    });
    if (sort === "name") {
      return { visible: [...list].sort((a, b) => a.name.localeCompare(b.name, "zh-CN")), unknownInScope };
    }
    return { visible: list, unknownInScope };
  }, [activeFolder, chats, filter, folderPeers, onlyOwned, query, sort]);

  useEffect(() => {
    if (visible.length === 0) {
      setSelectedPeer("");
      return;
    }
    if (!visible.some((c) => c.peer === selectedPeer)) setSelectedPeer(visible[0].peer);
  }, [visible, selectedPeer]);

  const selected = visible.find((c) => c.peer === selectedPeer) || chats.find((c) => c.peer === selectedPeer) || null;
  const visibleChecked = visible.filter((chat) => checkedPeers.has(chat.peer)).length;
  const allVisibleChecked = visible.length > 0 && visibleChecked === visible.length;
  const selectedOnline = useMemo(() => chats.filter((chat) => checkedPeers.has(chat.peer)), [chats, checkedPeers]);
  useEffect(() => {
    if (selectAllRef.current) selectAllRef.current.indeterminate = visibleChecked > 0 && !allVisibleChecked;
  }, [visibleChecked, allVisibleChecked]);
  useEffect(() => {
    if (!data) return;
    const peers = new Set(data.chats.map((chat) => chat.peer));
    setCheckedPeers((current) => {
      const next = new Set([...current].filter((peer) => peers.has(peer)));
      return next.size === current.size ? current : next;
    });
  }, [data]);
  const lastCheckedPeer = useRef<string | null>(null);
  const visiblePeersRef = useRef<string[]>([]);
  visiblePeersRef.current = visible.map((chat) => chat.peer);
  useEffect(() => {
    lastCheckedPeer.current = null;
  }, [filter, folderId, onlyOwned, query, sort]);
  const toggleChecked = useCallback((peer: string, shiftKey = false) => setCheckedPeers((current) => {
    const res = applyRangeSelect(visiblePeersRef.current, lastCheckedPeer.current, peer, shiftKey, current);
    lastCheckedPeer.current = res.anchor;
    return res.next;
  }), []);
  const canExport = !!data?.chats.length;
  const resultCount = !data ? (loading ? "正在读取会话…" : "尚无会话数据") : unknownInScope > 0
    ? `${visible.length ? `${visible.length} 个已确认` : "尚无已确认结果"} · ${unknownInScope} 个所有权待确认`
    : `${visible.length} 个会话`;
  const today = new Date().toDateString();
  const summary = [
    { label: "全部会话", value: counts.all },
    { label: "私聊", value: counts.private },
    { label: "群组", value: counts.group },
    { label: "频道", value: counts.channel },
  ];

  return (
    <>
      <div className="page-head online-head">
        <div>
          <h1>在线聊天</h1>
          <p>直接读取 Telegram 会话；归档后即可离线浏览、搜索与查看媒体</p>
        </div>
        <div className="actions">
          <span className={`online-conn ${ctx.boot?.hasSession ? "ok" : "warn"}`}>
            <i />
            {ctx.boot?.hasSession ? "Telegram 会话可用" : "尚未登录"}
          </span>
          <button className="btn ghost" disabled={loading} onClick={() => void load(true)}>
            <RefreshCw size={13} className={loading ? "spin" : ""} /> {loading ? "读取中…" : "刷新列表"}
          </button>
        </div>
      </div>

      <section className="online-summary" aria-label="在线会话概况">
        {summary.map((s) => (
          <div key={s.label} className="online-summary-cell">
            <span>{s.label}</span>
            <b>{loading && !data ? "—" : s.value}</b>
          </div>
        ))}
        <div className="online-summary-foot">
          {data?.fetchedAt ? (
            <><span>更新于 {fullWhen(Math.floor(data.fetchedAt / 1000))}</span>{data.source === "cache" && <em>缓存快照</em>}</>
          ) : <span>首次读取会获取完整会话列表</span>}
        </div>
      </section>

      {error && (
        <div className="online-banner" role="status">
          <AlertCircle size={15} />
          <span>{error}</span>
          <button className="btn sm ghost" onClick={() => void load()}>重试</button>
        </div>
      )}

      {!ctx.boot?.hasSession ? (
        <section className="panel online-empty">
          <UserRound size={30} />
          <h2>还没有可用的 Telegram 会话</h2>
          <p>在线聊天会复用账号页的本机会话，只读读取对话列表；不会修改 tdl 的登录状态。</p>
          <button className="btn primary" onClick={() => ctx.go("account")}>前往账号管理</button>
        </section>
      ) : (
        <section className="panel online-shell">
          <div className="online-toolbar">
            <label className="online-search">
              <Search size={14} />
              <input
                value={query}
                onChange={(e) => setQuery(e.target.value)}
                placeholder="搜索名称、@username 或 ID…"
                aria-label="搜索在线聊天"
              />
              {query && <button className="online-search-clear" onClick={() => setQuery("")} aria-label="清除搜索">×</button>}
            </label>
            <div className="tabs-pill online-tabs" role="group" aria-label="在线聊天筛选">
              {ONLINE_CHAT_FILTERS.map((f) => (
                <button
                  key={f.key}
                  className={!activeFolder && filter === f.key ? "on" : ""}
                  aria-pressed={!activeFolder && filter === f.key}
                  onClick={() => {
                    setFolderId(null);
                    setFilter(f.key);
                  }}
                >
                  {f.label}
                  <span className="online-tab-count">{data ? ownershipCountLabel(filterCounts[f.key], unknownCounts[f.key]) : "—"}</span>
                </button>
              ))}
            </div>
            <div className="online-sort">
              <Select
                ariaLabel="在线聊天排序"
                value={sort}
                onChange={setSort}
                options={[
                  { value: "recent", label: "最近活动" },
                  { value: "name", label: "按名称" },
                ]}
              />
            </div>
            <span className="online-result-count" role="status">
              {activeFolder ? `${activeFolder.title} · ${resultCount}` : resultCount}
            </span>

              <div className="online-folders" role="group" aria-label="所有权和 Telegram 分组筛选">
                <button className={`online-owned-filter ${onlyOwned ? "on" : ""}`} type="button" aria-pressed={onlyOwned}
                  data-tip={ownership.unknown.length ? "只显示当前账号拥有的群组和频道；部分聊天的所有权待确认" : "只显示当前账号拥有的群组和频道"}
                  onClick={() => setOnlyOwned((value) => !value)}>
                  <Crown size={13} aria-hidden="true" /><span>我拥有的</span>
                  <span className="online-tab-count">{data ? ownershipCountLabel(ownership.owned.length, ownership.unknown.length) : "—"}</span>
                </button>
                {folders.length > 0 && <>
                <span className="online-folders-label">我的分组</span>
                <div className="online-folders-scroll">
                  {folders.map((folder) => (
                    <button
                      key={folder.id}
                      className={`online-folder ${activeFolder?.id === folder.id ? "on" : ""}`}
                      aria-pressed={activeFolder?.id === folder.id}
                      onClick={() => {
                        setFilter("all");
                        setFolderId(activeFolder?.id === folder.id ? null : folder.id);
                      }}
                    >
                      {folder.emoticon && <span className="online-folder-emoji">{folder.emoticon}</span>}
                      <span>{folder.title}</span>
                      <span className="online-tab-count">{onlyOwned
                        ? ownershipCountLabel(folder.peers.filter((peer) => ownership.ownedPeers.has(peer)).length, folder.peers.filter((peer) => ownership.unknownPeers.has(peer)).length)
                        : folder.peers.length}</span>
                    </button>
                  ))}
                </div>
                </>}
              </div>
          </div>

          <div className="online-layout">
            <div className="online-list-column">
            <div className="online-selection-bar">
              <label><input ref={selectAllRef} type="checkbox" checked={allVisibleChecked} disabled={!visible.length} onChange={() => setCheckedPeers((current) => {
                const next = new Set(current);
                visible.forEach((chat) => { if (allVisibleChecked) next.delete(chat.peer); else next.add(chat.peer); });
                return next;
              })} /> 全选当前列表</label>
              <span>已选 {checkedPeers.size} 个</span>
              {checkedPeers.size > 0 && (
                <button type="button" className="online-clear-btn" onClick={() => setCheckedPeers(new Set())}>
                  清空选择
                </button>
              )}
              <button className="btn sm primary" disabled={selectedOnline.length === 0 || ctx.chatsStatus !== "ready"} data-tip={ctx.chatsStatus !== "ready" ? "等待本地聊天列表加载完成，以便安全匹配已有档案" : undefined} onClick={() => setBatchOpen(true)}><CloudDownload size={12} /> 批量归档</button>
            </div>
            <OnlineChatList
              chats={visible}
              selectedPeer={selectedPeer}
              loading={loading}
              hasData={!!data}
              checkedPeers={checkedPeers}
              duplicateNames={duplicateNames}
              emptyTitle={onlyOwned && unknownInScope ? "所有权信息尚未确认" : onlyOwned ? "没有匹配的自有聊天" : undefined}
              emptyHint={onlyOwned && unknownInScope ? (loading ? "正在刷新在线列表…" : "刷新列表后重试，未确认的聊天暂不显示。") : onlyOwned ? "调整筛选条件，或关闭“我拥有的”。" : undefined}
              today={today}
              planOwners={planOwners}
              onSelect={setSelectedPeer}
              onToggle={toggleChecked}
            />
            </div>

            <aside className="online-detail" aria-label="在线聊天详情">
              {!selected ? (
                <div className="online-detail-empty">
                  <MessageSquare size={28} />
                  <b>选择一个会话</b>
                  <span>右侧会显示身份、最后消息与本地归档状态。</span>
                </div>
              ) : (
                <>
                  <div className="online-detail-head">
                    <ChatAvatar name={selected.name} peer={selected.peer} avatar={selected.avatar} className="xl" />
                    <div>
                      <h2>{selected.name}</h2>
                      <p>
                        <span className={`online-type ${onlineChatTypeMeta(selected.type).tone}`}>{onlineChatTypeMeta(selected.type).label}</span>
                        <span className="online-detail-id">ID {selected.id}</span>
                      </p>
                      {selected.username && <p className="online-detail-username">@{selected.username}</p>}
                    </div>
                  </div>

                  <div className={`online-archive-state ${selected.archivedLocally ? "ok" : ""}`}>
                    {selected.archivedLocally ? (
                      <>
                        <span className="online-archive-icon"><CheckCircle2 size={16} /></span>
                        <div>
                          <b>已归档到本地</b>
                          <span>{selected.localMessages?.toLocaleString()} 条消息 · {selected.localMedia?.toLocaleString()} 个媒体</span>
                        </div>
                        <em>{selected.localUpdatedAt ? dateTime(selected.localUpdatedAt) : "可增量更新"}</em>
                      </>
                    ) : (
                      <>
                        <span className="online-archive-icon muted"><CloudDownload size={16} /></span>
                        <div>
                          <b>尚未归档</b>
                          <span>归档后可离线浏览消息与媒体</span>
                        </div>
                      </>
                    )}
                  </div>

                  <div className="online-last-card">
                    <div className="online-last-head">
                      <span>最后消息</span>
                      <em>{fullWhen(selected.lastDate)}</em>
                    </div>
                    <p>{selected.lastMessage || "这个会话还没有可显示的消息。"}</p>
                  </div>

                  <div className="online-detail-actions">
                    <button
                      className="btn primary"
                      disabled={!canExport}
                      onClick={() => {
                        if (!selected) return;
                        setPreviewTarget(onlineTargetFromChat(selected));
                      }}
                    >
                      <CloudDownload size={13} />
                      {selected.archivedLocally ? "更新归档" : "归档到当前库"}
                    </button>
                    {selected.archivedLocally ? (
                      <button
                        className="btn ghost"
                        onClick={() => {
                          if (selected.localSlug) {
                            ctx.setSelected(selected.localSlug);
                            ctx.go("chats");
                          }
                        }}
                      >
                        <FolderOpen size={13} /> 打开本地归档
                      </button>
                    ) : selected.username ? (
                      <button
                        className="btn ghost"
                        onClick={() => navigator.clipboard?.writeText(`@${selected.username}`).then(() => ctx.toast("用户名已复制")).catch(() => ctx.toast("复制失败", true))}
                      >
                        <Hash size={13} /> 复制用户名
                      </button>
                    ) : null}
                  </div>
                  <p className="online-detail-note">
                    首次归档会读取完整历史并复用下载内核补齐媒体；再次归档按消息 ID 合并。在线列表不会标记已读或改动账号。
                  </p>
                </>
              )}
            </aside>
          </div>
        </section>
      )}

      {previewTarget && (
        <OnlineUpdateDialog libraryKey={ctx.boot?.libraryKey}
          target={previewTarget}
          onClose={() => setPreviewTarget(null)}
          onStarted={(taskId) => ctx.openTask(taskId)}
          toast={ctx.toast}
        />
      )}
      {batchOpen && <AllOnlineUpdateDialog libraryKey={ctx.boot?.libraryKey} chats={ctx.chats} selectedOnline={selectedOnline} availableOnline={chats} onClose={() => setBatchOpen(false)} onStarted={(taskId) => { setBatchOpen(false); setCheckedPeers(new Set()); if (taskId) ctx.openTask(taskId); }} toast={ctx.toast} />}
    </>
  );
}
