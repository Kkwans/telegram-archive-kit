import { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Loader2, MessagesSquare, RefreshCw } from "lucide-react";
import { chatFamily } from "./onlineArchiveMatches";
import type { ChatRow } from "./types";

interface Target {
  libraryKey?: string;
  slug?: string;
  chatId?: string;
  chatType?: string;
  peer?: string;
}
export type TaskChatSnapshot = { libraryKey: string; chats: ChatRow[] };
type Directory = ReturnType<typeof indexChats>;

function indexChats({ libraryKey, chats }: TaskChatSnapshot) {
  const bySlug = new Map(chats.map(c => [c.slug, c]));
  const byID = new Map<string, ChatRow[]>();
  for (const chat of chats) {
    const id = chat.id?.trim();
    if (id) byID.set(id, [...(byID.get(id) ?? []), chat]);
  }
  return { libraryKey, bySlug, byID };
}

// A task's slug is a location at the time of the download. After a rename,
// a unique Telegram identity is the only safe way to find the new location.
function resolve(index: Directory, target: Target): ChatRow | undefined {
  if (!index.libraryKey || (target.libraryKey && target.libraryKey !== index.libraryKey)) return;
  const peer = target.peer?.match(/^(chat|user|channel):(\d+)$/);
  const id = target.chatId?.trim() || peer?.[2];
  if (peer && id !== peer[2]) return;
  const kind = chatFamily(target.chatType);
  const compatible = (row: ChatRow) => {
    const local = chatFamily(row.type);
    if (kind && local && kind !== local) return false;
    if (!peer || !local) return true;
    // Telegram channel peers can represent supergroups as well as broadcasts.
    return peer[1] === "channel" ? local !== "user" : local === chatFamily(peer[1]);
  };
  const direct = target.slug && index.bySlug.get(target.slug);
  if (direct && compatible(direct) && (!id || direct.id?.trim() === id)) return direct;
  if (!id) return;
  const candidates = index.byID.get(id)?.filter(compatible);
  return candidates?.length === 1 ? candidates[0] : undefined;
}

interface DirectoryContext {
  index: Directory;
  check: () => Promise<Directory | null>;
  open: (slug: string) => void;
  toast: (message: string, error?: boolean) => void;
  selection: { current: number };
}
export const TaskChatContext = createContext<DirectoryContext | null>(null);

export function TaskChatProvider({ libraryKey, chats, reload, open, toast, children }: TaskChatSnapshot & {
  reload: () => Promise<TaskChatSnapshot | null>;
  open: DirectoryContext["open"];
  toast: DirectoryContext["toast"];
  children: ReactNode;
}) {
  const index = useMemo(() => indexChats({ libraryKey, chats }), [libraryKey, chats]);
  const selection = useRef(0);
  const flight = useRef<{ key: string; promise: Promise<Directory | null> } | null>(null);
  const check = useCallback(() => {
    if (flight.current?.key === libraryKey) return flight.current.promise;
    // Batch and plan views may contain hundreds of rows. Share one read.
    const promise = reload().then(result => result?.libraryKey === libraryKey ? indexChats(result) : null)
      .catch(() => null).finally(() => {
        if (flight.current?.promise === promise) flight.current = null;
      });
    flight.current = { key: libraryKey, promise };
    return promise;
  }, [libraryKey, reload]);
  return <TaskChatContext.Provider value={{ index, check, open, toast, selection }}>{children}</TaskChatContext.Provider>;
}

export function useTaskChatSlug(target: Target) {
  const ctx = useContext(TaskChatContext);
  return ctx ? resolve(ctx.index, target)?.slug : target.slug;
}

export function TaskChatButton({ name, compact, beforeOpen, ...target }: Target & {
  name?: string;
  compact?: boolean;
  beforeOpen?: () => void;
}) {
  const ctx = useContext(TaskChatContext);
  const row = ctx && resolve(ctx.index, target);
  const allowed = !!ctx?.index.libraryKey && (!target.libraryKey || ctx.index.libraryKey === target.libraryKey);
  const key = JSON.stringify([ctx?.index.libraryKey, target.libraryKey, target.slug, target.chatId, target.chatType, target.peer]);
  const mounted = useRef("");
  const [state, setState] = useState<{ key: string; result: "missing" | "failed" | "opening" }>();
  const phase = state?.key === key ? state.result : undefined;
  const check = ctx?.check;
  // Only stale, previously bound targets trigger a refresh. A plan can
  // include chats that have never been archived and have no local slug.
  const needsCheck = allowed && !row && !!target.slug && !target.slug.startsWith("online:");
  useEffect(() => {
    mounted.current = key;
    let cancelled = false;
    if (needsCheck && check) {
      void check().then(fresh => {
        if (!cancelled && (!fresh || !resolve(fresh, target))) {
          setState({ key, result: fresh ? "missing" : "failed" });
        }
      });
    }
    return () => { cancelled = true; mounted.current = ""; };
  }, [key, needsCheck, check]);

  if (!ctx || !allowed || (!row && (!needsCheck || phase === "missing"))) return null;
  const label = name ? `查看「${name}」的聊天详情` : "查看聊天详情";
  const retry = !row && phase === "failed";
  const hint = row ? label : retry ? "档案库暂不可读，点击重新查找聊天" : "正在核对本地档案，点击后将自动打开";
  const activate = async () => {
    const ticket = ++ctx.selection.current;
    let match = row;
    if (!match) {
      setState({ key, result: "opening" });
      const fresh = await ctx.check();
      if (mounted.current !== key) return;
      match = fresh && resolve(fresh, target);
      if (!match) {
        setState({ key, result: fresh ? "missing" : "failed" });
        if (ticket === ctx.selection.current) ctx.toast(fresh ? "当前库没有可唯一匹配的聊天档案，请在档案管理中核对。" : "暂时无法读取档案库，请检查连接后重试。", true);
        return;
      }
      setState(undefined);
    }
    if (ticket !== ctx.selection.current) return;
    beforeOpen?.();
    ctx.open(match.slug);
  };
  return (
    <button type="button" className={compact ? "icon-btn task-chat-link" : "btn ghost"}
      aria-label={hint} data-tip={hint} disabled={!row && phase === "opening"}
      onClick={event => { event.stopPropagation(); void activate(); }}>
      {row ? <MessagesSquare size={compact ? 14 : 13} /> : retry ? <RefreshCw size={14} /> : <Loader2 className="spin" size={14} />}
      {!compact && (row ? "聊天详情" : retry ? "重新查找聊天" : "查找聊天中…")}
    </button>
  );
}
