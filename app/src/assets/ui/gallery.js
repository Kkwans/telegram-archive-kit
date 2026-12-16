(() => {
  'use strict';
  const $ = selector => document.querySelector(selector);
  const icon = (name, size = 18) => window.takIcon?.(name, size) || '';
  const esc = value => String(value ?? '').replace(/[&<>"']/g, c => ({
    '&':'&amp;', '<':'&lt;', '>':'&gt;', '"':'&quot;', "'":'&#39;'
  }[c]));
  const label = (node, text) => {
    node.title = text;
    node.setAttribute('aria-label', text);
  };
  const read = key => {
    try { return localStorage.getItem('tak-gallery-' + key) } catch { return null }
  };
  function write(key, value) {
    try { localStorage.setItem('tak-gallery-' + key, value); return true } catch { return false }
  }
  const formatter = new Intl.NumberFormat('zh-CN');
  const fmt = n => formatter.format(Number(n) || 0);
  const byName = new Intl.Collator('zh-CN', { numeric: true, sensitivity: 'base' });
  const date = new Intl.DateTimeFormat('zh-CN', {dateStyle: 'medium', timeStyle: 'short'});
  const day = new Intl.DateTimeFormat('zh-CN', {dateStyle:'medium'});
  function moment(ts) {
    const d = new Date(ts * 1000);
    return ts && !isNaN(d) ? date.format(d) : '';
  }
  function pagePeriod(items) {
    if (sort.value !== 'newest' && sort.value !== 'oldest') return '';
    const dates = items.map(m => m.ts).filter(ts => ts > 0 && ts < 8.64e12);
    if (!dates.length) return '';
    const first = day.format(Math.min(...dates) * 1000);
    const last = day.format(Math.max(...dates) * 1000);
    return first === last ? first : first + ' – ' + last;
  }
  function duration(seconds) {
    const s = Math.round(seconds);
    if (!s) return '';
    const pad = v => String(v).padStart(2, '0');
    return (s >= 3600 ? Math.floor(s / 3600) + ':' : '') + pad(Math.floor(s / 60) % 60) + ':' + pad(s % 60);
  }
  function bytes(size) {
    if (!size) return '';
    let i = 0;
    while (size >= 1024 && i < 4) { size /= 1024; i++ }
    return Number(size.toFixed(1)) + ' ' + ['B','KB','MB','GB','TB'][i];
  }

  const lib = window.__TAK_LIBRARY__;
  const themes = new Set(Array.isArray(window.__TAK_THEMES__) ? window.__TAK_THEMES__ : ['gallery']);
  const routes = { classic:'index.html', reader:'reader.html', gallery:'gallery.html' };
  const types = { all:'全部', image:'图片', video:'视频', audio:'音频', file:'文件' };
  const pageSize = 120;
  const isNarrow = matchMedia('(max-width: 900px)');
  const sidebar = $('#sidebar'), main = $('main'), viewport = $('#viewport'), tiles = $('#tiles');
  const query = $('#query'), chatQuery = $('#chat-query'), sort = $('#sort'), size = $('#size');
  const audio = $('audio'), pager = $('#pager'), pageInput = $('#page');
  const display = chat => chat.display_name || chat.name || chat.slug;
  const validSegment = part => typeof part === 'string' && part && !/[\\/\0]/.test(part) && part !== '.' && part !== '..';
  const chats = Array.isArray(lib?.chats) ? lib.chats.filter(c => validSegment(c?.slug)) : [];
  const groups = new Map((Array.isArray(lib?.groups) ? lib.groups : []).filter(g => g?.id).map(g => [g.id, g.name]));
  const nameCounts = new Map();
  for (const c of chats) nameCounts.set(display(c), (nameCounts.get(display(c)) || 0) + 1);
  const identity = c => nameCounts.get(display(c)) > 1 ? (c.id ? 'ID ' + c.id : c.slug) : '';
  const state = {
    chat: null, request: 0, raw: [], view: [], page: 1, filter:'all', starred:false,
    favorites: new Set(), savedCount:0, playing: null, ready:false, searchTimer:0,
    collapsed: read('sidebar') === 'closed', drawer:false, folded:new Set(),
  };
  const root = new URL('.', location.href).pathname;
  const favoriteKey = () => 'favorites-' + JSON.stringify([root, state.chat.slug, state.chat.id || '']);
  const favoriteID = m => JSON.stringify([m.id, m.path]);
  const starred = m => state.favorites.has(favoriteID(m));
  const unsaved = new Map();
  let toastTimer;
  function notify(message) {
    const toast = $('#toast');
    clearTimeout(toastTimer);
    $('#toast span').textContent = message;
    toast.hidden = false;
    toastTimer = setTimeout(() => { toast.hidden = true }, 2600);
  }

  // Workspace paths are raw slash-separated names. Only an offline archive can
  // reference a Telegram Desktop export outside its workspace via file://.
  function mediaPath(path) {
    if (typeof path !== 'string' || !path) return '';
    if (/^file:\/\//i.test(path) && location.protocol === 'file:') {
      try { return new URL(path).href } catch { return '' }
    }
    const parts = path.split('/');
    if (!parts.every(validSegment)) return '';
    return 'chats/' + encodeURIComponent(state.chat.slug) + '/' + parts.map(encodeURIComponent).join('/');
  }
  function chatHash(chat) {
    return chat ? '#chat=' + encodeURIComponent(chat.slug) : '';
  }
  function original(page, id) {
    const chat = state.chat;
    if (themes.has('reader')) {
      return 'reader.html' + chatHash(chat) + '&page=' + page + '&msg=' + encodeURIComponent(id);
    }
    return 'chats/' + encodeURIComponent(chat.slug) + '/messages' + (page > 1 ? page : '') + '.html#message' + encodeURIComponent(id);
  }

  function sidebarLayout() {
    const open = isNarrow.matches ? state.drawer : !state.collapsed;
    $('#gallery').classList.toggle('sidebar-open', open);
    sidebar.inert = !open;
    $('#shade').hidden = !state.drawer;
    main.inert = state.drawer;
    label($('#toggle'), open ? '收起聊天列表' : '展开聊天列表');
    $('#toggle').setAttribute('aria-expanded', String(open));
  }
  function showDrawer(open) {
    state.drawer = open && isNarrow.matches;
    sidebarLayout();
    if (state.drawer) (matchMedia('(pointer: coarse)').matches ? $('#dismiss') : chatQuery).focus();
    else $('#toggle').focus({preventScroll:true});
  }
  function renderChats() {
    const q = chatQuery.value.trim().toLowerCase();
    const sections = new Map([...groups.keys(), ''].map(id => [id, []]));
    chats.forEach((c, i) => {
      const group = groups.has(c.group_id) ? c.group_id : '';
      const title = display(c);
      const info = [title, c.name, c.slug, c.id, groups.get(group)].filter(Boolean);
      if (q && !info.join(' ').toLowerCase().includes(q)) return;
      const count = fmt(c.media_files) + ' 项';
      const detail = identity(c) || (c.display_name && c.name !== title ? c.name : '');
      const avatar = Array.from(String(title).trim())[0] || 'T';
      sections.get(group).push(`<button class="chat" data-chat="${i}" aria-current="${c === state.chat}"
        title="${esc([...new Set(info)].join(' · '))}">
        <span class="avatar" aria-hidden="true">${esc(avatar)}</span>
        <span class="chat-copy"><b dir="auto">${esc(title)}</b><small dir="auto">${esc(detail || count)}</small></span>
        ${detail ? `<small>${count}</small>` : ''}
      </button>`);
    });
    let html = '';
    for (const [id, rows] of sections) {
      if (!rows.length) continue;
      const title = groups.size ? groups.get(id) || '未分组' : '全部聊天';
      html += `<details data-group="${esc(id)}" ${q || !state.folded.has(id) ? 'open' : ''}>
        <summary>${icon('ChevronDown',14)}<span dir="auto">${esc(title)}</span><small>${fmt(rows.length)}</small></summary>
        ${rows.join('')}</details>`;
    }
    $('#chats').innerHTML = html || `<p>${chats.length ? '没有匹配的聊天' : '暂无聊天'}</p>`;
  }

  // Each data script assigns a fixed global. Associate its synchronous write
  // with the executing element so overlapping requests cannot exchange payloads.
  const scripts = new WeakMap();
  for (const key of ['__TAK_MEDIA__','__TAK_CHAT_DATA__','__TAK_ARCHIVE__','ARCHIVE','__TAK_SEARCH__']) {
    Object.defineProperty(window, key, {
      configurable:true,
      set(value) {
        const entry = scripts.get(document.currentScript);
        if (entry) entry[key] = value;
      }
    });
  }
  function loadData(slug, file) {
    return new Promise(resolve => {
      const node = document.createElement('script'), data = Object.create(null);
      scripts.set(node, data);
      const timer = setTimeout(() => finish(false), 45000);
      function finish(ok) {
        clearTimeout(timer);
        scripts.delete(node);
        node.onload = node.onerror = null;
        node.remove();
        resolve(ok ? data : {});
      }
      node.src = 'chats/' + encodeURIComponent(slug) + '/data/' + file + '.js';
      node.onload = () => finish(true);
      node.onerror = () => finish(false);
      document.head.append(node);
    });
  }
  async function loadMedia(chat, request) {
    const current = await loadData(chat.slug, 'media-index');
    if (request !== state.request) return;
    if (Array.isArray(current.__TAK_MEDIA__)) return current.__TAK_MEDIA__;
    const legacy = await loadData(chat.slug, 'archive-data');
    if (request !== state.request) return;
    const archive = legacy.__TAK_CHAT_DATA__ || legacy.__TAK_ARCHIVE__ || legacy.ARCHIVE;
    if (!Array.isArray(archive?.messages)) return;
    const pages = new Map();
    if (chat.pages !== 1 && archive.messages.some(m => m?.media?.length && !m.page && !m.page_number)) {
      const search = await loadData(chat.slug, 'search-index');
      if (request !== state.request) return;
      if (Array.isArray(search.__TAK_SEARCH__)) {
        for (const m of search.__TAK_SEARCH__) if (m?.Page) pages.set(String(m.ID), m.Page);
      }
    }
    const rows = [];
    for (const m of archive.messages) {
      if (m?.type === 'service' || !Array.isArray(m?.media)) continue;
      const page = m.page || m.page_number || pages.get(String(m.id));
      for (const item of m.media) rows.push({...item, id:m.id, page, ts:m.ts || m.date_unixtime});
    }
    return rows;
  }
  function normalize(row) {
    if (!mediaPath(row?.path)) return null;
    const kind = String(row.kind || '').toLowerCase();
    const id = String(row.id ?? '');
    const name = String(row.name || row.path.split('/').pop());
    return {
      id, name, kind: ['image','video','audio'].includes(kind) ? kind : 'file',
      path: row.path, thumb: row.thumb, search:name.toLowerCase() + ' ' + id.toLowerCase(),
      ts: Number(row.ts) || 0, page: Math.max(1, Math.trunc(Number(row.page)) || 1),
      size: Math.max(0, Number(row.size) || 0), dur: Math.max(0, Number(row.dur || row.duration) || 0)
    };
  }

  function notice(symbol, title, hint, action = '', text = '') {
    tiles.replaceChildren();
    pager.hidden = true;
    viewport.scrollTop = 0;
    $('#notice').innerHTML = `${icon(symbol,32)}<strong>${esc(title)}</strong><span>${esc(hint)}</span>
      ${action ? `<button data-action="${action}">${action === 'reset' ? '' : icon('RefreshCw',16)}${esc(text)}</button>` : ''}`;
  }
  async function selectChat(chat) {
    if (!chat) return;
    window.TAKLightbox?.close();
    clearTimeout(state.searchTimer);
    closePlayer();
    const request = ++state.request;
    Object.assign(state, {chat, raw:[], view:[], filter:'all', starred:false, ready:false, page:1});
    query.value = '';
    $('#heading').textContent = display(chat);
    $('#heading').title = [display(chat), chat.id, chat.slug].filter(Boolean).join(' · ');
    $('#identity').textContent = identity(chat);
    $('#identity').hidden = !identity(chat);
    document.title = display(chat) + ' · 拾光';
    try { history.replaceState(null, '', chatHash(chat)) } catch { location.hash = chatHash(chat) }
    write('last-' + root, chat.slug);
    const key = favoriteKey();
    try { state.favorites = unsaved.get(key) || new Set(JSON.parse(read(key)) || []) } catch { state.favorites = new Set() }
    for (const button of document.querySelectorAll('[data-chat]')) {
      button.setAttribute('aria-current', String(chats[button.dataset.chat] === chat));
    }
    $('#notice').textContent = '正在读取媒体…';
    tiles.innerHTML = '<div class="skeleton"></div>'.repeat(18);
    pager.hidden = true;
    viewport.scrollTop = 0;
    query.disabled = true;
    showCounts();
    try {
      const rows = await loadMedia(chat, request);
      if (request !== state.request) return;
      if (!rows) throw Error('Index unavailable');
      state.raw = rows.map(normalize).filter(Boolean);
      if (rows.length && !state.raw.length) throw Error('Invalid index');
      state.ready = true;
      query.disabled = false;
      sortMedia();
    } catch {
      if (request !== state.request) return;
      state.ready = false;
      notice('CircleAlert', '无法读取媒体', '请检查档案库连接，或在 Telegram Archive Kit 中刷新这个聊天的网页。', 'retry', '重新加载');
    }
  }

  function sortMedia() {
    $('#sort-label').textContent = sort.selectedOptions[0].textContent;
    if (!state.ready) return;
    const mode = sort.value, dir = mode.endsWith('asc') ? 1 : -1;
    const newest = (a,b) => b.ts - a.ts || (Number(b.id) || 0) - (Number(a.id) || 0);
    state.raw.sort((a,b) => {
      if (mode === 'oldest') return newest(b,a);
      let diff = 0;
      if (mode.startsWith('size')) diff = a.size - b.size;
      if (mode.startsWith('name')) diff = byName.compare(a.name, b.name);
      if (mode.startsWith('duration')) {
        if (Boolean(a.dur) !== Boolean(b.dur)) return a.dur ? -1 : 1;
        diff = a.dur - b.dur;
      }
      return diff * dir || newest(a,b);
    });
    filterMedia();
  }
  function showCounts(counts = {}) {
    for (const button of document.querySelectorAll('#kinds button')) {
      const kind = button.dataset.kind;
      button.disabled = !state.ready;
      button.setAttribute('aria-pressed', String(kind === 'saved' ? state.starred : state.filter === kind));
      button.querySelector('small').textContent = state.ready ? fmt(counts[kind]) : '';
      button.title = kind === 'saved' ? (state.starred ? '显示所有项目' : '仅显示这个聊天的本地收藏') :
        types[kind] + (state.ready ? ' · ' + fmt(counts[kind]) + ' 项' : '');
    }
  }
  function filterMedia(keepPage = false) {
    clearTimeout(state.searchTimer);
    if (!state.ready) return;
    const q = query.value.trim().toLowerCase();
    const counts = {all:0, image:0, video:0, audio:0, file:0, saved:0};
    state.view = state.raw.filter(m => {
      if (q && !m.search.includes(q) && q !== '#' + m.id) return false;
      const favorite = state.favorites.size && starred(m);
      if (favorite) counts.saved++;
      if (state.starred && !favorite) return false;
      counts.all++;
      counts[m.kind]++;
      return state.filter === 'all' || m.kind === state.filter;
    });
    state.savedCount = counts.saved;
    showCounts(counts);
    renderPage(keepPage ? state.page : 1, keepPage);
  }
  function description(m) {
    return [m.name, moment(m.ts), m.id && '消息 #' + m.id, duration(m.dur), bytes(m.size)].filter(Boolean).join(' · ');
  }
  function fallback(m, broken = false) {
    const symbol = broken ? 'ImageOff' : {video:'Video', image:'Image', audio:'Music', file:'File'}[m.kind];
    const hint = [broken ? '无预览' : '', bytes(m.size), m.kind === 'audio' ? duration(m.dur) : ''].filter(Boolean).join(' · ');
    return `<span class="fallback">${icon(symbol,28)}<b dir="auto">${esc(m.name)}</b><small>${esc(hint)}</small></span>`;
  }
  function favoriteLabel(m) {
    return (starred(m) ? '取消收藏 ' : '收藏到本机 ') + m.name;
  }
  function tile(m, index) {
    const image = m.kind === 'image', video = m.kind === 'video', file = m.kind === 'file';
    const thumb = (image || video) && (mediaPath(m.thumb) || (image && mediaPath(m.path)));
    const action = file ? '下载' : m.kind === 'audio' ? '播放音频' : '查看' + types[m.kind];
    const element = file ? 'a' : 'button';
    const href = file ? ` href="${esc(mediaPath(m.path))}" download="${esc(m.name)}"` : '';
    const favorite = esc(favoriteLabel(m));
    return `<article class="tile ${m.kind}" data-item="${index}">
      <${element} class="open"${href} title="${action} · ${esc(description(m))}" aria-label="${action} ${esc(m.name)}">
        ${thumb ? `<img loading="lazy" decoding="async" alt="" src="${esc(thumb)}">` : fallback(m)}
        ${video ? `<span class="duration">${icon('Play',12)}${duration(m.dur)}</span>` : ''}
        ${file ? `<span class="file-action">${icon('Download',15)}下载</span>` : ''}
        ${thumb ? `<span class="caption" dir="auto">${esc(m.name)}</span>` : ''}
      </${element}>
      <button class="heart" title="${favorite}" aria-label="${favorite}" aria-pressed="${starred(m)}">${icon('Heart',16)}</button>
      ${m.id ? `<a class="jump" href="${esc(original(m.page, m.id))}" target="_blank" rel="noopener"
        title="在新标签页查看原消息 #${esc(m.id)}" aria-label="查看原消息 #${esc(m.id)}">${icon('MessageSquare',16)}</a>` : ''}
    </article>`;
  }
  function renderPage(page, keepScroll = false) {
    const n = state.view.length;
    if (!state.raw.length) {
      notice('Image', '这个聊天还没有媒体', '切换到其他聊天，或在归档媒体后重新加载。', 'retry', '重新加载');
      return;
    }
    if (!n) {
      if (state.starred && !query.value.trim() && state.filter === 'all') {
        notice('Heart', '还没有收藏', '点击媒体上的爱心，收藏会保存在当前浏览器。', 'reset', '浏览全部媒体');
      } else notice('Search', '没有匹配的媒体', '试试其他文件名、消息 ID 或媒体类型。', 'reset', '清除筛选');
      return;
    }
    $('#notice').replaceChildren();
    const total = Math.ceil(n / pageSize);
    state.page = Math.max(1, Math.min(total, page));
    const start = (state.page - 1) * pageSize;
    const items = state.view.slice(start, start + pageSize);
    tiles.innerHTML = items.map((m, i) => tile(m, start + i)).join('');
    pager.hidden = false;
    $('#count').textContent = (total > 1 ? fmt(start + 1) + '–' + fmt(start + items.length) + ' / ' : '') + fmt(n) + ' 项';
    $('#period').textContent = pagePeriod(items);
    $('#pages').hidden = total === 1;
    pageInput.value = state.page;
    pageInput.max = total;
    $('#page-count').textContent = '/ ' + fmt(total);
    $('#prev').disabled = state.page <= 1;
    $('#next').disabled = state.page >= total;
    if (!keepScroll) viewport.scrollTop = 0;
    $('#top').hidden = viewport.scrollTop < 300;
  }

  function toggleFavorite(m, button) {
    const saved = !starred(m);
    if (saved) state.favorites.add(favoriteID(m));
    else state.favorites.delete(favoriteID(m));
    const key = favoriteKey();
    const persisted = write(key, JSON.stringify([...state.favorites]));
    if (persisted) unsaved.delete(key);
    else unsaved.set(key, state.favorites);
    notify((saved ? '已收藏' : '已取消收藏') + (persisted ? '' : '，仅在本次浏览有效'));
    if (state.starred) {
      const index = Number(button.closest('[data-item]').dataset.item);
      filterMedia(true);
      (tiles.querySelector(`[data-item="${index}"] .heart`) || tiles.querySelector('.tile:last-child .heart') || $('#kinds [data-kind="saved"]')).focus({preventScroll:true});
    } else {
      label(button, favoriteLabel(m));
      button.setAttribute('aria-pressed', String(saved));
      state.savedCount += saved ? 1 : -1;
      $('#kinds [data-kind="saved"] small').textContent = fmt(state.savedCount);
    }
  }
  function closePlayer() {
    state.playing = null;
    $('#player').hidden = true;
    audio.pause();
    audio.removeAttribute('src');
    audio.load();
  }
  function openItem(m) {
    if (m.kind === 'file') return;
    if (m.kind === 'audio') {
      const src = mediaPath(m.path);
      if (m !== state.playing) {
        state.playing = m;
        $('#player').hidden = false;
        $('#track').textContent = m.name;
        $('#track').title = description(m);
        $('#save').href = src;
        $('#save').download = m.name;
        audio.src = src;
      }
      audio.play().catch(err => {
        if (state.playing === m && err.name !== 'AbortError') notify('无法播放音频，可以下载原文件。');
      });
      return;
    }
    if (!window.TAKLightbox) {
      notify('查看器加载失败，请刷新网页重试。');
      return;
    }
    audio.pause();
    const visuals = state.view.filter(item => item.kind === 'image' || item.kind === 'video');
    const index = visuals.indexOf(m);
    // TAKLightbox caps its input at 10,000. Keep the selected item near the
    // center, even when it belongs to a much later page of a large archive.
    const start = Math.max(0, Math.min(index - 5000, visuals.length - 10000));
    const items = visuals.slice(start, start + 10000).map(item => ({
      type:item.kind, src:mediaPath(item.path), thumb:mediaPath(item.thumb) || (item.kind === 'image' ? mediaPath(item.path) : ''),
      page:item.page, msgId:item.id
    }));
    window.TAKLightbox.open(items, index - start, {
      onJump:item => window.open(original(item.page, item.msgId), '_blank', 'noopener')
    });
  }
  function fitMode(contain) {
    tiles.classList.toggle('contain', contain);
    $('#fit').innerHTML = icon(contain ? 'Minimize' : 'Maximize');
    label($('#fit'), contain ? '充满预览框' : '显示完整图像');
    $('#fit').setAttribute('aria-pressed', String(contain));
  }
  function colorMode(light) {
    document.documentElement.dataset.mode = light ? 'light' : 'dark';
    $('#mode').innerHTML = icon(light ? 'Moon' : 'Sun');
    label($('#mode'), light ? '切换到石墨黑' : '切换到暖白');
  }
  // Keep the first visible item in place when the column count changes.
  function visibleTile() {
    if (!viewport.scrollTop) return null;
    const edge = viewport.getBoundingClientRect().top;
    return [...tiles.children].find(tile => tile.getBoundingClientRect().bottom > edge);
  }
  function resizeKeeping(anchor, change) {
    if (!anchor?.isConnected) return change();
    const top = anchor.getBoundingClientRect().top;
    change();
    viewport.scrollTop += anchor.getBoundingClientRect().top - top;
  }
  function scaleGrid() {
    tiles.style.setProperty('--size', size.value + 'px');
    size.setAttribute('aria-valuetext', size.value + ' 像素');
    size.title = '预览图大小 · ' + size.value + ' 像素';
  }
  function showSearch(open) {
    $('.titlebar').classList.toggle('searching', open);
    $('#find').setAttribute('aria-expanded', String(open));
    $('#find').innerHTML = icon(open ? 'X' : 'Search');
    label($('#find'), open ? '收起搜索' : '搜索媒体');
    if (open) query.focus();
    else {
      if (query.value) { query.value = ''; filterMedia() }
      $('#find').focus();
    }
  }
  function selectFromURL() {
    const slug = new URLSearchParams(location.hash.slice(1)).get('chat') || read('last-' + root);
    const chat = chats.find(c => c.slug === slug) || chats.find(c => c.images || c.videos) || chats.find(c => c.media_files) || chats[0];
    if (chat && chat !== state.chat) {
      selectChat(chat);
      $('#chats [aria-current="true"]')?.scrollIntoView({block:'nearest'});
    }
  }
  function trapTab(e, scope) {
    const controls = [...scope.querySelectorAll('button:enabled, input:enabled, select, a[href], summary, video[controls]')].filter(el => el.getClientRects().length);
    const first = controls[0], last = controls.at(-1);
    if (!first) return;
    if (document.activeElement === scope || (e.shiftKey ? first : last) === document.activeElement) {
      e.preventDefault();
      (e.shiftKey ? last : first).focus();
    }
  }

  function bind() {
    $('#themes').onchange = e => {
      const target = routes[e.target.value];
      e.target.value = 'gallery';
      location.href = target + chatHash(state.chat);
    };
    $('#toggle').onclick = () => {
      if (isNarrow.matches) showDrawer(true);
      else {
        state.collapsed = !state.collapsed;
        write('sidebar', state.collapsed ? 'closed' : 'open');
        resizeKeeping(visibleTile(), sidebarLayout);
      }
    };
    $('#dismiss').onclick = $('#shade').onclick = () => showDrawer(false);
    isNarrow.addEventListener('change', () => { state.drawer = false; sidebarLayout() });
    chatQuery.oninput = renderChats;
    $('#chats').addEventListener('toggle', e => {
      if (e.target.tagName !== 'DETAILS' || chatQuery.value.trim()) return;
      const id = e.target.dataset.group;
      if (e.target.open) state.folded.delete(id);
      else state.folded.add(id);
    }, true);
    $('#chats').onclick = e => {
      const button = e.target.closest('[data-chat]');
      if (!button) return;
      const chat = chats[button.dataset.chat];
      if (chat !== state.chat || !state.ready) selectChat(chat);
      if (state.drawer) showDrawer(false);
    };
    $('#mode').onclick = () => {
      colorMode(document.documentElement.dataset.mode !== 'light');
      write('mode', document.documentElement.dataset.mode);
    };
    $('#find').onclick = () => showSearch(!$('.titlebar').classList.contains('searching'));
    query.oninput = () => {
      clearTimeout(state.searchTimer);
      state.searchTimer = setTimeout(filterMedia, 150);
    };
    sort.onchange = () => { write('sort', sort.value); sortMedia() };
    $('#fit').onclick = () => {
      const contain = !tiles.classList.contains('contain');
      fitMode(contain);
      write('fit', contain ? 'contain' : 'cover');
    };
    let scaleAnchor;
    size.oninput = () => {
      if (!scaleAnchor?.isConnected) scaleAnchor = visibleTile();
      resizeKeeping(scaleAnchor, scaleGrid);
    };
    size.onchange = () => { scaleAnchor = null; write('size', size.value) };
    $('#kinds').onclick = e => {
      const kind = e.target.closest('[data-kind]')?.dataset.kind;
      if (!kind || !state.ready) return;
      if (kind === 'saved') state.starred = !state.starred;
      else state.filter = kind;
      filterMedia();
    };
    $('#notice').onclick = e => {
      const action = e.target.closest('[data-action]')?.dataset.action;
      if (action === 'retry') selectChat(state.chat);
      if (action === 'reload') location.reload();
      if (action === 'reset') {
        query.value = '';
        state.filter = 'all';
        state.starred = false;
        filterMedia();
        $('#kinds button').focus();
      }
    };
    tiles.onclick = e => {
      const item = e.target.closest('[data-item]');
      if (!item) return;
      const m = state.view[item.dataset.item];
      const button = e.target.closest('.heart');
      if (button) toggleFavorite(m, button);
      if (e.target.closest('.open')) openItem(m);
    };
    tiles.onkeydown = e => {
      if (!e.target.matches('.open') || e.ctrlKey || e.metaKey || e.altKey) return;
      const columns = getComputedStyle(tiles).gridTemplateColumns.split(' ').length;
      const delta = {ArrowUp:-columns, ArrowDown:columns, ArrowLeft:-1, ArrowRight:1}[e.key];
      if (!delta) return;
      e.preventDefault();
      const index = Number(e.target.closest('[data-item]').dataset.item);
      tiles.querySelector('[data-item="' + (index + delta) + '"] .open')?.focus();
    };
    tiles.addEventListener('error', e => {
      const image = e.target;
      if (image.tagName !== 'IMG' || !tiles.contains(image)) return;
      const m = state.view[image.closest('[data-item]').dataset.item];
      const src = mediaPath(m.path);
      if (m.kind === 'image' && image.getAttribute('src') !== src) {
        image.src = src;
      } else {
        image.parentElement.querySelector('.caption')?.remove();
        image.outerHTML = fallback(m, true);
      }
    }, true);
    $('#prev').onclick = () => renderPage(state.page - 1);
    $('#next').onclick = () => renderPage(state.page + 1);
    pageInput.onchange = () => renderPage(Math.trunc(pageInput.valueAsNumber) || state.page);
    pageInput.onkeydown = e => { if (e.key === 'Enter') pageInput.blur() };
    $('#stop').onclick = closePlayer;
    $('#top').onclick = () => { viewport.scrollTop = 0; viewport.focus({preventScroll:true}) };
    viewport.onscroll = () => { $('#top').hidden = viewport.scrollTop < 300 };
    $('#toast button').onclick = () => { $('#toast').hidden = true };
    window.addEventListener('hashchange', selectFromURL);
    document.addEventListener('keydown', e => {
      if (window.TAKLightbox?.isOpen()) {
        if (e.key === 'Tab') trapTab(e, $('.tak-global-lightbox'));
        return;
      }
      if (e.isComposing || e.defaultPrevented) return;
      if (state.drawer) {
        if (e.key === 'Escape') showDrawer(false);
        if (e.key === 'Tab') trapTab(e, sidebar);
        return;
      }
      if (e.key === 'Escape' && $('.titlebar').classList.contains('searching') && !query.value) {
        showSearch(false);
        return;
      }
      if (e.target.matches('input,select,audio') || e.altKey) return;
      if ((e.key === '/' || ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k')) && !query.disabled) {
        e.preventDefault();
        if ($('#find').getClientRects().length) showSearch(true);
        else query.focus();
      }
    });
  }

  for (const el of document.querySelectorAll('[data-icon]')) {
    el.innerHTML = icon(el.dataset.icon, Number(el.dataset.size) || 18);
  }
  for (const [id, name] of Object.entries({classic:'经典版', reader:'澄阅', gallery:'拾光'})) {
    if (themes.has(id)) $('#themes').add(new Option(name, id, id === 'gallery', id === 'gallery'));
  }
  $('#edition').hidden = $('#themes').options.length < 2;
  $('#kinds').innerHTML = Object.entries(types).map(([key, name]) =>
    `<button data-kind="${key}">${name}<small></small></button>`
  ).join('') + `<button data-kind="saved" aria-label="仅显示本地收藏">${icon('Heart',16)}<span>收藏</span><small></small></button>`;
  const preferredSort = read('sort');
  if ([...sort.options].some(option => option.value === preferredSort)) sort.value = preferredSort;
  size.value = read('size') || (innerWidth <= 640 ? Math.floor((innerWidth - 44) / 3) : size.value);
  colorMode(read('mode') === 'light');
  fitMode(read('fit') === 'contain');
  scaleGrid();
  sortMedia();
  sidebarLayout();
  renderChats();
  bind();
  if (chats.length) selectFromURL();
  else {
    query.disabled = true;
    showCounts();
    if (!lib || (lib.chats !== null && !Array.isArray(lib.chats))) {
      notice('CircleAlert', '无法读取聊天清单', '请确认档案库中的 library-data.js 可用。', 'reload', '重新加载');
    } else notice('Image', '暂无聊天', '请在 Telegram Archive Kit 中导入聊天，或检查当前网页的可见范围。', 'reload', '重新加载');
  }
})();
