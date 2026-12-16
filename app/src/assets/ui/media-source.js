(() => {
  'use strict';

  const segment = s => typeof s === 'string' && s && s !== '.' && s !== '..' && !/[\\/\x00-\x1f\x7f]/.test(s);
  function root(chat) {
    if (!segment(chat?.slug)) return '';
    try { return 'chats/' + encodeURIComponent(chat.slug) + '/' } catch { return '' }
  }

  // Archive paths are raw file names. A published path is already an opaque
  // _media/… handle. Referenced official exports are only available offline.
  function url(chat, path) {
    const base = root(chat);
    if (!base || typeof path !== 'string' || !path || /[\\\x00-\x1f\x7f]/.test(path)) return '';
    try {
      if (location.protocol === 'file:' && /^file:\/\//i.test(path)) return new URL(path).href;
      if (/^[a-z][a-z0-9+.-]*:/i.test(path)) return '';
      const parts = path.split('/');
      return parts.every(segment) ? base + parts.map(encodeURIComponent).join('/') : '';
    } catch { return '' }
  }

  // All generated scripts assign fixed globals synchronously. Capture only
  // writes by our own script elements, even when several chats load at once.
  const captures = new WeakMap();
  for (const key of ['__TAK_MEDIA__', '__TAK_SEARCH__', '__TAK_CHAT_DATA__', '__TAK_ARCHIVE__', 'ARCHIVE']) {
    let other = window[key];
    Object.defineProperty(window, key, {
      configurable: true,
      get() { return other },
      set(value) {
        const payload = captures.get(document.currentScript);
        if (payload) payload[key] = value;
        else other = value;
      }
    });
  }
  function script(base, file) {
    return new Promise((resolve, reject) => {
      const node = document.createElement('script'), payload = Object.create(null);
      captures.set(node, payload);
      function finish(ok) {
        clearTimeout(timer);
        node.onload = node.onerror = null;
        node.remove();
        if (ok) resolve(payload);
        else reject(new Error('无法读取 ' + file + '.js'));
      }
      const timer = setTimeout(() => finish(false), 45000);
      node.src = base + 'data/' + file + '.js';
      node.onload = () => finish(true);
      node.onerror = () => finish(false);
      document.head.append(node);
    });
  }

  const text = value => typeof value === 'string' ? value : '';
  const number = value => Number.isFinite(+value) && +value > 0 ? +value : 0;
  const albumID = m => String(m.grouped_id || '') === '0' ? '' : String(m.grouped_id || '');
  function archiveRows(messages) {
    // Mirror MediaIndexScript for archives predating the separate media index.
    const captions = new Map(), rows = [];
    for (const m of messages) {
      if (!m || m.type === 'service' || !m.grouped_id || !text(m.text).trim()) continue;
      const album = albumID(m);
      if (album) captions.set(album, captions.has(album) ? null : m);
    }
    for (const m of messages) {
      if (m?.type === 'service' || !Array.isArray(m?.media)) continue;
      const album = albumID(m), source = captions.get(album);
      const ts = number(m.ts || m.date_unixtime);
      let caption = text(m.text);
      if (!caption.trim()) {
        const srcTS = number(source?.ts || source?.date_unixtime);
        caption = source && text(source.from) === text(m.from) && source.from_id === m.from_id &&
          (!ts || !srcTS || Math.abs(ts - srcTS) <= 600) ? source.text : '';
      }
      for (const item of m.media) {
        if (!item?.path) continue;
        rows.push({...item, id:m.id, page:m.page || m.page_number, ts, caption, album, author:m.from});
      }
    }
    return rows;
  }

  async function read(chat, base) {
    // Only the local shell can read a complete archive, including when served
    // by a static HTTP server. Published sites expose scoped indices instead.
    const local = window.__TAK_LOCAL_LIBRARY__ === true || location.protocol === 'file:';
    let items;
    try {
      items = (await script(base, 'media-index')).__TAK_MEDIA__;
    } catch (err) {
      if (!local) throw err;
    }
    if (!Array.isArray(items) && local) {
      const data = await script(base, 'archive-data');
      const archive = data.__TAK_CHAT_DATA__ || data.__TAK_ARCHIVE__ || data.ARCHIVE;
      if (Array.isArray(archive?.messages)) items = archiveRows(archive.messages);
    }
    if (!Array.isArray(items)) throw new Error('媒体索引格式无效');

    // Older media indices omit captions. Only retain search hits for the
    // requested message IDs and never join by filename, position or timestamp.
    const details = new Map();
    for (const item of items) {
      if (item?.id != null && (item.caption == null || (!item.page && chat.pages !== 1))) {
        details.set(String(item.id), null);
      }
    }
    if (details.size) {
      const search = await script(base, 'search-index').catch(() => null);
      if (Array.isArray(search?.__TAK_SEARCH__)) {
        for (const hit of search.__TAK_SEARCH__) {
          const id = String(hit?.ID ?? '');
          if (id && details.has(id)) details.set(id, hit);
        }
      }
    }
    const rows = [];
    for (const item of items) {
      if (!url(chat, item?.path)) continue;
      const id = String(item.id ?? ''), hit = details.get(id);
      const kind = text(item.kind).toLowerCase();
      rows.push({
        id, path:item.path, kind:['image','video','audio'].includes(kind) ? kind : 'file',
        name:text(item.name) || item.path.split('/').pop(), thumb:text(item.thumb),
        ts:number(item.ts), size:number(item.size), dur:number(item.dur ?? item.duration),
        page:Math.max(1, Math.trunc(number(item.page) || number(hit?.Page))),
        caption:text(item.caption ?? hit?.Text), album:String(item.album || ''), author:text(item.author ?? hit?.From)
      });
    }
    if (items.length && !rows.length) throw new Error('媒体路径无效');
    return rows;
  }

  const cache = new Map(), pending = new Map();
  const maxRows = 50000, maxChats = 8;
  let retained = 0;
  function forget(base) {
    retained -= cache.get(base)?.length || 0;
    cache.delete(base);
  }
  function invalidate(chat) {
    const base = root(chat);
    forget(base);
    pending.delete(base);
  }
  function load(chat) {
    const base = root(chat);
    if (!base) return Promise.reject(new Error('聊天路径无效'));
    if (cache.has(base)) {
      const rows = cache.get(base);
      cache.delete(base);
      cache.set(base, rows);
      return Promise.resolve(rows);
    }
    if (pending.has(base)) return pending.get(base);
    const task = read(chat, base).then(rows => {
      // A request invalidated while in flight must never replace its retry.
      if (pending.get(base) === task && rows.length <= maxRows) {
        cache.set(base, rows);
        retained += rows.length;
        while (cache.size > maxChats || retained > maxRows) forget(cache.keys().next().value);
      }
      return rows;
    }).finally(() => {
      if (pending.get(base) === task) pending.delete(base);
    });
    pending.set(base, task);
    return task;
  }

  window.TAKMediaSource = {load, url, invalidate};
})();
