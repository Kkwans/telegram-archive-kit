(()=>{'use strict';
const LIB=window.__TAK_LIBRARY__||{chats:[]};
const displayName=c=>c.display_name||c.name;
const $=(s,r=document)=>r.querySelector(s),$$=(s,r=document)=>[...r.querySelectorAll(s)];
const esc=s=>String(s??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const fmt=n=>new Intl.NumberFormat('zh-CN').format(Number(n||0));
const fmtDate=v=>{if(!v)return'—';const d=new Date(v);return isNaN(d)?'—':new Intl.DateTimeFormat('zh-CN',{year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit'}).format(d)};
const fmtTS=v=>v?fmtDate(Number(v)*1000):'—';
const icons={
  home:'<svg viewBox="0 0 24 24"><path d="m4 11 8-7 8 7v9H4Z"/></svg>',
  panelOpen:'<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M9 4v16M14 9l3 3-3 3"/></svg>',
  panelClose:'<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M9 4v16m7-11-3 3 3 3"/></svg>', 
  focus:'<svg viewBox="0 0 24 24"><path d="M8 3H3v5M16 3h5v5M8 21H3v-5M16 21h5v-5"/></svg>',
  external:'<svg viewBox="0 0 24 24"><path d="M14 4h6v6M20 4l-9 9"/><path d="M19 13v6H5V5h6"/></svg>',
  info:'<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="10"/><path d="M12 16v-4M12 8h.01" stroke-linecap="round" stroke-linejoin="round"/></svg>',
  calendar:'<svg viewBox="0 0 24 24"><rect x="3" y="5" width="18" height="16" rx="2"/><path d="M7 3v4M17 3v4M3 10h18"/></svg>',
  media:'<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/></svg>',
  menu:'<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h16M4 12h16M4 17h16"/></svg>',
  search:'<svg viewBox="0 0 24 24"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>'
};
const plane=()=>'<img class="brand-app-icon" src="favicon.ico" width="38" height="38" alt="" aria-hidden="true">';
let mergeMenuAbort=null;
let mediaSortMenuAbort=null;
let themeMenuAbort=null;
const TAK_THEME_LIST=[
 {id:'classic',name:'经典版',file:'index.html',desc:'Prism Archive 原版布局'},
 {id:'reader',name:'映序',file:'reader.html',desc:'完整时间线与媒体索引'},
 {id:'gallery',name:'拾光',file:'gallery.html',desc:'专注照片与视频浏览'}
];
function availableThemes(){
 const raw=Array.isArray(window.__TAK_THEMES__)?window.__TAK_THEMES__:['classic'];
 const set=new Set(raw);
 return TAK_THEME_LIST.filter(t=>set.has(t.id));
}
function themeSwitchHref(file){
 return state.chat?`${file}#chat=${encodeURIComponent(state.chat)}`:file;
}
function bindThemeSwitch(){
 if(themeMenuAbort){themeMenuAbort.abort();themeMenuAbort=null}
 document.querySelectorAll('body>.tak-theme-portal').forEach(n=>n.remove());
 const host=$('[data-theme-switch]');if(!host)return;
 const themes=availableThemes();
 if(themes.length<2){host.innerHTML='';host.hidden=true;return}
 host.hidden=false;
 host.innerHTML=`<div class="theme-switch-control" data-theme-control><button type="button" class="theme-switch-picker" data-theme-trigger aria-haspopup="menu" aria-expanded="false" aria-label="切换档案库网页版本" title="切换网页版本（经典版 / 映序 / 拾光）"><svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="18" height="16" rx="2.5"/><path d="M9 4v16"/></svg><span>经典版</span><svg class="tak-chevron" viewBox="0 0 24 24" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></button><div class="theme-switch-options" data-theme-options role="menu" aria-label="切换网页版本" hidden><div class="theme-switch-head">切换网页版本</div>${themes.map(t=>t.id==='classic'?`<button type="button" role="menuitemradio" aria-checked="true" class="is-current" disabled><b>${esc(t.name)}</b><small>${esc(t.desc)}</small><span class="theme-switch-check" aria-hidden="true">✓</span></button>`:`<a role="menuitem" href="${esc(themeSwitchHref(t.file))}" data-theme-link="${esc(t.file)}"><b>${esc(t.name)}</b><small>${esc(t.desc)}</small><span class="theme-switch-arrow" aria-hidden="true">↗</span></a>`).join('')}</div></div>`;
 const control=$('[data-theme-control]',host),trigger=$('[data-theme-trigger]',host),options=$('[data-theme-options]',host);
 if(!control||!trigger||!options)return;
 const events=new AbortController();themeMenuAbort=events;
 const close=()=>{options.hidden=true;options.classList.remove('tak-theme-portal');trigger.setAttribute('aria-expanded','false');if(options.parentNode!==control)control.appendChild(options)};
 const position=()=>{
  const rect=trigger.getBoundingClientRect(),w=236;
  options.style.width=w+'px';
  options.style.left=Math.max(8,Math.min(innerWidth-w-8,rect.right-w))+'px';
  const h=Math.min(options.scrollHeight||210,innerHeight*.68);
  options.style.top=(innerHeight-rect.bottom>=h+10?rect.bottom+7:Math.max(8,rect.top-h-7))+'px';
 };
 const open=()=>{
  $$('[data-theme-link]',options).forEach(a=>a.setAttribute('href',themeSwitchHref(a.dataset.themeLink)));
  document.body.appendChild(options);options.classList.add('tak-theme-portal');options.hidden=false;position();trigger.setAttribute('aria-expanded','true');
  options.querySelector('a')?.focus({preventScroll:true});
 };
 trigger.addEventListener('click',()=>options.hidden?open():close(),{signal:events.signal});
 options.addEventListener('keydown',e=>{if(e.key==='Escape'){e.preventDefault();close();trigger.focus()}},{signal:events.signal});
 const outside=e=>{if(!options.hidden&&!control.contains(e.target)&&!options.contains(e.target))close()};
 document.addEventListener('pointerdown',outside,{capture:true,signal:events.signal});
 document.addEventListener('focusin',outside,{signal:events.signal});
 window.addEventListener('blur',close,{signal:events.signal});
 window.addEventListener('resize',()=>{if(!options.hidden)position()},{signal:events.signal});
 window.addEventListener('scroll',e=>{if(!options.hidden&&!options.contains(e.target))close()},{capture:true,signal:events.signal});
}
const homeSortFields=[['updated_at','更新时间'],['imported_at','创建时间'],['last_ts','最新消息'],['messages','消息数量'],['media_files','媒体数量']];
const homeSortDefaults={field:'updated_at',direction:'desc'};
const homeSort={...homeSortDefaults};
try{const saved=JSON.parse(localStorage.getItem('tak-home-sort')||'{}');if(homeSortFields.some(([id])=>id===saved.field))homeSort.field=saved.field;if(['asc','desc'].includes(saved.direction))homeSort.direction=saved.direction}catch{}
function sortedHomeChats(){
 const list=filteredChats().filter(c=>state.homeGroup==='*'||(c.group_id||'')===state.homeGroup).map((chat,index)=>({chat,index}));
 const key=homeSort.field,mult=homeSort.direction==='asc'?1:-1;
 function value(chat){if(key==='updated_at'||key==='imported_at'){
   const stamp=Date.parse(chat[key]||'');return Number.isFinite(stamp)?stamp:null;
  }if(key==='last_ts'){const stamp=Number(chat.last_ts);return chat.last_ts!=null&&Number.isFinite(stamp)&&stamp>0?stamp:null}
  const n=Number(chat[key]);return Number.isFinite(n)?n:null}
 list.sort((a,b)=>{const x=value(a.chat),y=value(b.chat);if(x===null||y===null){if(x===null&&y===null)return a.index-b.index;return x===null?1:-1}return x===y?a.index-b.index:(x-y)*mult});
 return list.map(({chat})=>chat);
}
function persistHomeSort(){try{localStorage.setItem('tak-home-sort',JSON.stringify(homeSort))}catch{}}
function changeHomeSort(field,direction){if(homeSortFields.some(([id])=>id===field))homeSort.field=field;if(['asc','desc'].includes(direction))homeSort.direction=direction;persistHomeSort();if(!current())renderMain()}
function homeSortControls(){const label=homeSortFields.find(([id])=>id===homeSort.field)?.[1]||'更新时间',dir=homeSort.direction==='desc'?'降序':'升序',groups=LIB.groups||[];return `<div class="home-sort" data-home-sort-root>${groups.length?`<select class="home-group-filter" data-home-group aria-label="筛选聊天分组"><option value="*">全部分组</option><option value="" ${state.homeGroup===''?'selected':''}>未分组</option>${groups.map(g=>`<option value="${esc(g.id)}" ${state.homeGroup===g.id?'selected':''}>${esc(g.name)}</option>`).join('')}</select>`:''}<div class="home-sort-picker-wrap"><button type="button" class="home-sort-picker" data-home-sort-picker aria-label="选择聊天排序字段" aria-haspopup="listbox" aria-expanded="false"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h10M4 12h8M4 17h6"/></svg><span>${label}</span><svg class="home-sort-chevron" viewBox="0 0 24 24" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></button><div class="home-sort-menu" role="listbox" aria-label="聊天排序字段" hidden>${homeSortFields.map(([id,text])=>`<button type="button" role="option" data-home-sort-field="${id}" aria-selected="${id===homeSort.field}">${text}${id===homeSort.field?'<span aria-hidden="true">✓</span>':''}</button>`).join('')}</div></div><button type="button" data-home-sort-direction class="home-sort-direction" aria-label="切换排序方向，当前${dir}" title="当前${dir} · 点击切换">${homeSort.direction==='desc'?'<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h12M4 12h8M4 17h4M19 5v14m-4-4 4 4 4-4"/></svg>':'<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h4M4 12h8M4 17h12M19 19V5m-4 4 4-4 4 4"/></svg>'}</button></div>`}
function bindHomeSort(){
 const root=$('[data-home-sort-root]');if(!root)return;
 const picker=$('[data-home-sort-picker]',root),menu=$('.home-sort-menu',root),items=$$('[data-home-sort-field]',root);
  $('[data-home-group]',root)?.addEventListener('change',event=>{state.homeGroup=event.target.value;renderMain()});
 const close=()=>{menu.hidden=true;picker.setAttribute('aria-expanded','false')};
 const open=()=>{menu.hidden=false;picker.setAttribute('aria-expanded','true')};
 picker.addEventListener('click',()=>menu.hidden?open():close());
 items.forEach(btn=>btn.addEventListener('click',()=>changeHomeSort(btn.dataset.homeSortField,homeSort.direction)));
 $('[data-home-sort-direction]',root)?.addEventListener('click',()=>changeHomeSort(homeSort.field,homeSort.direction==='desc'?'asc':'desc'));
 menu.addEventListener('keydown',event=>{const i=items.indexOf(document.activeElement);if(event.key==='Escape'){event.preventDefault();close();picker.focus()}else if(['ArrowDown','ArrowUp','Home','End'].includes(event.key)){event.preventDefault();const next=event.key==='Home'?0:event.key==='End'?items.length-1:event.key==='ArrowDown'?(i+1+items.length)%items.length:(i-1+items.length)%items.length;items[next]?.focus()}else if(event.key==='Enter'||event.key===' '){event.preventDefault();document.activeElement?.click()}});
 // One delegated listener for the lifetime of the page. Re-rendering the home
 // is frequent during filtering; document listeners must not accumulate.
}

const state={chat:'',q:'',collapsed:true,collapsedGroups:new Set(),homeGroup:'*',focus:false,mobile:false,hintTimer:0,merge:'classic',page:1,pageItems:0,anchor:'',dateTarget:'',dates:[],dateCache:{},dateLoading:false,mediaCache:{},mediaTab:'all',mediaSort:'newest',mediaSize:'md',mediaQuery:'',mediaPage:1,mediaMissing:false};
try{const ms=localStorage.getItem('tak-web-media-sort');if(['newest','oldest','size-desc','size-asc','duration-desc','duration-asc','name-asc','name-desc'].includes(ms))state.mediaSort=ms;const mz=localStorage.getItem('tak-web-media-size');if(['sm','md','lg'].includes(mz))state.mediaSize=mz}catch{}
try{state.merge=localStorage.getItem('tak-merge-mode')||(localStorage.getItem('tak-merge-messages')==='0'?'original':'classic')}catch{}
if(state.merge==='none')state.merge='original';if(!['classic','original','reconstructed','minute','sender','media'].includes(state.merge))state.merge='classic';
function avatarStyle(seed){let h=0;for(const c of String(seed||''))h=(h*31+c.charCodeAt(0))>>>0;const p=[['#5aaef5','#667eea'],['#667eea','#946ae8'],['#38ad98','#558de7'],['#df8b5b','#d5698e']][h%4];return`--a:${p[0]};--b:${p[1]}`}
function letters(name){const a=[...String(name||'TG').trim()];return esc((a[0]||'T')+(a[1]||''))}
function generatorLabel(){return String(LIB.generator||'1.1').replace(/^TelegramArchiveKit\//,'')}
function parseHash(){try{return new URLSearchParams(location.hash.replace(/^#/,'')).get('chat')||''}catch{return''}}
function current(){return LIB.chats.find(c=>c.slug===state.chat)||null}
function filteredChats(){const q=state.q.trim().toLowerCase();return LIB.chats.filter(c=>!q||`${displayName(c)} ${c.name} ${c.id||''} ${c.type||''}`.toLowerCase().includes(q))}
function setHash(slug){const p=new URLSearchParams();if(slug)p.set('chat',slug);const h='#'+p.toString();try{history.replaceState(null,'',h)}catch{if(location.hash!==h)location.hash=h}}
function remember(slug){try{localStorage.setItem('tak-last-chat',slug)}catch{}}
function chatRow(c){const active=c.slug===state.chat,missing=Number(c.missing||0),name=displayName(c);return`<button class="chat ${active?'active':''}" data-chat="${esc(c.slug)}" aria-current="${active?'page':'false'}" title="${esc(name)}"><span class="avatar" style="${avatarStyle(c.id||c.name)}">${letters(name)}</span><span class="chat-copy"><span class="chat-name">${esc(name)}</span><span class="chat-meta ${missing?'chat-warn':''}">${fmt(c.messages)} 条消息 · ${fmt(c.media_files)} 媒体${missing?` · 缺 ${fmt(missing)}`:''}</span></span></button>`}
function mobileArchiveStats(c){
 const n=key=>Math.max(0,Number(c[key])||0);
 const stats=[['messages','消息'],['images','图片'],['videos','视频']];
 if(n('audio'))stats.push(['audio','音频']);
 if(n('files'))stats.push(['files','文件']);
 const other=Math.max(0,n('media_files')-n('images')-n('videos')-n('audio')-n('files'));
 const parts=stats.map(([key,label])=>`<span><b>${fmt(n(key))}</b> ${label}</span>`);
 if(other)parts.push(`<span><b>${fmt(other)}</b> 其他媒体</span>`);
 parts.push(`<span><b>${n('pages')?fmt(n('pages')):'—'}</b> 页</span>`);
 if(n('missing'))parts.push(`<span class="chat-warn"><b>${fmt(n('missing'))}</b> 缺失</span>`);
 return parts.join('');
}
function homeMarkup(){const rows=sortedHomeChats();return`<div class="home"><div class="home-head"><div class="home-head-copy"><div class="home-kicker">Telegram Archive Library</div><div class="home-title">聊天档案</div></div>${homeSortControls()}</div>${rows.length?`<div class="home-grid">${rows.map(c=>`<button class="home-card" data-chat="${esc(c.slug)}"><div class="home-card-top"><span class="avatar" style="${avatarStyle(c.id||c.name)}">${letters(displayName(c))}</span><span><h3>${esc(displayName(c))}</h3><p>${esc(c.type||'Telegram chat')}</p></span></div><div class="home-stats home-stats-desktop"><span><b>${fmt(c.messages)}</b> 消息</span><span><b>${fmt(c.media_files)}</b> 媒体</span><span><b>${c.pages>0?fmt(c.pages):'—'}</b> 页</span>${c.missing?`<span class="chat-warn"><b>${fmt(c.missing)}</b> 缺失</span>`:''}<span><b>${fmt(c.images)}</b> 图片</span><span><b>${fmt(c.videos)}</b> 视频</span>${c.official_exports?`<span><b>${fmt(c.official_exports)}</b> 官方导出</span>`:''}</div><div class="home-stats home-stats-mobile">${mobileArchiveStats(c)}</div><div class="home-card-timeline"><span>创建时间 <b>${fmtDate(c.imported_at)}</b></span><span>更新时间 <b>${fmtDate(c.updated_at)}</b></span><span>最新消息 <b>${fmtTS(c.last_ts)}</b></span></div></button>`).join('')}</div>`:`<div class="empty">${LIB.chats.length?'没有匹配的聊天。':'暂无聊天。请回到 TelegramArchiveKit 导入聊天记录。'}</div>`}</div>`}

function appMarkup(){return`<div class="shell sidebar-collapsed"><aside class="sidebar"><div class="brand"><button class="brand-logo" data-home title="档案库首页" aria-label="档案库首页">${plane()}</button><div class="brand-copy"><div class="brand-title">Prism Archive</div><div class="brand-sub">Telegram 离线档案库</div></div></div><div class="side-search"><div class="searchbox">${icons.search}<input data-chat-search placeholder="搜索聊天…" autocomplete="off"></div></div><div class="side-label">全部聊天 · <span data-chat-count>${fmt(LIB.chats.length)}</span></div><div class="chat-list" data-chat-list></div><div class="side-foot"><button class="collapse-btn" data-side title="收起 / 展开侧边栏">${icons.panelOpen}<span class="collapse-label">展开侧边栏</span></button><span class="library-version">TAK ${esc(generatorLabel())}</span></div></aside><header class="topbar"><button class="iconbtn mobile-menu" data-mobile-menu type="button" title="打开聊天列表" aria-label="打开聊天列表">${icons.panelOpen}</button><div class="current" data-current></div><div class="top-actions" data-chat-actions></div><div class="theme-switch-slot" data-theme-switch hidden></div><button class="iconbtn desktop-focus" data-focus title="沉浸阅读（Esc 退出）" aria-label="沉浸阅读">${icons.focus}</button></header><main class="main" data-main></main><div class="focus-hint" data-focus-hint>沉浸阅读 · 按 Esc 退出</div><div class="mobile-overlay" data-overlay></div><div class="modal" data-date-modal><div class="modal-card date-card"><div class="modal-head"><div class="modal-title">全库日期导航</div><button class="modal-close" data-date-close aria-label="关闭">×</button></div><div class="date-list" data-date-list></div></div></div><div class="modal" data-media-modal><div class="modal-card media-modal-card"><div class="modal-head"><div class="modal-title" data-media-title>媒体库</div><button class="modal-close" data-media-close aria-label="关闭">×</button></div><div class="web-media-bar" data-media-bar></div><div class="web-media-body" data-media-body></div><div class="web-media-pager" data-media-pager></div></div></div><div class="modal" data-detail-modal><div class="modal-card"><div class="modal-head"><div class="modal-title" data-detail-title>档案信息</div><button class="modal-close" data-detail-close aria-label="关闭">×</button></div><div class="details" data-detail-body></div></div></div></div>`}
function renderChatList(){
 const list=$('[data-chat-list]');if(!list)return;
 const rows=filteredChats(),groups=LIB.groups||[];
 if(!groups.length){list.innerHTML=rows.map(chatRow).join('')||'<div class="chat-empty">没有匹配的聊天</div>'}
 else{
  const known=new Set(groups.map(g=>g.id));
  const sections=[...groups.map(g=>({id:g.id,name:g.name,chats:rows.filter(c=>c.group_id===g.id)})),{id:'',name:'未分组',chats:rows.filter(c=>!c.group_id||!known.has(c.group_id))}];
  list.innerHTML=(rows.length||!state.q.trim())?sections.filter(g=>g.id||g.chats.length).map(g=>`<div class="web-chat-group"><button class="web-chat-group-head" data-group-toggle="${esc(g.id)}" aria-label="分组 ${esc(g.name)}" title="${esc(g.name)}" aria-expanded="${!state.collapsedGroups.has(g.id)}"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="m9 6 6 6-6 6"/></svg><span>${esc(g.name)}</span><small>${fmt(g.chats.length)}</small></button>${state.collapsedGroups.has(g.id)?'':g.chats.map(chatRow).join('')}</div>`).join(''):'<div class="chat-empty">没有匹配的聊天</div>';
  $$('[data-group-toggle]',list).forEach(b=>b.addEventListener('click',()=>{const id=b.dataset.groupToggle;state.collapsedGroups.has(id)?state.collapsedGroups.delete(id):state.collapsedGroups.add(id);renderChatList()}));
 }
 $$('[data-chat]',list).forEach(b=>b.addEventListener('click',()=>selectChat(b.dataset.chat)));
}
function detailMarkup(c){return`<div class="detail-grid">${c.display_name?`<div class="detail-item"><span>原始聊天名称</span><b>${esc(c.name)}</b></div>`:''}<div class="detail-item"><span>Chat ID</span><b>${esc(c.id||'未记录（仅官方 HTML）')}</b></div><div class="detail-item"><span>工作区目录</span><b>${esc(c.folder_name||c.slug)}</b></div><div class="detail-item"><span>消息</span><b>${fmt(c.messages)}</b></div><div class="detail-item"><span>媒体文件</span><b>${fmt(c.media_files)}${c.missing?` · 缺 ${fmt(c.missing)}`:''}</b></div><div class="detail-item"><span>图片 / 视频</span><b>${fmt(c.images||0)} / ${fmt(c.videos||0)}</b></div><div class="detail-item"><span>音频 / 文件</span><b>${fmt(c.audio||0)} / ${fmt(c.files||0)}</b></div><div class="detail-item"><span>最早消息</span><b>${fmtTS(c.first_ts)}</b></div><div class="detail-item"><span>最新消息</span><b>${fmtTS(c.last_ts)}</b></div><div class="detail-item"><span>首次纳入 Library</span><b>${fmtDate(c.imported_at)}</b></div><div class="detail-item"><span>最近更新</span><b>${fmtDate(c.updated_at)}</b></div><div class="detail-item"><span>官方 ChatExport</span><b>${fmt(c.official_exports||0)} 份</b></div><div class="detail-item"><span>生成器</span><b>TelegramArchiveKit ${esc(generatorLabel())}</b></div></div>`}
function openDetails(){const c=current();if(!c)return;const modal=$('[data-detail-modal]'),body=$('[data-detail-body]');body.innerHTML=detailMarkup(c);const title=$('[data-detail-title]');if(title)title.innerHTML=`<span class="avatar detail-head-avatar" style="${avatarStyle(c.id||c.name)}">${letters(displayName(c))}</span><span class="detail-head-name">${esc(displayName(c))}<small>${esc(c.type||'Telegram chat')}</small></span>`;modal.classList.add('open')}
function closeDetails(){$('[data-detail-modal]')?.classList.remove('open')}
function changeMerge(mode){
  state.merge=['classic','original','reconstructed','minute','sender','media'].includes(mode)?mode:'classic';
  try{localStorage.setItem('tak-merge-mode',state.merge);localStorage.setItem('tak-merge-messages',['original','reconstructed'].includes(state.merge)?'0':'1')}catch{}
  renderHeader();renderMain();
}
function closeDates(){$('[data-date-modal]')?.classList.remove('open')}
function previewURL(c,src){if(!src)return'';if(/^file:\/\//i.test(src))return src;return `chats/${encodeURIComponent(c.slug)}/${src.split('/').map(encodeURIComponent).join('/')}`}
function renderDates(){
 const c=current(),host=$('[data-date-list]'),summary=$('[data-date-summary]');if(!c||!host)return;
 const rows=state.dateCache[c.slug]||[];
 if(summary)summary.textContent='';
 host.innerHTML=rows.length?rows.map((r,i)=>`<button class="date-row" data-date-i="${i}" title="前往 ${esc(r.date)}"><span class="date-preview">${r.preview?`<img class="date-preview" loading="lazy" alt="" src="${esc(previewURL(c,r.preview))}">`:'◷'}</span><span class="date-row-main"><b>${esc(r.date)}</b><small>第 ${fmt(r.page)} 页 · 消息 #${esc(r.id)}</small></span><span class="date-count">${fmt(r.count)} 条</span></button>`).join(''):'<p class="empty">没有可以导航的日期</p>';
 $$('[data-date-i]',host).forEach(b=>b.onclick=()=>{const r=rows[Number(b.dataset.dateI)];if(!r)return;state.page=Number(r.page)||1;state.anchor='';state.dateTarget=r.date;closeDates();renderMain()});
}
function closeMediaSortMenu(){
 if(mediaSortMenuAbort){mediaSortMenuAbort.abort();mediaSortMenuAbort=null}
 document.querySelectorAll('body>.web-media-sort-portal').forEach(n=>n.remove());
 $('[data-msort-trigger]')?.setAttribute('aria-expanded','false');
}
function closeMedia(){closeMediaSortMenu();$('[data-media-modal]')?.classList.remove('open')}
const fmtBytes=n=>{const v=Number(n||0);if(!v)return'—';const u=['B','KB','MB','GB','TB'];let i=0,x=v;while(x>=1024&&i<u.length-1){x/=1024;i++}return`${x>=100||i===0?Math.round(x):x.toFixed(1)} ${u[i]}`};
const fmtDur=s=>{const v=Math.max(0,Math.round(Number(s||0)));if(!v)return'';const h=Math.floor(v/3600),m=Math.floor((v%3600)/60),r=v%60,p=x=>String(x).padStart(2,'0');return h>0?`${h}:${p(m)}:${p(r)}`:`${p(m)}:${p(r)}`};
function jumpToMessage(page,msgId){
 state.page=Number(page)||1;state.dateTarget='';state.anchor=msgId?`message${msgId}`:'';
 closeMedia();renderMain();
}
function sortedWebMedia(items){
 const list=[...items];
 const timeKey=x=>Number(x.ts)||Number(x.id)||0;
 const idKey=x=>Number(x.id)||0;
 const cmpNewest=(a,b)=>{const dt=timeKey(b)-timeKey(a);if(dt)return dt;const di=idKey(b)-idKey(a);if(di)return di;return String(b.name||'').localeCompare(String(a.name||''))};
 list.sort((a,b)=>{
  switch(state.mediaSort){
   case'oldest':return cmpNewest(b,a);
   case'size-desc':{const d=(Number(b.size)||0)-(Number(a.size)||0);if(d)return d;break}
   case'size-asc':{const d=(Number(a.size)||0)-(Number(b.size)||0);if(d)return d;break}
   case'duration-desc':{
    const ah=(Number(a.dur)||0)>0,bh=(Number(b.dur)||0)>0;
    if(ah!==bh)return ah?-1:1;
    const d=(Number(b.dur)||0)-(Number(a.dur)||0);if(d)return d;break
   }
   case'duration-asc':{
    const ah=(Number(a.dur)||0)>0,bh=(Number(b.dur)||0)>0;
    if(ah!==bh)return ah?-1:1;
    const d=(Number(a.dur)||0)-(Number(b.dur)||0);if(d)return d;break
   }
   case'name-asc':{const d=String(a.name||'').toLowerCase().localeCompare(String(b.name||'').toLowerCase(),'zh-CN',{numeric:true});if(d)return d;break}
   case'name-desc':{const d=String(b.name||'').toLowerCase().localeCompare(String(a.name||'').toLowerCase(),'zh-CN',{numeric:true});if(d)return d;break}
  }
  return cmpNewest(a,b);
 });
 return list;
}
function renderMediaModal(){
 const c=current(),bar=$('[data-media-bar]'),body=$('[data-media-body]'),pager=$('[data-media-pager]'),title=$('[data-media-title]');
 if(!c||!bar||!body||!pager)return;
 closeMediaSortMenu();
 const raw=state.mediaCache[c.slug];
 const counts={all:Array.isArray(raw)?raw.length:0,image:0,video:0,audio:0,file:0};
 if(Array.isArray(raw)){for(const x of raw){if(counts[x.kind]!==undefined)counts[x.kind]++;else counts.file++}}
 if(title){
  const sub=Array.isArray(raw)
   ?`媒体库 · 共 ${fmt(counts.all)} 项${counts.image||counts.video?`（${fmt(counts.image)} 图 · ${fmt(counts.video)} 视频）`:''}`
   :state.mediaMissing?'媒体库 · 未找到媒体索引':'媒体库 · 加载中…';
  title.innerHTML=`<span class="avatar detail-head-avatar" style="${avatarStyle(c.id||c.name)}">${letters(displayName(c))}</span><span class="detail-head-name">${esc(displayName(c))}<small>${esc(sub)}</small></span>`;
 }
 if(!Array.isArray(raw)){
  bar.innerHTML='';pager.innerHTML='';
  body.innerHTML=state.mediaMissing?'<div class="empty">当前离线归档尚未生成媒体索引。请回到 TelegramArchiveKit 刷新该聊天网页，或使用网页部署访问。</div>':'<div class="empty">正在加载媒体列表…</div>';
  return;
 }
 const q=state.mediaQuery.trim().toLowerCase();
 const filtered=sortedWebMedia(raw.filter(x=>{
  if(state.mediaTab!=='all'&&x.kind!==state.mediaTab)return false;
  if(q&&!String(x.name||'').toLowerCase().includes(q)&&!String(x.id||'').includes(q))return false;
  return true;
 }));
 const pageSize=60,totalPages=Math.max(1,Math.ceil(filtered.length/pageSize));
 if(state.mediaPage>totalPages)state.mediaPage=totalPages;
 if(state.mediaPage<1)state.mediaPage=1;
 const start=(state.mediaPage-1)*pageSize,pageItems=filtered.slice(start,start+pageSize);
 const tabs=[['all','全部'],['image','图片'],['video','视频'],['audio','音频'],['file','文件']];
 const sorts=[
  ['newest','最新发送'],
  ['oldest','最早发送'],
  ['size-desc','体积从大到小'],
  ['size-asc','体积从小到大'],
  ['duration-desc','时长从长到短'],
  ['duration-asc','时长从短到长'],
  ['name-asc','文件名 A → Z'],
  ['name-desc','文件名 Z → A']
 ];
 const curSortLabel=sorts.find(([k])=>k===state.mediaSort)?.[1]||'最新发送';
 bar.innerHTML=`<div class="web-media-tabs" role="tablist" aria-label="媒体类型">${tabs.map(([k,l])=>`<button type="button" role="tab" aria-selected="${state.mediaTab===k}" class="${state.mediaTab===k?'active':''}" data-mtab="${k}">${l}<small>${fmt(counts[k]||0)}</small></button>`).join('')}</div><div class="web-media-controls"><div class="searchbox web-media-search">${icons.search}<input data-msearch placeholder="搜索文件名或消息ID…" value="${esc(state.mediaQuery)}">${state.mediaQuery?'<button type="button" class="web-media-search-clear" data-mclear aria-label="清除搜索">×</button>':''}</div><div class="web-media-sort-wrap"><button type="button" class="home-sort-picker web-media-sort-btn" data-msort-trigger aria-haspopup="listbox" aria-expanded="false" aria-label="媒体排序"><svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 7h10M4 12h8M4 17h6"/></svg><span>${esc(curSortLabel)}</span><svg class="tak-chevron" viewBox="0 0 24 24" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></button></div><div class="web-media-size" role="group" aria-label="网格密度">${[['sm','小'],['md','中'],['lg','大']].map(([k,l])=>`<button type="button" class="${state.mediaSize===k?'active':''}" data-msize="${k}">${l}</button>`).join('')}</div></div>`;
 $$('[data-mtab]',bar).forEach(b=>b.addEventListener('click',()=>{state.mediaTab=b.dataset.mtab;state.mediaPage=1;renderMediaModal()}));
 $$('[data-msize]',bar).forEach(b=>b.addEventListener('click',()=>{state.mediaSize=b.dataset.msize;try{localStorage.setItem('tak-web-media-size',state.mediaSize)}catch{}renderMediaModal()}));
 const sortTrigger=$('[data-msort-trigger]',bar);
 if(sortTrigger){
  sortTrigger.addEventListener('click',()=>{
   const existing=$('body>.web-media-sort-portal');
   if(existing){closeMediaSortMenu();return}
   const menu=document.createElement('div');
   menu.className='merge-options tak-merge-portal web-media-sort-portal';
   menu.setAttribute('role','listbox');
   menu.setAttribute('aria-label','选择媒体排序方式');
   menu.innerHTML=sorts.map(([k,l])=>`<button type="button" role="option" data-msort-choice="${k}" aria-selected="${state.mediaSort===k}"><span>${esc(l)}</span>${state.mediaSort===k?'<span class="web-media-check" aria-hidden="true">✓</span>':''}</button>`).join('');
   document.body.appendChild(menu);
   const position=()=>{
    const rect=sortTrigger.getBoundingClientRect(),w=Math.max(Math.ceil(rect.width),168);
    menu.style.width=w+'px';
    menu.style.left=Math.max(8,Math.min(innerWidth-w-8,rect.right-w))+'px';
    const h=Math.min(menu.scrollHeight||320,innerHeight*.62);
    menu.style.top=(innerHeight-rect.bottom>=h+10?rect.bottom+7:Math.max(8,rect.top-h-7))+'px';
   };
   position();
   sortTrigger.setAttribute('aria-expanded','true');
   const events=new AbortController();mediaSortMenuAbort=events;
   $$('[data-msort-choice]',menu).forEach(btn=>btn.addEventListener('click',()=>{
    state.mediaSort=btn.dataset.msortChoice;state.mediaPage=1;
    try{localStorage.setItem('tak-web-media-sort',state.mediaSort)}catch{}
    closeMediaSortMenu();renderMediaModal();
   },{signal:events.signal}));
   menu.addEventListener('keydown',e=>{
    const items=$$('[data-msort-choice]',menu),i=items.indexOf(document.activeElement);
    if(e.key==='Escape'){e.preventDefault();e.stopPropagation();closeMediaSortMenu();sortTrigger.focus()}
    else if(['ArrowUp','ArrowDown','Home','End'].includes(e.key)){e.preventDefault();const j=e.key==='Home'?0:e.key==='End'?items.length-1:e.key==='ArrowDown'?(i+1)%items.length:(i-1+items.length)%items.length;items[j]?.focus({preventScroll:true})}
    else if(e.key==='Enter'||e.key===' '){e.preventDefault();document.activeElement?.click()}
   },{signal:events.signal});
   const outside=e=>{if(!sortTrigger.contains(e.target)&&!menu.contains(e.target))closeMediaSortMenu()};
   document.addEventListener('pointerdown',outside,{capture:true,signal:events.signal});
   window.addEventListener('resize',position,{signal:events.signal});
   window.addEventListener('blur',closeMediaSortMenu,{signal:events.signal});
   menu.querySelector(`[data-msort-choice="${state.mediaSort}"]`)?.focus({preventScroll:true});
  });
 }
 const sinput=$('[data-msearch]',bar);
 if(sinput){let timer=0;sinput.addEventListener('input',e=>{clearTimeout(timer);const v=e.target.value;timer=setTimeout(()=>{state.mediaQuery=v;state.mediaPage=1;renderMediaModal();const next=$('[data-msearch]',bar);if(next){next.focus();next.setSelectionRange(v.length,v.length)}},180)})}
 $('[data-mclear]',bar)?.addEventListener('click',()=>{state.mediaQuery='';state.mediaPage=1;renderMediaModal()});

 if(!pageItems.length){
  body.innerHTML='<div class="empty">当前筛选下没有媒体或文件。</div>';
  pager.innerHTML='';return;
 }
 const visuals=pageItems.filter(x=>x.kind==='image'||x.kind==='video');
 const others=pageItems.filter(x=>x.kind!=='image'&&x.kind!=='video');
 const allVisuals=filtered.filter(x=>x.kind==='image'||x.kind==='video');
 const visualIndexMap=new Map(allVisuals.map((x,i)=>[x,i]));
 let html='';
 if(visuals.length){
  html+=`<div class="web-media-grid size-${state.mediaSize}">${visuals.map(x=>{
   const src=previewURL(c,x.path),thumb=previewURL(c,x.thumb||(x.kind==='image'?x.path:''));
   const dur=fmtDur(x.dur),idx=visualIndexMap.get(x)??0;
   const tip=[x.name,x.id?`消息 #${x.id}`:'',x.ts?fmtTS(x.ts):'',dur?`时长 ${dur}`:'',fmtBytes(x.size)].filter(Boolean).join(' · ');
   return`<div class="web-media-tile ${x.kind}" title="${esc(tip)}"><button type="button" class="web-media-open" data-vidx="${idx}">${thumb?`<img loading="lazy" decoding="async" src="${esc(thumb)}" alt="${esc(x.name)}">`:`<span class="web-media-placeholder">${x.kind==='video'?'▶':'🖼'}</span>`}${x.kind==='video'?'<span class="web-media-play" aria-hidden="true">▶</span>':''}${dur?`<span class="web-media-dur">${dur}</span>`:''}<span class="web-media-cap"><b>${esc(x.name)}</b><i>${fmtBytes(x.size)}</i></span></button><button type="button" class="web-media-jump" data-jump-page="${x.page||1}" data-jump-id="${esc(x.id||'')}" title="跳转到原消息" aria-label="跳转到原消息">↗</button></div>`;
  }).join('')}</div>`;
 }
 if(others.length){
  html+=`<div class="web-media-files">${others.map(x=>{
   const src=previewURL(c,x.path),dur=fmtDur(x.dur);
   return`<div class="web-media-file-row"><div class="web-media-file-info"><b>${esc(x.name)}</b><span>${[x.kind==='audio'?'音频':'文件',dur?`时长 ${dur}`:'',fmtBytes(x.size),x.ts?fmtTS(x.ts):''].filter(Boolean).join(' · ')}</span>${x.kind==='audio'?`<audio controls preload="none" src="${esc(src)}"></audio>`:''}</div><div class="web-media-file-actions"><button type="button" class="web-media-btn" data-jump-page="${x.page||1}" data-jump-id="${esc(x.id||'')}">定位消息</button><a class="web-media-btn primary" href="${esc(src)}" target="_blank" rel="noopener">打开 / 下载</a></div></div>`;
  }).join('')}</div>`;
 }
 body.innerHTML=html;body.scrollTop=0;
 $$('[data-vidx]',body).forEach(b=>b.addEventListener('click',()=>{
  const i=Number(b.dataset.vidx)||0;
  // Keep the requested item in the lightbox even for very large archives.
  const offset=Math.max(0,Math.min(i-5000,allVisuals.length-10000));
  const lbItems=allVisuals.slice(offset,offset+10000).map(x=>({type:x.kind==='video'?'video':'image',src:previewURL(c,x.path),thumb:previewURL(c,x.thumb||(x.kind==='image'?x.path:'')),page:x.page||1,msgId:x.id||''}));
  window.TAKLightbox?.open(lbItems,i-offset,{onJump:m=>jumpToMessage(m.page,m.msgId)});
 }));
 $$('[data-jump-id]',body).forEach(b=>b.addEventListener('click',e=>{e.stopPropagation();jumpToMessage(b.dataset.jumpPage,b.dataset.jumpId)}));
 pager.innerHTML=`<span>第 ${fmt(start+1)}–${fmt(start+pageItems.length)} 项 · 共 ${fmt(filtered.length)} 项</span><div class="web-media-pager-btns"><button type="button" data-mpage="${state.mediaPage-1}" ${state.mediaPage<=1?'disabled':''}>上一页</button><span>${state.mediaPage} / ${totalPages}</span><button type="button" data-mpage="${state.mediaPage+1}" ${state.mediaPage>=totalPages?'disabled':''}>下一页</button></div>`;
 $$('[data-mpage]',pager).forEach(b=>b.addEventListener('click',()=>{const p=Number(b.dataset.mpage);if(p>=1&&p<=totalPages){state.mediaPage=p;renderMediaModal()}}));
}
function extractMediaFromArchiveData(arch){
 const msgs=Array.isArray(arch?.messages)?arch.messages:[];
 const out=[],seen=new Set();
 for(const m of msgs){
  const list=Array.isArray(m?.media)?m.media:[];
  const page=Number(m.page||m.page_number||1)||1;
  const ts=Number(m.ts||m.date_unixtime||0)||0;
  const id=String(m.id||'');
  for(const x of list){
   const path=String(x?.path||'').trim();
   if(!path||seen.has(path))continue;
   seen.add(path);
   out.push({
    id,page,ts,
    kind:String(x.kind||'file').toLowerCase(),
    name:String(x.name||path.split('/').pop()||'媒体'),
    path,
    thumb:String(x.thumb||''),
    size:Number(x.size||0)||0,
    dur:Number(x.dur||x.duration||0)||0
   });
  }
 }
 return out;
}
function openMedia(){
 const c=current();if(!c)return;
 state.mediaMissing=false;state.mediaPage=1;
 $('[data-media-modal]')?.classList.add('open');
 if(Array.isArray(state.mediaCache[c.slug])){renderMediaModal();return}
 renderMediaModal();
 const slug=c.slug;
 window.__TAK_MEDIA__=undefined;
 const script=document.createElement('script');
 script.src=`chats/${encodeURIComponent(slug)}/data/media-index.js`;
 script.onload=()=>{
  state.mediaCache[slug]=Array.isArray(window.__TAK_MEDIA__)?window.__TAK_MEDIA__:[];
  renderMediaModal();
 };
 script.onerror=()=>{
  // Fallback for legacy/existing chats built before TAK 5.0.0: parse data/archive-data.js on the fly!
  window.__TAK_CHAT_DATA__=undefined;
  window.__TAK_ARCHIVE__=undefined;
  const fb=document.createElement('script');
  fb.src=`chats/${encodeURIComponent(slug)}/data/archive-data.js`;
  fb.onload=()=>{
   const payload=window.__TAK_CHAT_DATA__||window.__TAK_ARCHIVE__;
   if(payload){
    state.mediaCache[slug]=extractMediaFromArchiveData(payload);
    state.mediaMissing=false;
   }else{
    state.mediaMissing=true;
   }
   renderMediaModal();
  };
  fb.onerror=()=>{state.mediaMissing=true;renderMediaModal()};
  document.head.appendChild(fb);
 };
 document.head.appendChild(script);
}
function openDates(){const c=current();if(!c)return;$('[data-date-modal]')?.classList.add('open');if(state.dateCache[c.slug]){renderDates();return}
 const old=window.__TAK_DATES__;window.__TAK_DATES__=undefined;
 const script=document.createElement('script');script.src=`chats/${encodeURIComponent(c.slug)}/data/date-index.js`;
 script.onload=()=>{state.dateCache[c.slug]=Array.isArray(window.__TAK_DATES__)?window.__TAK_DATES__:[];renderDates()};
 script.onerror=()=>{state.dateCache[c.slug]=[];renderDates()};document.head.appendChild(script)
}

function renderHeader(){const c=current(),cur=$('[data-current]'),actions=$('[data-chat-actions]');
 if(cur)cur.innerHTML=c?`<span class="top-avatar avatar" style="${avatarStyle(c.id||c.name)}">${letters(displayName(c))}</span><span class="current-copy"><span class="current-title">${esc(displayName(c))}</span><span class="current-sub">${fmt(c.messages)} 条消息 · ${fmt(c.images||0)} 图片 · ${fmt(c.videos||0)} 视频 · ${fmt((c.audio||0)+(c.files||0))} 音频/文件${c.official_exports?` · ${fmt(c.official_exports)} 份官方导出`:''}${c.missing?` · 缺 ${fmt(c.missing)}`:''}</span></span>`:`<span class="current-copy"><span class="current-title">Telegram Archive Library</span><span class="current-sub">${fmt(LIB.chats.length)} 个聊天</span></span>`;
 if(actions){
  if(mergeMenuAbort){mergeMenuAbort.abort();mergeMenuAbort=null}
  document.querySelectorAll('body>.tak-merge-portal').forEach(n=>n.remove());
  const mergeLabels={classic:'智能合并',original:'原版（严格）',reconstructed:'原版（还原）',minute:'同分钟合并',sender:'同发送者合并',media:'媒体批次合并'};
  actions.innerHTML=c?`<div class="merge-control" data-merge-control data-merge-mode><button class="merge-picker" data-merge-trigger type="button" aria-haspopup="listbox" aria-expanded="false" aria-label="消息呈现方式"><span class="merge-current">${mergeLabels[state.merge]||mergeLabels.classic}</span><svg class="tak-chevron" viewBox="0 0 24 24" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg></button><div class="merge-options" data-merge-options role="listbox" aria-label="选择消息合并方式" hidden><button role="option" data-merge-choice="classic" title="同发送者、相邻且满足安全条件的消息，900 秒以内合并">智能合并</button><button role="option" data-merge-choice="original" title="只使用 Telegram 的 grouped_id，还原原始消息结构">原版（严格）</button><button role="option" data-merge-choice="reconstructed" title="在真实 grouped_id 基础上谨慎推断连续文件批次">原版（还原）</button><div class="merge-menu-separator" role="separator"></div><button role="option" data-merge-choice="minute" title="按同发送者、同一分钟合并">同分钟合并</button><button role="option" data-merge-choice="sender" title="相同发送者的一小时内连续消息合并">同发送者合并</button><button role="option" data-merge-choice="media" title="相同发送者的安全连续媒体（180 秒内）合并">媒体批次合并</button></div></div><button class="iconbtn" data-media-open title="媒体库（网格浏览与排序）" aria-label="媒体库">${icons.media}</button><button class="iconbtn" data-date-open title="完整日期导航（跨分页）" aria-label="完整日期导航">${icons.calendar}</button><button class="iconbtn" data-info title="聊天详情" aria-label="聊天详情">${icons.info}</button><button class="iconbtn" data-external title="独立打开当前聊天" aria-label="独立打开当前聊天">${icons.external}</button>`:'';
 const control=$('[data-merge-control]',actions),trigger=$('[data-merge-trigger]',actions),options=$('[data-merge-options]',actions);
 if(control&&trigger&&options){
  const events=new AbortController();mergeMenuAbort=events;
  const close=()=>{options.hidden=true;options.classList.remove('tak-merge-portal');trigger.setAttribute('aria-expanded','false');if(options.parentNode!==control)control.appendChild(options)};
  const position=()=>{
   const rect=trigger.getBoundingClientRect(),w=Math.ceil(rect.width);
   options.style.width=w+'px';options.style.left=Math.max(8,Math.min(innerWidth-w-8,rect.left))+'px';
   const h=Math.min(options.scrollHeight||290,innerHeight*.68);
   options.style.top=(innerHeight-rect.bottom>=h+10?rect.bottom+7:Math.max(8,rect.top-h-7))+'px';
  };
  const open=()=>{document.body.appendChild(options);options.classList.add('tak-merge-portal');options.hidden=false;position();trigger.setAttribute('aria-expanded','true');options.querySelector(`[data-merge-choice="${state.merge}"]`)?.focus({preventScroll:true})};
  trigger.addEventListener('click',()=>options.hidden?open():close(),{signal:events.signal});
  $$('[data-merge-choice]',options).forEach(b=>{b.setAttribute('aria-selected',String(b.dataset.mergeChoice===state.merge));b.addEventListener('click',()=>{close();changeMerge(b.dataset.mergeChoice)},{signal:events.signal})});
  options.addEventListener('keydown',e=>{const items=$$('[data-merge-choice]',options),i=items.indexOf(document.activeElement);if(e.key==='Escape'){e.preventDefault();close();trigger.focus()}else if(['ArrowUp','ArrowDown','Home','End'].includes(e.key)){e.preventDefault();const j=e.key==='Home'?0:e.key==='End'?items.length-1:e.key==='ArrowDown'?(i+1)%items.length:(i-1+items.length)%items.length;items[j]?.focus({preventScroll:true})}else if(e.key==='Enter'||e.key===' '){e.preventDefault();document.activeElement?.click()}},{signal:events.signal});
  const outside=e=>{if(!options.hidden&&!control.contains(e.target)&&!options.contains(e.target))close()};
  document.addEventListener('pointerdown',outside,{capture:true,signal:events.signal});
  document.addEventListener('focusin',outside,{signal:events.signal});
  window.addEventListener('blur',close,{signal:events.signal});
  window.addEventListener('resize',()=>{if(!options.hidden)position()},{signal:events.signal});
  window.addEventListener('scroll',e=>{if(!options.hidden&&!options.contains(e.target))close()},{capture:true,signal:events.signal});
 }

 $('[data-media-open]',actions)?.addEventListener('click',openMedia);
 $('[data-date-open]',actions)?.addEventListener('click',openDates);
 $('[data-info]',actions)?.addEventListener('click',openDetails);
 $('[data-external]',actions)?.addEventListener('click',()=>{const now=current();if(now)(()=>{const url=new URL(iframeSrc(now),location.href);url.searchParams.delete('embed');window.open(url.href,'_blank','noopener')})()})
 }
 bindThemeSwitch();
}
function iframeSrc(c){let rel=c.messages_rel||`chats/${c.slug}/messages.html`;if(state.page>1){rel=rel.replace(/messages(?:\d+)?\.html(?:\?.*)?$/i,`messages${state.page}.html`)}if(state.merge==='original'){rel=rel.replace(/(\/)(messages\d*\.html)/i,'$1strict-$2')}const sep=rel.includes('?')?'&':'?';return`${rel}${sep}embed=1&mode=${encodeURIComponent(state.merge)}&merge=${['original','reconstructed'].includes(state.merge)?'0':'1'}${state.dateTarget?'&date='+encodeURIComponent(state.dateTarget):''}${state.anchor?'#'+encodeURIComponent(state.anchor):''}`}
function renderMain(){const c=current(),main=$('[data-main]');if(!main)return;if(!c){main.innerHTML=homeMarkup();bindHomeSort();$$('[data-chat]',main).forEach(b=>b.addEventListener('click',()=>selectChat(b.dataset.chat)));return}main.innerHTML=`<iframe id="chat-frame" class="frame" src="${esc(iframeSrc(c))}" title="${esc(displayName(c))}"></iframe>`}
function selectChat(slug,{updateHash=true}={}){if(slug&&!LIB.chats.some(c=>c.slug===slug))slug='';if(slug!==state.chat){state.page=1;state.pageItems=0;state.anchor='';state.dateTarget=''}state.chat=slug;state.mobile=false;window.TAKLightbox?.close();if(slug)remember(slug);if(updateHash)setHash(slug);$('.shell')?.classList.remove('mobile-open');renderChatList();renderHeader();renderMain()}
function toggleSidebar(){const shell=$('.shell');if(!shell)return;if(innerWidth<=820){state.mobile=!state.mobile;shell.classList.toggle('mobile-open',state.mobile);const btn=$('[data-side]');if(btn){btn.title=state.mobile?'收起侧边栏':'展开侧边栏';btn.setAttribute('aria-label',btn.title);const label=btn.querySelector('.collapse-label');if(label)label.textContent=btn.title}}else{state.collapsed=!state.collapsed;shell.classList.toggle('sidebar-collapsed',state.collapsed);const lab=$('.collapse-label');if(lab)lab.textContent=state.collapsed?'展开侧边栏':'收起侧边栏';const btn=$('[data-side]');if(btn){const svg=btn.querySelector('svg');if(svg)svg.outerHTML=state.collapsed?icons.panelOpen:icons.panelClose;btn.title=state.collapsed?'展开侧边栏':'收起侧边栏';btn.setAttribute('aria-label',btn.title)}}}
function showFocusHint(){const el=$('[data-focus-hint]');if(!el)return;clearTimeout(state.hintTimer);el.classList.add('show');state.hintTimer=setTimeout(()=>el.classList.remove('show'),1400)}
function toggleFocus(force){state.focus=typeof force==='boolean'?force:!state.focus;$('.shell')?.classList.toggle('focus',state.focus);const frame=$('#chat-frame');if(frame?.contentWindow)frame.contentWindow.postMessage({type:'tak-focus-state',active:state.focus},(location.protocol==='file:'?'*':location.origin));if(state.focus&&innerWidth>820)showFocusHint()}
function bindStatic(){document.addEventListener('pointerdown',e=>{const root=$('[data-home-sort-root]');if(root&&!root.contains(e.target)){const m=$('.home-sort-menu',root),picker=$('[data-home-sort-picker]',root);if(m&&!m.hidden){m.hidden=true;picker?.setAttribute('aria-expanded','false')}}},true);document.addEventListener('keydown',e=>{if(e.key==='Escape'){const root=$('[data-home-sort-root]'),m=root&&$('.home-sort-menu',root);if(m&&!m.hidden){e.stopPropagation();m.hidden=true;$('[data-home-sort-picker]',root)?.setAttribute('aria-expanded','false');$('[data-home-sort-picker]',root)?.focus()}}});$('[data-mobile-menu]')?.addEventListener('click',()=>{state.mobile=true;$('.shell')?.classList.add('mobile-open');const btn=$('[data-side]');if(btn){btn.title='收起侧边栏';btn.setAttribute('aria-label',btn.title);const label=btn.querySelector('.collapse-label');if(label)label.textContent=btn.title}});$('[data-side]')?.addEventListener('click',toggleSidebar);$('[data-focus]')?.addEventListener('click',()=>toggleFocus());$$('[data-home]').forEach(b=>b.addEventListener('click',()=>selectChat('')));$('[data-overlay]')?.addEventListener('click',()=>{state.mobile=false;$('.shell')?.classList.remove('mobile-open')});const search=$('[data-chat-search]');search?.addEventListener('input',e=>{state.q=e.target.value;renderChatList();if(!current())renderMain()});$('[data-detail-close]')?.addEventListener('click',closeDetails);$('[data-date-close]')?.addEventListener('click',closeDates);$('[data-media-close]')?.addEventListener('click',closeMedia);$('[data-date-modal]')?.addEventListener('click',e=>{if(e.target===e.currentTarget)closeDates()});$('[data-media-modal]')?.addEventListener('click',e=>{if(e.target===e.currentTarget)closeMedia()});$('[data-detail-modal]')?.addEventListener('click',e=>{if(e.target===e.currentTarget)closeDetails()})}
function init(){$('#app').innerHTML=appMarkup();bindStatic();let initial=parseHash();if(initial&&!LIB.chats.some(c=>c.slug===initial))initial='';if(!initial){try{const last=localStorage.getItem('tak-last-chat');if(last&&LIB.chats.some(c=>c.slug===last))initial=last}catch{}}if(!initial&&LIB.chats.length===1)initial=LIB.chats[0].slug;selectChat(initial,{updateHash:false});const lab=$('.collapse-label');if(lab)lab.textContent='展开侧边栏'}
window.addEventListener('hashchange',()=>{const h=parseHash();if(h!==state.chat)selectChat(h,{updateHash:false})});window.addEventListener('message',e=>{if(e.data?.type==='tak-chat-ready'){const frame=$('#chat-frame');if(frame&&e.source===frame.contentWindow){frame.contentWindow.postMessage({type:'tak-parent-viewer-ready'},(location.protocol==='file:'?'*':location.origin));frame.contentWindow.postMessage({type:'tak-focus-state',active:state.focus},(location.protocol==='file:'?'*':location.origin))}if(Number(e.data.page)>0)state.page=Number(e.data.page);state.pageItems=Number(e.data.count||0);state.anchor='';state.dateTarget='';const c=current();if(c){document.title=`${displayName(c)} · Prism Archive`;renderHeader()}}else if(e.data?.type==='tak-global-lightbox-open'){const frame=$('#chat-frame');if(frame&&e.source===frame.contentWindow)window.TAKLightbox?.open(e.data.items,e.data.index)}else if(e.data?.type==='tak-toggle-focus'){const frame=$('#chat-frame');if(frame&&e.source===frame.contentWindow&&(e.origin===location.origin||(location.protocol==='file:'&&e.origin==='null')))toggleFocus()}else if(e.data?.type==='tak-exit-focus'&&state.focus)toggleFocus(false)});window.addEventListener('keydown',e=>{if(e.key==='Escape'){if($('[data-media-modal]')?.classList.contains('open')){closeMedia();return}if($('[data-date-modal]')?.classList.contains('open')){closeDates();return}if($('[data-detail-modal]')?.classList.contains('open')){closeDetails();return}if(state.focus)toggleFocus(false)}});init();
})();
