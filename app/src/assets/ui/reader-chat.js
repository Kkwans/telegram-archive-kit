(() => {
  'use strict';
  const params = new URLSearchParams(location.search);
  if (params.get('reader') !== '1') return;
  const $ = selector => document.querySelector(selector);
  const root = document.documentElement;
  const embedded = parent !== window && params.get('embed') === '1';
  const local = location.protocol === 'file:';
  const path = new URL(document.baseURI).pathname;
  const page = Number(path.match(/messages(\d+)\.html$/i)?.[1]) || 1;
  const settings = {size:innerWidth <= 640 ? 136 : 208, font:16, fit:'cover', dark:false};
  let messages = [], previousID = '', timer = 0;

  // Search the visible owners in page order. Hidden members were given
  // zero-height anchors by tak-bridge and must not become resume targets.
  function visibleMessage() {
    const line = Math.min(126, innerHeight * .45);
    let start = 0, end = messages.length;
    while (start < end) {
      const mid = (start + end) >> 1;
      if (messages[mid].getBoundingClientRect().bottom < line) start = mid + 1;
      else end = mid;
    }
    const msg = messages[start];
    if (msg && msg.getBoundingClientRect().top < innerHeight) return msg;
    const last = messages[start - 1];
    if (last && last.getBoundingClientRect().bottom > 0) return last;
  }
  function send(payload) {
    if (embedded) parent.postMessage(payload, local ? '*' : location.origin);
  }
  function reportPosition() {
    if (!embedded || document.hidden) return;
    const id = visibleMessage()?.id.slice('message'.length);
    if (!id || id === previousID) return;
    previousID = id;
    send({type:'tak-reader-position', page, msg:id});
  }
  function schedulePosition() {
    clearTimeout(timer);
    timer = setTimeout(reportPosition, 180);
  }
  function apply(value) {
    if (!value || typeof value !== 'object') return;
    const bound = (n, min, max, fallback) => Number.isFinite(n) ? Math.min(max, Math.max(min, n)) : fallback;
    const size = bound(value.size, 84, 400, settings.size);
    const font = bound(value.font, 13, 23, settings.font);
    const moving = size !== settings.size || font !== settings.font;
    const anchor = moving && scrollY > 0 && visibleMessage();
    const top = anchor && anchor.getBoundingClientRect().top;
    settings.size = size;
    settings.font = font;
    if (typeof value.dark === 'boolean') settings.dark = value.dark;
    if (['cover','contain'].includes(value.fit)) settings.fit = value.fit;
    root.dataset.readerMode = settings.dark ? 'dark' : 'light';
    root.style.setProperty('--reader-size', size + 'px');
    root.style.setProperty('--reader-font', font + 'px');
    root.style.setProperty('--reader-fit', settings.fit);
    if (anchor) {
      const diff = anchor.getBoundingClientRect().top - top;
      if (Math.abs(diff) > .5) window.scrollBy({top:diff, behavior:'instant'});
    }
  }

  let initial;
  try { initial = JSON.parse(localStorage.getItem('tak-reader-settings-v1')) } catch {}
  apply(initial || settings);
  window.addEventListener('message', event => {
    if (!embedded || event.source !== parent) return;
    if (event.origin !== location.origin && !(local && event.origin === 'null')) return;
    if (event.data?.type === 'tak-reader-settings') apply(event.data);
  });

  // Native fragment links work for local replies. Resolve other replies
  // against the actual visual page map, including strict album aliases.
  function resolveReplies() {
    if (!Array.isArray(window.__TAK_SEARCH__)) return;
    const pending = new Map();
    for (const link of document.querySelectorAll('.history .reply_to a[href^="#message"]')) {
      const fragment = link.getAttribute('href').slice(1);
      if (document.getElementById(fragment)) continue;
      const id = fragment.slice('message'.length);
      if (!pending.has(id)) pending.set(id, []);
      pending.get(id).push(link);
    }
    if (!pending.size) return;
    const prefix = params.get('mode') === 'original' ? 'strict-' : '';
    const query = new URLSearchParams(params);
    query.delete('date');
    for (const row of window.__TAK_SEARCH__) {
      const id = String(row?.ID);
      if (!pending.has(id) || !Number.isInteger(row.Page) || row.Page < 1) continue;
      const target = prefix + 'messages' + (row.Page > 1 ? row.Page : '') + '.html?' + query + '#message' + encodeURIComponent(id);
      for (const link of pending.get(id)) link.setAttribute('href', target);
      pending.delete(id);
      if (!pending.size) break;
    }
  }

  function formatDates() {
    const weekday = new Intl.DateTimeFormat('zh-CN', {weekday:'long'});
    for (const date of document.querySelectorAll('.history .service > .body[data-date]')) {
      const value = date.dataset.date;
      if (!/^\d{4}-\d{2}-\d{2}$/.test(value)) continue;
      const d = new Date(value + 'T12:00:00');
      if (isNaN(d)) continue;
      const time = document.createElement('time');
      time.dateTime = value;
      time.textContent = `${d.getFullYear()} 年 ${d.getMonth() + 1} 月 ${d.getDate()} 日`;
      const day = document.createElement('span');
      day.textContent = weekday.format(d);
      date.replaceChildren(time, day);
    }
  }

  function bindNavigation() {
    const buttons = [
      ['.date-nav-toggle', 'CalendarDays', '按日期浏览本页'],
      ['.category-nav-toggle', 'Tags', '按标签浏览本页'],
      ['.tak-search-trigger:not(.tak-focus-trigger)', 'Search', '搜索全部消息（/）'],
      ['.tak-jump-top', 'ArrowUp', '返回顶部'],
      ['.tak-jump-bottom', 'ArrowDown', '跳至底部'],
      ['.category-modal-close', null, '关闭标签导航'],
      ['.category-messages-close', null, '关闭标签消息']
    ];
    for (const [selector, symbol, title] of buttons) {
      const button = $(selector);
      if (!button) continue;
      const icon = symbol && window.takIcon?.(symbol, 18);
      if (icon) button.innerHTML = icon;
      button.title = title;
      button.setAttribute('aria-label', title);
    }
    for (const control of document.querySelectorAll('.scroll-buttons .scroll-btn')) {
      const sync = () => { control.disabled = control.dataset.takUnavailable === 'true' };
      new MutationObserver(sync).observe(control, {attributes:true, attributeFilter:['data-tak-unavailable']});
      sync();
    }
    if ($('.date-nav-header')) $('.date-nav-header').textContent = '本页日期';
    function accessible(node) {
      node.setAttribute('role','button');
      node.tabIndex = 0;
    }
    for (const node of document.querySelectorAll('.date-nav-toggle, .category-nav-toggle, .year-header, .date-item, .category-item, .history .hashtag-link, .history .spoiler')) {
      accessible(node);
      if (node.classList.contains('spoiler')) {
        node.title = '显示或隐藏剧透内容';
        node.setAttribute('aria-expanded', 'false');
      }
    }
    const tagged = $('.category-messages-list');
    if (tagged) new MutationObserver(records => {
      for (const record of records) {
        for (const node of record.addedNodes) if (node.nodeType === 1 && node.matches('.category-message-item')) accessible(node);
      }
    }).observe(tagged, {childList:true});
    document.addEventListener('click', e => {
      const spoiler = e.target.closest('.history .spoiler');
      if (!spoiler) return;
      const visible = spoiler.getAttribute('aria-expanded') === 'true';
      if (visible && e.target.closest('a')) return;
      e.preventDefault();
      spoiler.setAttribute('aria-expanded', String(!visible));
    });
    document.addEventListener('keydown', e => {
      if (e.defaultPrevented || e.isComposing) return;
      if ((e.key === 'Enter' || e.key === ' ') && e.target.matches('[role=button]')) {
        e.preventDefault();
        e.target.click();
      }
      if (e.key === 'Tab') {
        const panel = $('.tak-search-modal.open .tak-search-panel') || $('#category-navigation.active .category-nav-modal');
        if (!panel) return;
        const stops = [...panel.querySelectorAll('button,input,[tabindex="0"]')].filter(el => el.getClientRects().length);
        const first = stops[0], last = stops.at(-1);
        if (first && (!panel.contains(e.target) || e.target === (e.shiftKey ? first : last))) {
          e.preventDefault();
          (e.shiftKey ? last : first).focus();
        }
      }
    });
    document.addEventListener('focusin', e => {
      if (e.target.matches('.tak-page-portal a[role="option"]')) e.target.scrollIntoView({block:'nearest'});
    });
  }

  function start() {
    const history = $('.history');
    if (history && !history.querySelector('.message')) {
      const empty = document.createElement('p');
      empty.className = 'reader-empty';
      empty.textContent = '本页暂无消息';
      history.prepend(empty);
    }
    formatDates();
    resolveReplies();
    bindNavigation();
    if (!embedded) return;
    messages = [...document.querySelectorAll('.history > .message.default[id^="message"]')].filter(m => m.style.display !== 'none');
    send({type:'tak-reader-ready'});
    window.addEventListener('scroll', schedulePosition, {passive:true});
    window.addEventListener('resize', schedulePosition);
    window.addEventListener('pagehide', reportPosition);
    document.addEventListener('visibilitychange', schedulePosition);
    // Let tak-bridge finish its initial date/message jump before recording a position.
    timer = setTimeout(reportPosition, location.hash || params.has('date') ? 900 : 250);
  }
  if ($('.tak-search-trigger') || document.readyState === 'complete') start();
  else document.addEventListener('DOMContentLoaded', start, {once:true});
})();
