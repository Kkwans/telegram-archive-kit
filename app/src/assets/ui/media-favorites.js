// Shared by 拾光 and 映序. Keep the original gallery keys, including the
// unescaped workspace path. Published URLs and encoded filenames can change.
(() => {
  'use strict';
  const root = new URL('.', location.href).pathname;
  const prefix = 'tak-gallery-favorites-';
  const chats = new Map(), listeners = new Set();
  const itemKey = row => JSON.stringify([String(row.id ?? ''), row.path]);
  let persisted = true, last;

  function setItem(items, id, selected) {
    if (selected) items.add(id);
    else items.delete(id);
  }
  function refresh(entry) {
    try {
      const saved = JSON.parse(localStorage.getItem(entry.key) ?? '[]');
      if (!Array.isArray(saved)) return false;
      const items = new Set(saved.filter(id => typeof id === 'string'));
      // Retry session-only edits over the latest state from other tabs.
      for (const [id, selected] of entry.pending) setItem(items, id, selected);
      entry.items = items;
      return true;
    } catch { return false }
  }
  function get(chat) {
    if (!chat?.slug) return null;
    const {slug} = chat, id = chat.id || '';
    if (last?.slug === slug && last.id === id) return last;
    const key = prefix + JSON.stringify([root, slug, id]);
    if (!chats.has(key)) {
      const entry = {key, slug, id, items:new Set(), pending:new Map()};
      refresh(entry);
      chats.set(key, entry);
    }
    last = chats.get(key);
    return last;
  }
  function notify(slug) {
    for (const fn of listeners) fn(slug);
  }
  function update(chat, rows, selected) {
    const entry = get(chat);
    if (!entry) return false;
    const readable = refresh(entry);
    const toggle = selected === undefined;
    for (const row of rows) {
      if (!row?.path) continue;
      const id = itemKey(row);
      if (toggle) selected = !entry.items.has(id);
      setItem(entry.items, id, selected);
      entry.pending.set(id, selected);
    }
    persisted = false;
    if (readable) {
      try {
        localStorage.setItem(entry.key, JSON.stringify([...entry.items]));
        entry.pending.clear();
        persisted = true;
      } catch {}
    }
    notify(chat.slug);
    return toggle ? selected : persisted;
  }
  function refreshAll() {
    for (const entry of chats.values()) refresh(entry);
    notify('');
  }
  window.addEventListener('storage', ({key}) => {
    if (key === null) return refreshAll();
    if (!key.startsWith(prefix)) return;
    let path, slug;
    try { [path, slug] = JSON.parse(key.slice(prefix.length)) } catch { return }
    if (path !== root || !slug) return;
    const entry = chats.get(key);
    if (entry) refresh(entry);
    notify(slug);
  });
  window.addEventListener('pageshow', e => { if (e.persisted) refreshAll() });
  window.TAKFavorites = {
    has(chat, row) { return Boolean(row?.path && get(chat)?.items.has(itemKey(row))) },
    toggle(chat, row) { return row?.path ? update(chat, [row]) : false },
    setMany(chat, rows, selected) { return update(chat, rows, Boolean(selected)) },
    count(chat) { return get(chat)?.items.size ?? 0 },
    subscribe(fn) {
      listeners.add(fn);
      return () => listeners.delete(fn);
    },
    persisted() { return persisted }
  };
})();
