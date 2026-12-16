// Parent-owned media viewer for 拾光 and 映序. The classic viewer stays independent.
(() => {
  'use strict';
  const icon = window.takIcon;
  const button = (action, symbol, title, size = 19) =>
    `<button type="button" data-${action} title="${title}" aria-label="${title}">${icon(symbol, size)}</button>`;
  const link = (action, symbol, title) =>
    `<a data-${action} target="_blank" rel="noopener noreferrer" title="${title}" aria-label="${title}">${icon(symbol, 19)}</a>`;
  const filters = [['all', 'Images', '全部'], ['image', 'Image', '图片'], ['video', 'Film', '视频']];
  const modal = document.createElement('dialog');
  modal.className = 'tak-global-lightbox tak-cinema';
  modal.setAttribute('aria-label', '媒体查看器');
  modal.setAttribute('aria-modal', 'true');
  modal.innerHTML = `
    <div class="cn-screen" tabindex="-1" autofocus>
      <div class="cn-light" aria-hidden="true"><canvas></canvas><canvas></canvas></div>
      <div class="cn-top">
        <div class="cn-glass cn-filters" role="group" aria-label="媒体筛选">
          ${filters.map(([key, symbol, title]) => `<button type="button" data-filter="${key}" title="${title}" aria-label="${title}">${icon(symbol, 16)}<span>${title}</span></button>`).join('')}
        </div>
        <div class="cn-count" data-counter role="status" aria-atomic="true"><strong></strong> <span>/</span> <span></span></div>
        <div class="cn-tools cn-glass">
          ${button('favorite', 'Heart', '收藏')}
          ${button('slideshow', 'Play', '播放幻灯片')}
          ${button('info', 'Info', '查看媒体信息')}
          ${button('jump', 'MessageSquare', '定位原消息')}
          ${link('download', 'Download', '下载原文件')}
          ${link('source', 'ExternalLink', '打开原文件')}
          ${button('fullscreen', 'Maximize', '进入全屏 (F)')}
        </div>
        ${button('close', 'X', '关闭灯箱 (Esc)', 21)}
      </div>
      <div class="cn-stage" data-stage>
        <div class="cn-frame" data-content></div>
        <div class="cn-glass cn-wait" data-wait role="status" hidden>${icon('LoaderCircle', 24)}<span>正在加载</span></div>
        <div class="cn-glass cn-error" data-error role="alert" hidden>
          ${icon('CircleAlert', 24)}<span></span>
          <button type="button" data-retry title="重新加载媒体">${icon('RefreshCw', 16)}重试</button>
        </div>
      </div>
      ${button('prev', 'ChevronLeft', '上一项 (←)', 25)}
      ${button('next', 'ChevronRight', '下一项 (→)', 25)}
      <div class="cn-bottom">
        <div class="cn-caption" hidden>
          <div dir="auto"></div>${button('expand', 'ChevronUp', '展开图注', 16)}
        </div>
        <div class="cn-dock">
          <div class="cn-byline"><strong dir="auto"></strong><span></span></div>
          <div class="cn-rail" role="group" aria-label="媒体缩略图"></div>
          <div class="cn-zoom cn-glass" role="group" aria-label="缩放和旋转">
            ${button('smaller', 'ZoomOut', '缩小 (-)')}
            <button type="button" data-reset title="还原大小和方向 (0)" aria-label="还原大小和方向">100%</button>
            ${button('larger', 'ZoomIn', '放大 (+)')}
            ${button('rotate', 'RotateCw', '顺时针旋转 90°')}
          </div>
        </div>
      </div>
      <aside class="cn-info cn-glass" aria-label="媒体信息" hidden>
        <div class="cn-heading"><strong>媒体信息</strong>${button('dismiss', 'X', '关闭信息', 18)}</div>
        <dl></dl>
        <div class="cn-actions"></div>
      </aside>
      <div class="cn-glass cn-toast" hidden><span role="status"></span>${button('clear', 'X', '关闭提示', 15)}</div>
    </div>`;
  document.body.append(modal);
  const $ = selector => modal.querySelector(selector);
  const screen = $('.cn-screen'), stage = $('[data-stage]'), frame = $('[data-content]');
  const info = $('.cn-info'), rail = $('.cn-rail'), caption = $('.cn-caption'), toast = $('.cn-toast');
  const clamp = (value, min, max) => Math.min(max, Math.max(min, value));
  const selected = () => session.list[session.index];
  const label = (node, text) => { node.title = text; node.setAttribute('aria-label', text) };
  const focus = node => node?.focus({preventScroll:true});
  const date = new Intl.DateTimeFormat('zh-CN', { dateStyle:'medium', timeStyle:'short' });
  const compact = matchMedia('(max-width: 900px), (max-height: 500px)');
  const actions = $('.cn-actions'), zoom = $('.cn-zoom'), tools = $('.cn-tools');
  const full = $('[data-fullscreen]');
  const extra = [$('[data-jump]'), $('[data-download]'), $('[data-source]')];
  let session, view, toastTimer;

  function mediaURL(path, preview = false) {
    if (typeof path !== 'string' || !path.trim()) return '';
    if (preview && /^data:image\/(jpeg|png|webp|avif|gif);base64,/i.test(path)) return path;
    try {
      const url = new URL(path, document.baseURI);
      if (url.username || url.password) return '';
      if (url.protocol === 'file:' && location.protocol === 'file:' && url.host === location.host) return url.href;
      if (['http:', 'https:', 'blob:'].includes(url.protocol) && url.origin === location.origin) return url.href;
    } catch { /* An invalid archive entry must not affect its neighbours. */ }
    return '';
  }
  function fileName(row) {
    if (row.item.name) return String(row.item.name);
    const tail = new URL(row.src).pathname.split('/').pop();
    try { return decodeURIComponent(tail) || '媒体文件' } catch { return tail }
  }
  function timeOf(item) {
    const timestamp = new Date(Number(item.ts) * 1000);
    return item.ts && Number.isFinite(+timestamp) ? date.format(timestamp) : '';
  }
  function sizeOf(size) {
    if (!(size > 0)) return '';
    const unit = clamp(Math.floor(Math.log2(size) / 10), 0, 4);
    return Number((size / 1024 ** unit).toFixed(1)) + ' ' + ['B', 'KB', 'MB', 'GB', 'TB'][unit];
  }
  function duration(seconds) {
    if (!Number.isFinite(+seconds) || seconds <= 0) return '';
    const n = Math.round(seconds);
    const pad = n => String(n).padStart(2, '0');
    return (n >= 3600 ? Math.floor(n / 3600) + ':' : '') + pad(Math.floor(n / 60) % 60) + ':' + pad(n % 60);
  }
  function notify(text) {
    clearTimeout(toastTimer);
    toast.hidden = !text;
    toast.firstElementChild.textContent = text || '';
    if (text) toastTimer = setTimeout(() => notify(''), 2400);
  }

  // A pair of low-resolution light maps cross-fade without retaining full-size
  // originals. Drawing a local video frame also works with opaque file: origins
  // because no pixel data is read back or exported.
  function illuminate(source) {
    const canvas = $('.cn-light canvas:not(.lit)');
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    canvas.width = 112;
    canvas.height = 80;
    try {
      ctx.filter = 'blur(7px) saturate(1.5)';
      ctx.drawImage(source, -12, -12, 136, 104);
    } catch { return }
    $('.cn-light .lit')?.classList.remove('lit');
    canvas.classList.add('lit');
  }
  function fillThumbnail(media, width, height) {
    const tile = $('.cn-rail [aria-current="true"]');
    if (!tile || tile.querySelector('img,canvas')) return;
    const canvas = document.createElement('canvas');
    canvas.width = canvas.height = 112;
    const side = Math.min(width, height);
    try {
      canvas.getContext('2d').drawImage(media, (width - side) / 2, (height - side) / 2, side, side, 0, 0, 112, 112);
      tile.prepend(canvas);
    } catch { /* A poster is optional. Keep the file-type icon. */ }
  }
  function updateInfo() {
    if (info.hidden) return;
    const row = selected(), item = row.item;
    const rows = [
      ['文件', fileName(row)], ['来源', item.source], ['时间', timeOf(item)],
      ['类型', row.type === 'video' ? '视频' : '图片'],
      ['尺寸', view.width && view.width + ' × ' + view.height],
      ['时长', duration(item.dur || view.video?.duration)], ['大小', sizeOf(item.size)],
      ['消息', item.msgId && '#' + item.msgId], ['图注', item.caption]
    ];
    const dl = $('dl');
    dl.replaceChildren();
    for (const [key, value] of rows) {
      if (!value) continue;
      const dt = document.createElement('dt'), dd = document.createElement('dd');
      dt.textContent = key;
      dd.dir = 'auto';
      dd.textContent = value;
      dl.append(dt, dd);
    }
  }
  function showInfo(open) {
    info.hidden = !open;
    $('[data-info]').setAttribute('aria-expanded', String(open));
    if (open) {
      updateInfo();
      info.scrollTop = 0;
      focus($('[data-dismiss]'));
    } else if (info.contains(document.activeElement)) focus($('[data-info]'));
  }
  function favorite(saved = session.options.isFavorite?.(selected().item)) {
    const heart = $('[data-favorite]');
    heart.hidden = typeof session.options.onFavorite !== 'function';
    heart.setAttribute('aria-pressed', String(!!saved));
    label(heart, saved ? '取消收藏' : '收藏');
  }
  function expandCaption(expand) {
    caption.classList.toggle('expanded', expand);
    const toggle = $('[data-expand]');
    toggle.setAttribute('aria-expanded', String(expand));
    toggle.innerHTML = icon(expand ? 'ChevronDown' : 'ChevronUp', 16);
    label(toggle, expand ? '收起图注' : '展开图注');
    toggle.hidden = !expand && caption.firstElementChild.scrollWidth <= caption.clientWidth;
  }
  function syncDetails() {
    const row = selected(), item = row.item, count = session.list.length;
    $('[data-counter] strong').textContent = session.index + 1;
    $('[data-counter] span:last-child').textContent = count;
    for (const node of modal.querySelectorAll('[data-filter]')) {
      const filter = node.dataset.filter;
      node.setAttribute('aria-pressed', String(filter === session.filter));
      node.disabled = !session.lists[filter].length;
      node.title = filters.find(([key]) => key === filter)[2] + ' · ' + session.lists[filter].length + ' 项';
    }
    $('[data-prev]').hidden = $('[data-next]').hidden = $('[data-slideshow]').hidden = count < 2;
    $('[data-download]').href = $('[data-source]').href = row.src;
    $('[data-download]').download = fileName(row);
    $('[data-jump]').hidden = !item.msgId || !(session.options.onJump || document.getElementById('chat-frame'));
    $('[data-rotate]').hidden = row.type === 'video';
    $('.cn-byline strong').textContent = item.source || '';
    $('.cn-byline span').textContent = timeOf(item);
    const text = String(item.caption || '').trim();
    caption.hidden = !text;
    caption.firstElementChild.textContent = text;
    expandCaption(false);
    favorite();
    updateInfo();
    drawRail();
  }

  // The strip always has a bounded window, even for a six-digit archive.
  // Reuse neighbouring nodes when moving to avoid re-fetching their images.
  function drawRail() {
    const { list, index } = session;
    const restore = rail.contains(document.activeElement);
    const slot = parseFloat(getComputedStyle(rail).getPropertyValue('--slot')) || 56;
    const slots = Math.max(1, Math.floor(rail.clientWidth / slot));
    const visible = Math.min(list.length, slots - (slots % 2 === 0 ? 1 : 0));
    const start = clamp(index - Math.floor(visible / 2), 0, list.length - visible);
    const nodes = new Map([...rail.children].map(node => [node.row, node]));
    for (let i = start; i < start + visible; i++) {
      const row = list[i];
      let tile = nodes.get(row);
      if (!tile) {
        tile = document.createElement('button');
        tile.type = 'button';
        tile.row = row;
        tile.innerHTML = icon(row.type === 'video' ? 'Film' : 'Image', 18);
        const url = row.thumb || (row.type === 'image' && row.src);
        if (url) {
          const img = new Image();
          img.alt = '';
          img.draggable = false;
          img.decoding = 'async';
          img.onerror = () => {
            img.remove();
            if (view?.ready && selected() === row) {
              fillThumbnail(view.video || frame.querySelector('img'), view.width, view.height);
            }
          };
          img.src = url;
          tile.append(img);
        }
        if (row.type === 'video') {
          const badge = document.createElement('span');
          badge.innerHTML = icon('Play', 11);
          tile.append(badge);
        }
        rail.append(tile);
      }
      nodes.delete(row);
      tile.dataset.index = i;
      tile.style.left = `calc(50% + ${(i - start - (visible - 1) / 2) * slot}px)`;
      tile.tabIndex = i === index ? 0 : -1;
      tile.setAttribute('aria-current', String(i === index));
      label(tile, `${i + 1} · ${fileName(row)}`);
    }
    for (const tile of nodes.values()) tile.remove();
    if (restore) focus($('[aria-current="true"]'));
  }
  function preload() {
    if (navigator.connection?.saveData || session.list.length < 2) return;
    const { list, index } = session;
    const next = new Map();
    for (const d of [1, -1]) {
      const row = list[(index + d + list.length) % list.length];
      if (row.type !== 'image' || next.has(row.src)) continue;
      const img = session.cache.get(row.src) || new Image();
      img.fetchPriority = 'low';
      img.decoding = 'async';
      if (!img.src) img.src = row.src;
      next.set(row.src, img);
    }
    session.cache = next;
  }

  function renderTransform() {
    const v = view, z = v.zoom;
    // Use the fitted image bounds, including for portraits on wide screens.
    // The point under the pointer stays fixed when the zoom factor changes.
    const maxX = v.w * (z - 1) / 2;
    const maxY = v.h * (z - 1) / 2;
    v.x = clamp(v.x, -maxX, maxX);
    v.y = clamp(v.y, -maxY, maxY);
    frame.style.transform = `translate3d(${v.x}px,${v.y}px,0) rotate(${v.angle}deg) scale(${z})`;
    screen.classList.toggle('cn-zoomed', z > 1);
    $('[data-reset]').textContent = Math.round(z * 100) + '%';
    $('[data-smaller]').disabled = z <= 1;
    $('[data-larger]').disabled = z >= 6;
  }
  function fit() {
    const v = view;
    const turned = v.angle % 180 !== 0;
    const ratio = turned ? 1 / v.ratio : v.ratio;
    v.w = Math.min(stage.clientWidth, stage.clientHeight * ratio);
    v.h = v.w / ratio;
    frame.style.width = (turned ? v.h : v.w) + 'px';
    frame.style.height = (turned ? v.w : v.h) + 'px';
    renderTransform();
  }
  function zoomAt(next, x, y) {
    const box = stage.getBoundingClientRect();
    const px = x == null ? 0 : x - box.left - box.width / 2;
    const py = y == null ? 0 : y - box.top - box.height / 2;
    const z = clamp(next, 1, 6);
    view.x = px - (px - view.x) * z / view.zoom;
    view.y = py - (py - view.y) * z / view.zoom;
    view.zoom = z;
    renderTransform();
  }
  function scheduleSlide() {
    clearTimeout(session.timer);
    screen.classList.remove('cn-progress');
    if (!session.playing || !view.ready || view.video) return;
    screen.classList.add('cn-progress');
    session.timer = setTimeout(() => step(1), 5000);
  }
  function slideshow(play) {
    session.playing = play && session.list.length > 1;
    const toggle = $('[data-slideshow]');
    label(toggle, session.playing ? '暂停幻灯片' : '播放幻灯片');
    toggle.innerHTML = icon(session.playing ? 'Pause' : 'Play', 18);
    toggle.setAttribute('aria-pressed', String(session.playing));
    if (session.playing && view.video?.paused) playVideo(view);
    scheduleSlide();
  }
  function playVideo(v) {
    v.video.play().catch(error => {
      if (view !== v || error.name === 'AbortError') return;
      if (session.playing) slideshow(false);
      v.video.controls = true;
    });
  }
  function release() {
    const v = view;
    if (!v) return;
    view = null;
    clearTimeout(v.wait);
    clearTimeout(v.click);
    clearTimeout(session.timer);
    screen.classList.remove('cn-progress', 'cn-dragging');
    if (v.video) {
      v.video.pause();
      v.video.removeAttribute('src');
      v.video.load();
    }
    frame.replaceChildren();
  }
  function show(changed = true) {
    release();
    const row = selected();
    const v = view = { ratio:1, zoom:1, angle:0, x:0, y:0, points:new Map() };
    notify('');
    $('[data-wait]').hidden = $('[data-error]').hidden = frame.hidden = true;
    syncDetails();
    fit();
    v.wait = setTimeout(() => { if (view === v) $('[data-wait]').hidden = false }, 280);
    function size(width, height) {
      if (!width || !height) return;
      v.ratio = width / height;
      frame.hidden = false;
      fit();
    }
    function ready(media, width, height) {
      if (view !== v || v.failed || v.ready) return;
      if (!width || !height) { fail(); return }
      v.width = width;
      v.height = height;
      v.ready = true;
      clearTimeout(v.wait);
      $('[data-wait]').hidden = true;
      size(width, height);
      frame.querySelector('.cn-preview')?.remove();
      media.hidden = false;
      if (!v.lit) illuminate(media);
      fillThumbnail(media, width, height);
      updateInfo();
      scheduleSlide();
      preload();
    }
    function fail() {
      if (view !== v) return;
      v.failed = true;
      clearTimeout(v.wait);
      $('[data-wait]').hidden = true;
      if (!v.lit) $('.cn-light .lit')?.classList.remove('lit');
      if (v.video) v.video.hidden = true;
      $('[data-error] span').textContent = v.video ? '视频无法播放' : v.lit ? '原图加载失败，当前为预览图' : '图片加载失败';
      $('[data-error]').hidden = false;
      slideshow(false);
    }
    if (row.thumb && row.thumb !== row.src) {
      const preview = new Image();
      preview.className = 'cn-preview';
      preview.alt = '';
      preview.draggable = false;
      preview.onload = () => {
        if (view !== v || v.ready) return;
        size(preview.naturalWidth, preview.naturalHeight);
        illuminate(preview);
        v.lit = true;
        frame.prepend(preview);
        if (v.failed && !v.video) $('[data-error] span').textContent = '原图加载失败，当前为预览图';
      };
      preview.src = row.thumb;
    }
    if (row.type === 'image') {
      const img = session.cache.get(row.src) || new Image();
      session.cache.delete(row.src);
      img.alt = String(row.item.caption || fileName(row));
      img.draggable = false;
      img.decoding = 'async';
      img.fetchPriority = 'high';
      img.hidden = true;
      frame.append(img);
      img.onerror = fail;
      img.onload = async () => {
        try { await img.decode?.() } catch { /* Some browsers reject decode() on loaded GIFs. */ }
        if (img.naturalWidth) ready(img, img.naturalWidth, img.naturalHeight);
        else fail();
      };
      img.src = row.src;
    } else {
      const video = v.video = document.createElement('video');
      video.setAttribute('aria-label', fileName(row));
      video.playsInline = true;
      video.controls = true;
      video.preload = 'auto';
      video.hidden = true;
      video.onloadedmetadata = () => {
        if (view !== v || v.failed) return;
        size(video.videoWidth, video.videoHeight);
        video.hidden = false;
      };
      video.onloadeddata = video.oncanplay = () => ready(video, video.videoWidth, video.videoHeight);
      // The first encoded frame can be fully black. Sample once more after
      // playback starts, without a background video or a per-frame draw loop.
      video.ontimeupdate = () => {
        if (view !== v || !v.ready || v.lit || video.currentTime < .25) return;
        video.ontimeupdate = null;
        illuminate(video);
        $('.cn-rail [aria-current="true"] canvas')?.remove();
        fillThumbnail(video, v.width, v.height);
      };
      video.onerror = fail;
      video.onended = () => { if (view === v && session.playing) step(1) };
      video.onpause = () => { if (view === v && session.playing && !video.ended) slideshow(false) };
      video.src = row.src;
      frame.append(video);
      playVideo(v);
    }
    if (changed) session.options.onChange?.(row.item);
  }

  function go(index) {
    if (index === session.index) return;
    session.index = index;
    show();
  }
  function step(delta) {
    const count = session.list.length;
    go((session.index + delta % count + count) % count);
  }
  function filter(key) {
    if (session.filter === key) return;
    const before = selected();
    session.list = session.lists[key];
    session.filter = key;
    session.index = Math.max(0, session.list.indexOf(before));
    if (session.list.length === 1) slideshow(false);
    if (selected() === before) syncDetails();
    else show();
  }
  function jump() {
    const item = selected().item, handler = session.options.onJump;
    if (handler) {
      close();
      handler(item);
      return;
    }
    const iframe = document.getElementById('chat-frame');
    if (!iframe || !item.msgId) return;
    const anchor = 'message' + item.msgId;
    const target = iframe.contentDocument?.getElementById(anchor);
    close();
    if (target) {
      const card = target.closest('.message.default') || target;
      if (iframe.contentWindow.scrollToMessage) iframe.contentWindow.scrollToMessage(card);
      else card.scrollIntoView({block:'center'});
    } else {
      // In file: mode the iframe can have an opaque origin. Its own bridge
      // resolves the hash when a merged message is not directly accessible.
      const url = new URL(iframe.src);
      url.hash = anchor;
      iframe.src = url.href;
    }
  }
  const fullscreenElement = () => document.fullscreenElement || document.webkitFullscreenElement;
  const leaveFullscreen = () => (document.exitFullscreen || document.webkitExitFullscreen)?.call(document);
  function syncFullscreen() {
    const active = fullscreenElement() === screen;
    label(full, active ? '退出全屏 (F)' : '进入全屏 (F)');
    full.innerHTML = icon(active ? 'Minimize' : 'Maximize', 19);
    full.setAttribute('aria-pressed', String(active));
    if (view) fit();
  }
  async function toggleFullscreen() {
    if (full.hidden) return;
    try {
      if (fullscreenElement() === screen) await leaveFullscreen();
      else await (screen.requestFullscreen || screen.webkitRequestFullscreen).call(screen);
    } catch {
      if (session) notify('浏览器未允许全屏显示');
    }
  }
  document.addEventListener('fullscreenchange', syncFullscreen);
  document.addEventListener('webkitfullscreenchange', syncFullscreen);
  full.hidden = !(screen.requestFullscreen || screen.webkitRequestFullscreen);

  function layout() {
    // Keep one set of working controls. On smaller screens the detail sheet
    // holds the secondary actions instead of hiding them behind the media.
    for (const node of extra) {
      if (compact.matches) actions.append(node);
      else tools.insertBefore(node, full);
    }
    (compact.matches ? actions : $('.cn-dock')).append(zoom);
    if (view) {
      fit();
      drawRail();
    }
  }
  compact.addEventListener('change', layout);
  const observer = new ResizeObserver(() => {
    if (!view) return;
    fit();
    drawRail();
    if (!caption.classList.contains('expanded')) expandCaption(false);
  });

  function open(items, index = 0, options = {}) {
    if (!Array.isArray(items)) return;
    const lists = { all:[], image:[], video:[] };
    const requested = clamp(Math.trunc(Number(index) || 0), 0, items.length - 1);
    let position = 0;
    // Keep the caller's exact object identity, including duplicate filenames.
    // Invalid entries before the requested item must not shift the selection.
    items.forEach((item, i) => {
      const src = mediaURL(item?.src);
      if (!src) return;
      const type = item.type === 'video' ? 'video' : 'image';
      const row = { item, type, src, thumb:mediaURL(item.thumb, true) };
      if (i < requested) position++;
      lists.all.push(row);
      lists[type].push(row);
    });
    if (!lists.all.length) return;
    if (session) close();
    session = {
      lists, list:lists.all, filter:'all', index:Math.min(position, lists.all.length - 1),
      options:options || {}, previous:document.activeElement, cache:new Map()
    };
    document.body.classList.add('tak-viewing-media');
    modal.showModal();
    layout();
    showInfo(false);
    syncFullscreen();
    focus(screen);
    observer.observe(stage);
    observer.observe(rail);
    session.unsubscribe = window.TAKFavorites?.subscribe?.(() => { if (session) favorite() });
    show();
    if (session) slideshow(options?.autoplay === true);
  }
  function close() {
    if (!session) return;
    const { options, previous, unsubscribe } = session, item = selected().item;
    unsubscribe?.();
    observer.disconnect();
    const fullElement = fullscreenElement();
    if (fullElement && screen.contains(fullElement)) leaveFullscreen()?.catch?.(() => {});
    release();
    session = null;
    notify('');
    modal.close();
    rail.replaceChildren();
    $('.cn-light .lit')?.classList.remove('lit');
    $('[data-download]').removeAttribute('href');
    $('[data-source]').removeAttribute('href');
    document.body.classList.remove('tak-viewing-media');
    if (previous?.isConnected) focus(previous);
    options.onClose?.(item);
  }
  function escape() {
    if (!info.hidden) showInfo(false);
    else if (caption.classList.contains('expanded')) expandCaption(false);
    else if (fullscreenElement() === screen) toggleFullscreen();
    else close();
  }
  modal.addEventListener('cancel', e => { e.preventDefault(); if (session) escape() });
  const commands = {
    close, jump, fullscreen:toggleFullscreen,
    next:() => step(1), prev:() => step(-1),
    retry:() => { focus(screen); show(false) },
    info:() => showInfo(info.hidden), dismiss:() => showInfo(false),
    clear:() => notify(''),
    expand:() => expandCaption(!caption.classList.contains('expanded')),
    slideshow:() => slideshow(!session.playing),
    larger:() => zoomAt(view.zoom + .5), smaller:() => zoomAt(view.zoom - .5),
    reset:() => { view.angle = 0; view.zoom = 1; fit() },
    rotate:() => { view.angle += 90; view.zoom = 1; fit() },
    favorite:() => {
      const saved = session.options.onFavorite(selected().item);
      if (!session) return;
      favorite(saved);
      notify((saved ? '已收藏' : '已取消收藏') + (window.TAKFavorites?.persisted?.() === false ? '，仅在本次浏览有效' : ''));
    }
  };
  screen.addEventListener('click', e => {
    if (!view) return;
    const control = e.target.closest('button, a');
    if (control) {
      const data = control.dataset;
      if (data.index != null) go(Number(data.index));
      else if (data.filter) filter(data.filter);
      else commands[Object.keys(data)[0]]?.();
      return;
    }
    if (e.target.closest('.cn-info, .cn-caption, .cn-rail, .cn-toast, .cn-error')) return;
    if (!info.hidden) { showInfo(false); return }
    if (e.target === screen || e.target === stage) close();
  });
  document.addEventListener('keydown', e => {
    if (!session || e.altKey || e.ctrlKey || e.metaKey || e.isComposing) return;
    const v = view.video;
    if (e.key === 'Tab') {
      const controls = [...screen.querySelectorAll('button:enabled, a[href], video[controls]')]
        .filter(node => node.tabIndex !== -1 && node.getClientRects().length);
      const first = controls[0], last = controls.at(-1);
      if (e.shiftKey ? e.target === first || e.target === screen : e.target === last) {
        e.preventDefault();
        focus(e.shiftKey ? last : first);
      }
      e.stopPropagation();
      return;
    }
    switch (e.key.toLowerCase()) {
      case 'escape': escape(); break;
      case 'arrowleft': case 'arrowright': {
        const dir = e.key === 'ArrowLeft' ? -1 : 1;
        if (v && (e.target === v || v.matches(':hover')) && Number.isFinite(v.duration)) {
          v.currentTime = clamp(v.currentTime + dir * 5, 0, v.duration);
        } else step(dir);
        break;
      }
      case 'home': go(0); break;
      case 'end': go(session.list.length - 1); break;
      case '+': case '=': commands.larger(); break;
      case '-': commands.smaller(); break;
      case '0': commands.reset(); break;
      case 'f': toggleFullscreen(); break;
      case 'i': commands.info(); break;
      case ' ':
        if (e.target.closest('button, a, video')) return;
        if (v) v.paused ? playVideo(view) : v.pause();
        else commands.slideshow();
        break;
      default: return;
    }
    e.preventDefault();
    e.stopPropagation();
  }, true);

  // One pointer model covers pen, mouse and touch. The video control strip
  // keeps native seeking, volume, playback and full-screen interactions.
  const midpoint = (a, b) => ({
    x:(a.x + b.x) / 2, y:(a.y + b.y) / 2, distance:Math.hypot(a.x - b.x, a.y - b.y) || 1
  });
  function pointerDown(e) {
    if (e.button !== 0 || !view || e.target.closest('button:not([data-index]), .cn-error')) return;
    if (e.target === view.video && e.clientY >= view.video.getBoundingClientRect().bottom - 62) return;
    const v = view;
    clearTimeout(v.click);
    const point = {x:e.clientX, y:e.clientY};
    v.points.set(e.pointerId, point);
    if (v.points.size === 1) {
      v.drag = { ...point, panX:v.x, panY:v.y, rail:rail.contains(e.target) };
    } else if (v.points.size === 2 && !v.drag.rail) {
      v.drag.moved = true;
      v.drag.pinch = midpoint(...v.points.values());
    }
  }
  function pointerMove(e) {
    if (!view?.points.has(e.pointerId)) return;
    const v = view, drag = v.drag;
    v.points.set(e.pointerId, { x:e.clientX, y:e.clientY });
    const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
    if (!drag.moved && Math.hypot(dx, dy) < 6) return;
    drag.moved = true;
    if (!screen.hasPointerCapture(e.pointerId)) {
      try { screen.setPointerCapture(e.pointerId) } catch { /* Pointer may already have left the window. */ }
    }
    if (drag.rail) return;
    screen.classList.add('cn-dragging');
    if (v.points.size === 2 && drag.pinch) {
      const center = midpoint(...v.points.values());
      v.x += center.x - drag.pinch.x;
      v.y += center.y - drag.pinch.y;
      zoomAt(v.zoom * center.distance / drag.pinch.distance, center.x, center.y);
      drag.pinch = center;
    } else if (v.zoom > 1) {
      v.x = drag.panX + dx;
      v.y = drag.panY + dy;
      renderTransform();
    }
  }
  let skipClick = false;
  function pointerUp(e) {
    if (!view?.points.delete(e.pointerId)) return;
    const v = view, drag = v.drag;
    if (v.points.size) {
      Object.assign(drag, v.points.values().next().value, { panX:v.x, panY:v.y });
      return;
    }
    screen.classList.remove('cn-dragging');
    if (e.type !== 'pointerup' || !drag.moved) return;
    skipClick = true;
    const dx = e.clientX - drag.x, dy = e.clientY - drag.y;
    if (!drag.pinch && (drag.rail || v.zoom === 1) && Math.abs(dx) > 45 && Math.abs(dx) > Math.abs(dy) * 1.35) {
      step(drag.rail ? -Math.round(dx / 55) : dx < 0 ? 1 : -1);
    }
  }
  screen.addEventListener('pointerdown', () => { skipClick = false }, true);
  stage.addEventListener('pointerdown', pointerDown);
  rail.addEventListener('pointerdown', pointerDown);
  screen.addEventListener('pointermove', pointerMove);
  screen.addEventListener('pointerup', pointerUp);
  screen.addEventListener('pointercancel', pointerUp);
  screen.addEventListener('click', e => {
    if (skipClick && e.detail) {
      skipClick = false;
      e.stopPropagation();
      e.preventDefault();
    }
  }, true);
  frame.addEventListener('click', e => {
    if (e.target.tagName !== 'IMG' || !info.hidden) return;
    const v = view;
    clearTimeout(v.click);
    const toggle = () => zoomAt(v.zoom > 1 ? 1 : 2, e.clientX, e.clientY);
    if (e.pointerType === 'touch' || e.sourceCapabilities?.firesTouchEvents) {
      if (e.timeStamp - v.tap < 320) { toggle(); v.tap = 0 }
      else v.tap = e.timeStamp;
    } else if (e.detail > 1) toggle();
    else v.click = setTimeout(toggle, 240);
  });
  frame.addEventListener('wheel', e => {
    e.preventDefault();
    zoomAt(view.zoom * Math.exp(-clamp(e.deltaY, -160, 160) * .002), e.clientX, e.clientY);
  }, { passive:false });
  rail.addEventListener('wheel', e => {
    e.preventDefault();
    if (e.timeStamp < session.wheelUntil) return;
    session.wheelUntil = e.timeStamp + 140;
    step(Math.sign(Math.abs(e.deltaX) > Math.abs(e.deltaY) ? e.deltaX : e.deltaY));
  }, { passive:false });
  window.TAKLightbox = { open, close, isOpen:() => !!session };
})();
