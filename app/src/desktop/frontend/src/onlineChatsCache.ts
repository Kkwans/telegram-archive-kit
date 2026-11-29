import { call } from "./rpc";
import type { OnlineChats } from "./types";

const snapshots = new Map<string, OnlineChats>();
const requests = new Map<string, Promise<OnlineChats>>();

export function rememberOnlineChats(snapshot: OnlineChats | null): OnlineChats | null {
  if (!snapshot?.accountKey) return snapshot;
  snapshots.set(snapshot.accountKey, snapshot);
  return snapshot;
}

export function reuseOnlineChats(cached: OnlineChats | null): OnlineChats | null {
  if (!cached?.accountKey) return null;
  const current = snapshots.get(cached.accountKey);
  if (!current) return rememberOnlineChats(cached);
  if (cached.fetchedAt > current.fetchedAt) return rememberOnlineChats(cached);
  const local = new Map(cached.chats.map((chat) => [chat.peer, chat]));
  const merged: OnlineChats = {
    ...current,
    chats: current.chats.map((chat) => {
      const fresh = local.get(chat.peer);
      if (!fresh) return chat;
      return {
        ...chat,
        localSlug: fresh.localSlug,
        localMessages: fresh.localMessages,
        localMedia: fresh.localMedia,
        localUpdatedAt: fresh.localUpdatedAt,
        archivedLocally: fresh.archivedLocally,
      };
    }),
  };
  return rememberOnlineChats(merged);
}

export function refreshOnlineChats(accountKey: string): Promise<OnlineChats> {
  const active = requests.get(accountKey);
  if (active) return active;
  const request = call<OnlineChats>("onlineChats", { timeout: 35 })
    .then((snapshot) => rememberOnlineChats({ ...snapshot, accountKey: snapshot.accountKey || accountKey })!)
    .finally(() => requests.delete(accountKey));
  requests.set(accountKey, request);
  return request;
}
