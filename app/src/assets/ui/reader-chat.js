// 映序 renders the archive model directly. Never merge or mutate source rows.
(() => {
  'use strict';

  const favorites = new WeakMap();
  const weekday = new Intl.DateTimeFormat('zh-CN', {weekday:'short'});
  const counts = new Intl.NumberFormat('zh-CN');
  const pad = n => String(n).padStart(2, '0');
  const text = value => typeof value === 'string' ? value : '';
  const media = m => Array.isArray(m.media) ? m.media : [];
  const visual = item => item.kind === 'image' || item.kind === 'video';
  const album = m => m.grouped_id && m.grouped_id !== '0' ? String(m.grouped_id) : '';
  const author = (m, chat) => m.from || chat.display_name || chat.name || chat.slug;
  const body = m => text(m.text) || (m.entities || []).map(e => text(e.text)).join('');

  function el(tag, cls, content) {
    const node = document.createElement(tag);
    if (cls) node.className = cls;
    if (content != null) node.textContent = content;
    return node;
  }
  function icon(name, size = 16) {
    const node = el('span', 'tl-icon');
    node.setAttribute('aria-hidden', 'true');
    node.innerHTML = window.takIcon(name, size);
    return node;
  }
  function label(node, hint) {
    node.title = hint;
    node.setAttribute('aria-label', hint);
  }
  function button(cls, hint, click) {
    const node = el('button', cls);
    node.type = 'button';
    label(node, hint);
    node.addEventListener('click', click);
    return node;
  }
  function localTime(m) {
    const d = m.ts ? new Date(m.ts * 1000) : new Date(m.date);
    if (isNaN(d)) return {};
    const key = d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate());
    return {d, key, hm:pad(d.getHours()) + ':' + pad(d.getMinutes())};
  }
  function separator({key, d}) {
    const line = el('div', 'tl-day');
    line.dataset.date = key;
    const time = el('time', '', d.getFullYear() + ' 年 ' + (d.getMonth() + 1) + ' 月 ' + d.getDate() + ' 日');
    time.dateTime = key;
    line.append(time, el('span', '', weekday.format(d)));
    return line;
  }
  function timestamp(when) {
    const stamp = el('time', 'tl-time', when.hm);
    stamp.dateTime = when.d.toISOString();
    stamp.title = when.key + ' ' + when.hm + ':' + pad(when.d.getSeconds());
    return stamp;
  }

  // True albums (and the conservative document reconstruction) come before
  // visual grouping. A run shares a byline, never deduplicates text, and
  // only joins distinct posts into a single grid when neither has a caption.
  function sameSender(a, b) {
    return text(a.from) === text(b.from) && String(a.from_id || '') === String(b.from_id || '');
  }
  function documentOnly(m) {
    return media(m).length && (/file|document/i.test(m.media_type) ||
      media(m).every(item => item.kind === 'file' || /document_/i.test(item.name)));
  }
  function isAlbumMember(group, m, mode) {
    const first = group[0], last = group.at(-1);
    if (!sameSender(first, m)) return false;
    if (album(m) || album(first)) {
      return album(first) === album(m) && (!first.ts || !m.ts || Math.abs(first.ts - m.ts) <= 600);
    }
    return mode !== 'original' && first.from && group.length < 10 && media(m).length === 1 &&
      first.ts > 0 && m.ts >= first.ts && m.ts - first.ts <= 90 && Number(m.id) === Number(last.id) + 1 &&
      [first, m].every(msg => documentOnly(msg) && !body(msg).trim() && !msg.reply_to && !msg.forwarded_from);
  }
  function continues(prev, m, mode) {
    if (!prev || !sameSender(prev, m) || !(prev.ts > 0 && m.ts >= prev.ts)) return false;
    const delta = m.ts - prev.ts;
    switch (mode) {
      case 'original': case 'reconstructed': return false;
      case 'minute': return Math.floor(prev.ts / 60) === Math.floor(m.ts / 60);
      case 'sender': return delta <= 3600;
      case 'media': return delta <= 180 && [prev, m].every(item =>
        media(item).length && media(item).every(visual) && !item.reply_to && !item.forwarded_from);
      default: return delta <= 900 && media(m).every(visual);
    }
  }
  function bareMedia(m) {
    return !album(m) && !body(m).trim() && !m.forwarded_from && !m.reply_to && !m.via_bot &&
      !m.edited && !m.views && !m.reactions?.length && media(m).length && media(m).every(visual);
  }

  function appendTags(host, value, onTag) {
    let start = 0;
    for (const match of value.matchAll(/(?<![\p{L}\p{N}_&/])#[\p{L}\p{M}\p{N}_]+/gu)) {
      const tag = match[0];
      host.append(value.slice(start, match.index));
      const hit = button('tl-tag', '搜索 ' + tag, () => onTag(tag));
      hit.textContent = tag;
      host.append(hit);
      start = match.index + tag.length;
    }
    host.append(value.slice(start));
  }
  function safeLink(entity) {
    let raw = (text(entity.href) || entity.text).trim();
    if (entity.type === 'email' && !/^mailto:/i.test(raw)) raw = 'mailto:' + raw;
    if (entity.type === 'phone' && !/^tel:/i.test(raw)) raw = 'tel:' + raw;
    if (entity.type === 'mention' && /^@\w+$/.test(raw)) raw = 'https://t.me/' + raw.slice(1);
    try {
      const u = new URL(raw);
      return ['https:', 'http:', 'mailto:', 'tel:', 'tg:'].includes(u.protocol) ? u.href : '';
    } catch { return '' }
  }
  const formats = new Map(Object.entries({
    bold:'strong', italic:'em', underline:'u', strikethrough:'s', code:'code',
    pre:'pre', pre_code:'pre', blockquote:'blockquote', expandable_blockquote:'blockquote'
  }));
  function richText(m, onTag) {
    const host = el('div', 'tl-text');
    host.dir = 'auto';
    const full = body(m);
    let pos = 0;
    // Some early exports recorded only formatted spans. Retain every gap
    // from the original message, including deliberate spaces and line breaks.
    for (const entity of m.entities || []) {
      const value = text(entity.text), kind = text(entity.type).toLowerCase();
      if (!value) continue;
      const at = full.indexOf(value, pos);
      if (at < 0) continue;
      if (at > pos) appendTags(host, full.slice(pos, at), onTag);
      pos = at + value.length;
      if (formats.has(kind)) {
        host.append(el(formats.get(kind), '', value));
      } else if (kind === 'spoiler') {
        const spoiler = button('tl-spoiler', '显示剧透内容', () => {
          const show = spoiler.getAttribute('aria-expanded') !== 'true';
          spoiler.setAttribute('aria-expanded', String(show));
          label(spoiler, show ? '隐藏剧透内容' : '显示剧透内容');
        });
        spoiler.textContent = value;
        spoiler.setAttribute('aria-expanded', 'false');
        host.append(spoiler);
      } else if (['link','url','text_link','email','mention','phone'].includes(kind)) {
        const href = safeLink(entity);
        if (!href) { host.append(value); continue }
        const a = el('a', '', value);
        a.href = href;
        a.title = href;
        a.target = '_blank';
        a.rel = 'noopener noreferrer';
        host.append(a);
      } else appendTags(host, value, onTag);
    }
    if (pos < full.length) appendTags(host, full.slice(pos), onTag);
    return host;
  }

  function setHeart(btn, chat, row) {
    const active = window.TAKFavorites.has(chat, row);
    if (btn.getAttribute('aria-pressed') === String(active)) return;
    btn.setAttribute('aria-pressed', String(active));
    label(btn, (active ? '取消收藏' : '收藏') + (row.kind === 'image' ? '图片' : '视频') + ' · ' + row.name);
  }
  function updateFavorites(container, chat) {
    for (const btn of container.querySelectorAll('.tl-heart')) {
      const row = favorites.get(btn);
      if (row) setHeart(btn, chat, row);
    }
  }
  function duration(n) {
    const s = Math.floor(n);
    return (s >= 3600 ? Math.floor(s / 3600) + ':' : '') + pad(Math.floor(s / 60) % 60) + ':' + pad(s % 60);
  }
  function fileSize(size) {
    if (!(size > 0)) return '';
    let unit = 0;
    while (size >= 1024 && unit < 4) { unit++; size /= 1024 }
    return Number(size.toFixed(1)) + ' ' + ['B','KB','MB','GB','TB'][unit];
  }

  // Only request a video frame if a poster is absent and the tile is near
  // the viewport. A failed preview never disables opening the actual media.
  const posters = 'IntersectionObserver' in window ? new window.IntersectionObserver(entries => {
    for (const entry of entries) {
      if (!entry.isIntersecting) continue;
      const video = entry.target;
      posters.unobserve(video);
      video.src = video.dataset.src;
    }
  }, {rootMargin:'180px 0px'}) : null;
  function dispose(container) {
    for (const frame of container.querySelectorAll('.tl-open video[data-src]')) {
      posters?.unobserve(frame);
      if (frame.hasAttribute('src')) {
        frame.removeAttribute('src');
        frame.load();
      }
    }
  }

  // Decoding a portrait above the current message must not push the reader
  // away from a jump target. Measure the active anchor once per paint, even
  // when a block of cached previews all finish together.
  function resizeQueue(retain) {
    const changes = new Map();
    function apply() {
      for (const [node, ratio] of changes) {
        if (node.isConnected) node.style.setProperty('--tl-ratio', ratio);
      }
      changes.clear();
    }
    return (node, width, height) => {
      if (!width || !height || node.parentElement?.childElementCount !== 1) return;
      if (!changes.size) window.requestAnimationFrame(() => retain ? retain(apply) : apply());
      changes.set(node, width + ' / ' + height);
    };
  }
  function tile(row, src, options) {
    const video = row.kind === 'video';
    const wrap = el('div', 'tl-tile' + (video ? ' tl-video' : ''));
    const open = button('tl-open', (video ? '播放视频' : '查看图片') + ' · ' + row.name, () => options.onOpen(row));
    const heart = button('tl-heart', '', () => options.onHeart(row));
    heart.append(icon('Heart', 18));
    favorites.set(heart, row);
    setHeart(heart, options.chat, row);
    wrap.append(open, heart);

    const runtime = el('span', 'tl-duration');
    if (video) {
      const play = el('span', 'tl-play');
      play.append(icon('Play', 22));
      if (row.dur > 0) runtime.textContent = duration(row.dur);
      open.append(play, runtime);
    }
    function videoFrame() {
      if (!posters) return;
      const frame = el('video');
      frame.muted = true;
      frame.playsInline = true;
      frame.preload = 'metadata';
      frame.dataset.src = src + '#t=0.1';
      frame.addEventListener('loadedmetadata', () => {
        if (Number.isFinite(frame.duration) && frame.duration > 0) runtime.textContent = duration(frame.duration);
        options.resize(wrap, frame.videoWidth, frame.videoHeight);
      }, {once:true});
      frame.addEventListener('error', () => frame.remove(), {once:true});
      open.prepend(frame);
      posters.observe(frame);
    }
    const thumb = window.TAKMediaSource.url(options.chat, row.thumb);
    if (thumb || !video) {
      const img = el('img');
      img.loading = 'lazy';
      img.decoding = 'async';
      img.alt = video ? '' : row.name;
      img.addEventListener('load', () => options.resize(wrap, img.naturalWidth, img.naturalHeight));
      img.addEventListener('error', () => {
        if (!video && img.getAttribute('src') !== src) { img.src = src; return }
        img.remove();
        if (video) {
          if (wrap.isConnected) videoFrame();
        } else {
          const problem = el('span', 'tl-unavailable');
          problem.append(icon('ImageOff', 20), '图片预览不可用');
          open.append(problem);
        }
      });
      img.src = thumb || src;
      open.prepend(img);
    } else videoFrame();
    return wrap;
  }

  function attachment(row, src, options) {
    const sound = row.kind === 'audio';
    const file = sound ? button('tl-file', '播放音频 · ' + row.name, () => options.onOpen(row)) : el('a', 'tl-file');
    if (!sound) {
      file.href = src;
      file.download = row.name;
      file.title = '下载 ' + row.name;
    }
    const content = el('span');
    content.append(el('strong', '', row.name));
    const details = [row.dur > 0 && duration(row.dur), fileSize(row.size)].filter(Boolean);
    if (details.length) content.append(el('small', '', details.join(' · ')));
    file.append(icon(sound ? 'Music' : 'FileText', 20), content, icon(sound ? 'Play' : 'Download', 18));
    return file;
  }

  function context(host, m, options, lookup) {
    if (m.forwarded_from) {
      const credit = el('div', 'tl-forward');
      credit.append(icon('ArrowUpRight', 14), '转发自 ' + m.forwarded_from);
      host.append(credit);
    }
    if (m.reply_to) {
      const id = String(m.reply_to), original = lookup.get(id) || options.lookup?.(id);
      const reply = button('tl-reply', '跳转到原消息 #' + id, () => options.onJump(id));
      reply.append(el('strong', '', '回复 ' + (original ? author(original, options.chat) : '#' + id)));
      if (original) {
        const preview = original.entities?.some(e => e.type === 'spoiler') ? '剧透内容' :
          body(original) || media(original).map(item => item.name).join(' · ') || '#' + id;
        reply.append(el('span', '', preview));
      }
      host.append(reply);
    }
  }

  function renderPost(host, group, options, lookup) {
    const first = group[0];
    const post = el('article', 'tl-post');
    post.dataset.msg = String(first.id);
    if (first.grouped_id) post.dataset.album = album(first);
    const captions = group.filter(m => body(m).trim());
    const shared = album(first) && captions.length === 1 ? body(captions[0]) : '';
    const grid = el('div', 'tl-grid');
    const files = el('div', 'tl-files');
    for (const m of group) {
      context(post, m, options, lookup);
      let target;
      for (const item of media(m)) {
        const src = window.TAKMediaSource.url(options.chat, item.path);
        if (!src) continue;
        const row = {...item, id:String(m.id), ts:m.ts || 0, name:item.name || item.path.split('/').pop(),
          dur:item.duration || item.dur || 0, author:author(m, options.chat), album:album(m), caption:body(m) || shared};
        const isVisual = visual(item);
        const node = isVisual ? tile(row, src, options) : attachment(row, src, options);
        (isVisual ? grid : files).append(node);
        target ||= node;
      }
      if (!target && m.expected_media) {
        target = el('span', 'tl-missing');
        target.append(icon('CloudOff'), '媒体尚未同步 · #' + m.id);
        files.append(target);
      }
      if (m !== first) {
        if (!target) { target = el('span', 'tl-anchor'); post.append(target) }
        target.dataset.msg = String(m.id);
      }
    }
    if (grid.childElementCount) post.append(grid);
    if (files.childElementCount) post.append(files);
    for (const m of group) {
      if (body(m).trim()) post.append(richText(m, options.onTag));
      if (!m.reactions?.length && !m.views && !m.edited && !m.via_bot) continue;
      const details = el('div', 'tl-stats');
      for (const r of m.reactions || []) details.append(el('span', 'tl-reaction', r.emoji + ' ' + counts.format(r.count)));
      if (m.via_bot) details.append(el('span', '', '通过 ' + m.via_bot));
      if (m.views) details.append(el('span', '', counts.format(m.views) + ' 次查看'));
      if (m.edited) { const edited = el('span', '', '已编辑'); edited.title = m.edited; details.append(edited) }
      post.append(details);
    }
    host.append(post);
  }

  function render(container, messages, options) {
    const {chat, mode, previousTS} = options;
    const postOptions = {...options, resize:resizeQueue(options.retain)};
    const fragment = document.createDocumentFragment();
    const lookup = new Map(messages.map(m => [String(m.id), m]));
    let lastDay = previousTS ? localTime({ts:previousTS}).key : '';
    let run, prev, when;
    for (let index = 0; index < messages.length;) {
      const m = messages[index++], time = localTime(m);
      if (time.key && time.key !== lastDay) {
        fragment.append(separator(time));
        lastDay = time.key;
        prev = null;
      }
      if (m.type === 'service') {
        const service = el('div', 'tl-service');
        service.dataset.msg = String(m.id);
        if (body(m).trim()) service.append(richText(m, options.onTag));
        fragment.append(service);
        prev = null;
        continue;
      }
      const group = [m];
      while (index < messages.length) {
        const next = messages[index];
        if (next.type === 'service' || localTime(next).key !== time.key) break;
        if (!isAlbumMember(group, next, mode) && !(group.length < 10 && bareMedia(m) &&
          bareMedia(next) && continues(group.at(-1), next, mode))) break;
        group.push(next);
        index++;
      }
      if (!continues(prev, m, mode)) {
        run = el('section', 'tl-run');
        const header = el('header', 'tl-byline');
        const name = author(m, chat);
        const avatar = el('span', 'tl-avatar', Array.from(name.trim())[0] || '·');
        avatar.setAttribute('aria-hidden', 'true');
        const by = el('strong', 'tl-name', name);
        by.dir = 'auto';
        header.append(avatar, by);
        if (time.hm) header.append(timestamp(time));
        run.append(header);
        fragment.append(run);
      } else if (time.hm && when !== time.hm) {
        run.append(timestamp(time));
      }
      renderPost(run, group, postOptions, lookup);
      prev = group.at(-1);
      when = time.hm;
    }
    dispose(container);
    container.replaceChildren(fragment);
  }

  window.TAKTimeline = {render, updateFavorites, dispose};
})();
