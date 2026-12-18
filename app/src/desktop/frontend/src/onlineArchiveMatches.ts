import type { ChatRow, OnlineChat } from "./types";

// Keep this aligned with CompatibleChatTypes and onlineMatchesLocalType in Go.
export function chatFamily(type?: string) {
  const kind = type?.trim().toLowerCase() ?? "";
  if (["private", "personal_chat", "private_chat", "bot", "bot_chat", "user"].includes(kind)) return "user";
  if (kind === "chat" || kind.includes("group")) return "group";
  if (kind.includes("channel")) return "channel";
  return "";
}

function compatible(peer: OnlineChat, chat: ChatRow) {
  const local = chatFamily(chat.type);
  if (!local) return true;
  if (!peer.type && peer.peer.startsWith("channel:")) return local !== "user";
  const remote = chatFamily(peer.type || peer.peer.split(":")[0]);
  return !remote || remote === local;
}

const title = (name: string) => name.trim().toLowerCase().replace(/[^\p{L}\p{Nd}]+/gu, "");

// Always resolve against the current library, never a slug saved in an online snapshot.
export function onlineArchiveMatches(chats: ChatRow[], peers: OnlineChat[]) {
  const ids = new Map<string, ChatRow[]>();
  const legacy = new Map<string, ChatRow[]>();
  const names = new Map<string, number>();
  for (const chat of chats) {
    const id = chat.id?.trim();
    const index = id ? ids : legacy;
    const key = id || title(chat.name);
    if (key) index.set(key, [...(index.get(key) ?? []), chat]);
  }
  for (const peer of peers) {
    const name = title(peer.name);
    names.set(name, (names.get(name) ?? 0) + 1);
  }
  const byPeer = new Map<string, ChatRow>();
  const bySlug = new Map<string, OnlineChat>();
  const ambiguous = new Set<string>();
  for (const peer of peers) {
    const exact = ids.get(String(peer.id));
    const name = title(peer.name);
    const candidates = exact ?? legacy.get(name);
    if (!candidates) continue;
    const matches = candidates.filter(chat => compatible(peer, chat));
    if (!matches.length) continue;
    if (matches.length !== 1 || (!exact && (candidates.length !== 1 || names.get(name) !== 1))) {
      ambiguous.add(peer.peer);
      continue;
    }
    const local = matches[0];
    const other = bySlug.get(local.slug);
    if (other) {
      ambiguous.add(other.peer);
      ambiguous.add(peer.peer);
      byPeer.delete(other.peer);
      continue;
    }
    byPeer.set(peer.peer, local);
    bySlug.set(local.slug, peer);
  }
  for (const [slug, peer] of bySlug) {
    if (ambiguous.has(peer.peer)) bySlug.delete(slug);
  }
  return { byPeer, bySlug, ambiguous };
}
