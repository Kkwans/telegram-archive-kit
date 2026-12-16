// 澄阅 is a separate presentation of the same library. app.js owns the
// message viewer, merge modes, date navigation and the media/lightbox index.
(() => {
  'use strict';
  const $ = (sel, root=document) => root.querySelector(sel);
  const $$ = (sel, root=document) => Array.from(root.querySelectorAll(sel));
  const icon = window.takIcon;
  const storage = {
    get(key, fallback) { try { return JSON.parse(localStorage.getItem('tak-reader-'+key)) ?? fallback } catch { return fallback } },
    set(key, value) { try { localStorage.setItem('tak-reader-'+key, JSON.stringify(value)) } catch {} }
  };
  const clamp = (value, lo, hi, fallback) => Number.isFinite(value) ? Math.max(lo, Math.min(hi, value)) : fallback;
  const pref = storage.get('settings-v1', {});
  const settings = {
    size: clamp(pref.size,84,400,innerWidth<=640?136:208),
    font: clamp(pref.font,13,23,16),
    dark: pref.dark === true,
    fit: pref.fit === 'contain' ? 'contain' : 'cover'
  };
  const editions = new Set(window.__TAK_THEMES__ || ['reader']);
  const html = document.documentElement;
  const targetOrigin = location.protocol === 'file:' ? '*' : location.origin;
  const typeNames = {personal_chat:'私聊',user:'私聊',private:'私聊',group:'群组',private_group:'群组',
    public_group:'群组',private_supergroup:'超级群组',public_supergroup:'超级群组',supergroup:'超级群组',
    channel:'频道',public_channel:'频道',private_channel:'频道',bot_chat:'机器人',saved_messages:'收藏夹'};
  let api, dialog, returnTo, observer, onlyPins=false, listMode=storage.get('list',false);
  const pins = new Set();
  const covers = new Map(), pending=new Map();
  let loading=0, homeScroll=0;
  const scripts=new WeakMap();
  Object.defineProperty(window,'__TAK_READER_COVER__',{
    configurable:true,
    set(path){ if(document.currentScript)scripts.set(document.currentScript,path) }
  });
  function send(data) { $('#chat-frame')?.contentWindow?.postMessage(data, targetOrigin) }
  function applySettings() {
    html.dataset.mode = settings.dark ? 'dark' : 'light';
    html.dataset.fit = settings.fit;
    html.style.setProperty('--tile',settings.size+'px');
    for(const input of $$('[data-adjust]')){
      const val = settings[input.dataset.adjust];
      input.value = val;
      input.parentElement.querySelector('output').textContent = val+' px';
    }
    for(const btn of $$('[data-fit] button[data-value]'))btn.setAttribute('aria-pressed',String(settings.fit===btn.dataset.value));
    const night = $('#rd-night');
    night.innerHTML=icon(settings.dark?'Sun':'Moon');
    night.title=settings.dark?'切换浅色':'切换深色';
    night.setAttribute('aria-label',night.title);
    $('#rd-appearance').innerHTML=night.innerHTML+night.title+'模式';
    storage.set('settings-v1',settings);
    send({type:'tak-reader-settings',...settings});
  }
  const adjust = (key,label,min,max,step) => `<label class="rd-adjust">
    <span>${label}</span><input aria-label="${label}" data-adjust="${key}" type="range" min="${min}" max="${max}" step="${step}" value="${settings[key]}">
    <output>${settings[key]} px</output></label>`;
  const action = (id,name,label) => `<button type="button" class="rd-button" id="rd-${id}" aria-label="${label}" title="${label}">${icon(name)}</button>`;
  function preferences(){
    dialog=document.createElement('dialog');
    dialog.className='rd-options';
    dialog.setAttribute('aria-labelledby','rd-title');
    dialog.innerHTML=`<header><h2 id="rd-title">阅读设置</h2>${action('close','X','关闭设置')}</header>
      <div class="rd-mobile-tools">
        <label>消息呈现方式<select aria-label="选择消息呈现方式" id="rd-merge"></select></label>
        <div><button id="rd-date">${icon('CalendarDays',16)}日期导航</button><button id="rd-info">${icon('Info',16)}聊天详情</button></div>
        <div><button id="rd-full">${icon('Maximize',16)}沉浸阅读</button><button id="rd-pop">${icon('ExternalLink',16)}独立打开</button></div>
      </div>
      <button id="rd-appearance"></button>
      ${adjust('size','媒体预览',84,400,4)}
      ${adjust('font','正文字号',13,23,1)}
      <div class="rd-fit" data-fit><span>图片显示</span><div><button data-value="cover">填满</button><button data-value="contain">完整</button></div></div>
      <footer><button id="rd-reset">恢复默认</button><button id="rd-apply">完成</button></footer>`;
    document.body.append(dialog);
    dialog.addEventListener('click',e=>{if(e.target===dialog)dialog.close()});
    dialog.addEventListener('close',()=>returnTo?.focus({preventScroll:true}));
    for (const id of ['close','apply']) $('#rd-'+id).onclick=()=>dialog.close();
    $('#rd-settings').onclick=e=>{
      returnTo=e.currentTarget;
      const select=$('#rd-merge');
      select.replaceChildren(...$$('[data-merge-choice]').map(b=>new Option(b.textContent,b.dataset.mergeChoice)));
      select.value=api.state.merge;
      $('.rd-mobile-tools').hidden=!api.current();
      dialog.showModal();
    };
    $('#rd-merge').onchange=e=>{dialog.close();api.changeMerge(e.target.value)};
    for(const [name,fn] of Object.entries({date:api.openDates,info:api.openDetails,full:api.toggleFocus,
      pop:()=>$('[data-external]')?.click()})){
      $('#rd-'+name).onclick=()=>{dialog.close();fn()};
    }
    $('#rd-reset').onclick=()=>{Object.assign(settings,{size:innerWidth<=640?136:208,font:16,fit:'cover',dark:false});applySettings()};
    $('#rd-appearance').onclick=$('#rd-night').onclick=()=>{settings.dark=!settings.dark;applySettings()};
    $$('.rd-fit button').forEach(b=>b.onclick=()=>{settings.fit=b.dataset.value;applySettings()});
    document.addEventListener('input',e=>{
      if(!e.target.matches('[data-adjust]'))return;
      const input=e.target;
      const grid=$('.web-media-body'),first=grid&&$$('.web-media-tile',grid).find(n=>n.getBoundingClientRect().bottom>grid.getBoundingClientRect().top);
      const top=first?.offsetTop;
      settings[input.dataset.adjust]=input.valueAsNumber;
      applySettings();
      if(first)grid.scrollTop+=first.offsetTop-top;
    });
  }
  function mark(c) {return c.id || c.slug}
  const positionKey=c=>'position:'+c.slug+':'+mark(c);
  function lastRead(c){
    const p=storage.get(positionKey(c),null);
    if(!p || !Number.isSafeInteger(p.page) || p.page<1 || p.page>Math.max(1,Number(c.pages)||1))return null;
    return p;
  }
  function updateLink(){
    const c=api.current();
    for(const a of $$('[data-edition]')){
      a.href=a.dataset.edition+'.html'+(c?'#chat='+encodeURIComponent(c.slug):'');
    }
  }
  function init(context){
    api=context;
    const saved=storage.get('pins',[]);
    if(Array.isArray(saved))saved.forEach(k=>pins.add(k));
    const side=$('.sidebar'), top=$('.topbar');
    $('.brand-title').textContent='澄阅';
    $('.brand-sub').textContent='聊天档案库';
    $('.brand-logo').innerHTML=icon('BookOpen',23);
    $('.brand-copy').addEventListener('click',()=>api.selectChat(''));
    $('[data-chat-search]').placeholder='搜索聊天或 ID';
    $('[data-chat-search]').setAttribute('aria-label','搜索聊天或 ID');
    $('.brand').insertAdjacentHTML('beforeend',action('dismiss','X','关闭聊天列表'));
    $('#rd-dismiss').onclick=()=>$('[data-overlay]').click();
    $('.side-search').insertAdjacentHTML('afterend',`<div class="rd-nav">
      <button id="rd-all" title="全部档案">${icon('LibraryBig')}<span>全部档案</span></button>
      <button id="rd-pins" title="置顶聊天">${icon('Pin')}<span>置顶聊天</span><small></small></button></div>`);
    function overview(pinned){
      onlyPins=pinned;
      api.state.q='';api.state.homeGroup='*';homeScroll=0;$('[data-chat-search]').value='';
      if(api.state.focus)api.toggleFocus(false);
      api.selectChat('');
    }
    $('#rd-all').onclick=()=>overview(false);
    $('#rd-pins').onclick=()=>overview(true);
    $('.side-foot',side).insertAdjacentHTML('beforebegin',`<div class="rd-editions">
      ${editions.has('gallery')?`<a data-edition="gallery" title="拾光 · 媒体轻享版">${icon('Aperture')}<span>拾光 · 媒体库</span>${icon('ArrowUpRight',15)}</a>`:''}
      ${editions.has('classic')?`<a data-edition="index" title="经典版 Prism Archive">${icon('Archive')}<span>经典版</span>${icon('ArrowUpRight',15)}</a>`:''}
      </div>`);
    top.insertAdjacentHTML('afterbegin',action('back','ArrowLeft','返回全部档案'));
    top.insertAdjacentHTML('beforeend',action('find','Search','搜索消息')+action('night','Moon','深色模式')+action('settings','SlidersHorizontal','阅读设置'));
    $('#rd-find').onclick=()=>send({type:'tak-open-search'});
    $('#rd-back').onclick=()=>api.selectChat('');
    preferences();applySettings();
    const wide=matchMedia('(min-width:821px)');
    const restoreSidebar=()=>{
      if(wide.matches&&api.state.collapsed!==storage.get('collapsed',false))api.toggleSidebar();
    };
    restoreSidebar();
    wide.addEventListener('change',restoreSidebar);
    $('[data-side]').addEventListener('click',()=>{if(innerWidth>820)storage.set('collapsed',api.state.collapsed)});
    $('[data-chat-search]').addEventListener('keydown',e=>{
      if(e.isComposing)return;
      if(e.key==='Enter')$('.chat-list .chat')?.click();
      if(e.key==='Escape'){e.preventDefault();e.target.value='';e.target.dispatchEvent(new Event('input'))}
    });
    window.addEventListener('message',event=>{
      if(event.source!==$('#chat-frame')?.contentWindow ||
        !(event.origin===location.origin || (location.protocol==='file:' && event.origin==='null')))return;
      const c=api.current();if(!c)return;
      const {type,page,msg}=event.data||{};
      if(type==='tak-reader-ready')send({type:'tak-reader-settings',...settings});
      if(type==='tak-reader-position' && Number.isSafeInteger(page) && page>=1 && page<=Math.max(1,c.pages||1) && /^\d{1,24}$/.test(String(msg))){
        storage.set(positionKey(c),{page,msg:String(msg),time:Date.now()});
        if(page===api.state.page)api.state.anchor='message'+msg;
      }
    });
    document.addEventListener('keydown',e=>{
      if(e.defaultPrevented||dialog.open||$('.modal.open')||document.body.classList.contains('tak-viewing-media'))return;
      if(e.key==='Escape'&&api.state.mobile){$('[data-overlay]').click();$('[data-mobile-menu]').focus()}
      if(e.key==='/'&&!e.ctrlKey&&!e.altKey&&!e.metaKey&&!e.target.matches('input,select,textarea')){
        e.preventDefault();if(api.current())$('#rd-find').click();else $('#rd-search')?.focus();
      }
    });
    for(const modal of $$('.modal')){
      modal.setAttribute('role','dialog');
      modal.setAttribute('aria-modal','true');
      modal.setAttribute('aria-label',modal.hasAttribute('data-date-modal')?'日期导航':modal.hasAttribute('data-detail-modal')?'档案信息':'媒体库');
      let origin;
      new MutationObserver(()=>{
        if(modal.classList.contains('open')){
          origin=document.activeElement;
          $('.modal-close',modal)?.focus({preventScroll:true});
        }else if(origin?.isConnected)origin.focus({preventScroll:true});
      }).observe(modal,{attributes:true,attributeFilter:['class']});
      modal.addEventListener('keydown',e=>{
        if(e.key!=='Tab')return;
        const candidates=$$('a[href],button:enabled,input:enabled,select:enabled,audio[controls]',modal).filter(el=>el.getClientRects().length);
        const first=candidates[0],last=candidates.at(-1);
        if(document.activeElement===(e.shiftKey?first:last)){e.preventDefault();(e.shiftKey?last:first)?.focus()}
      });
    }
  }
  function select(slug,fromUI){
    observer?.disconnect();pending.clear();
    $$('.modal.open .modal-close').forEach(button=>button.click());
    if(dialog.open)dialog.close();
    const main=$('.rd-home');
    if(main)homeScroll=main.scrollTop;
    const c=api.current();
    if(!c){document.title='澄阅 · 聊天档案';return}
    const params=fromUI?null:new URLSearchParams(location.hash.slice(1));
    const page=Number(params?.get('page')),msg=params?.get('msg')||'';
    const saved=lastRead(c);
    const specified=Number.isInteger(page)&&page>=1&&page<=Math.max(1,c.pages||1);
    api.state.page=specified?page:(saved?.page||1);
    const id=specified?msg:saved?.msg;
    api.state.anchor=id&&/^\d{1,24}$/.test(id)?'message'+id:'';
    api.state.dateTarget='';
    api.state.mediaQuery='';api.state.mediaTab='all';
    document.title=api.displayName(c)+' · 澄阅';
  }
  function setHash(slug){
    const hash=slug?'#chat='+encodeURIComponent(slug):'#';
    if(location.hash===hash || (!slug&&!location.hash))return;
    try{history.pushState(null,'',hash)}catch{location.hash=hash}
  }
  function decorateList(list){
    const counts=new Map();
    for(const c of api.LIB.chats)counts.set(api.displayName(c),(counts.get(api.displayName(c))||0)+1);
    const bySlug=new Map(api.LIB.chats.map(c=>[c.slug,c]));
    for(const el of $$('[data-chat]',list)){
      const c=bySlug.get(el.dataset.chat);if(!c)continue;
      if(counts.get(api.displayName(c))>1)$('.chat-meta',el).textContent='ID '+mark(c);
      if(pins.has(c.slug))el.insertAdjacentHTML('beforeend',icon('Pin',14));
      el.title=api.displayName(c)+' · '+mark(c);
    }
  }
  function header(c){
    html.classList.toggle('reading',!!c);
    $('#rd-back').hidden=!c;$('#rd-find').hidden=!c;$('[data-focus]').hidden=!c;
    $('#rd-pins small').textContent=api.LIB.chats.filter(x=>pins.has(x.slug)).length;
    $('#rd-pins').classList.toggle('current-page',!c&&onlyPins);
    $('#rd-all').classList.toggle('current-page',!c&&!onlyPins);
    if(!c){
      $('[data-current]').innerHTML=`<span class="rd-crumb">${icon('LibraryBig')}档案库 <span>/</span> ${onlyPins?'置顶聊天':'全部聊天'}</span>`;
    }else{
      $('.current-title').title=api.displayName(c)+' · ID '+mark(c);
      $('[data-media-open]').innerHTML=icon('Images')+'<span>媒体库</span>';
      $('[data-date-open]').innerHTML=icon('CalendarDays');
      $('[data-info]').innerHTML=icon('Info');
      $('[data-external]').innerHTML=icon('ExternalLink');
    }
    updateLink();
  }
  function mediaControls(bar){
    const group=$('.web-media-size',bar);
    if(!group)return;
    if(['audio','file'].includes(api.state.mediaTab))group.remove();
    else group.outerHTML=adjust('size','缩略图',84,400,4);
  }
  function nextCover(){
    if(loading>=2 || !pending.size)return;
    const [el,c]=pending.entries().next().value;pending.delete(el);
    if(!el.isConnected){nextCover();return}
    const script=document.createElement('script');
    script.src='chats/'+encodeURIComponent(c.slug)+'/data/reader-cover.js';
    const finish=path=>{
      script.remove();loading--;
      covers.set(c.slug,path);
      if(el.isConnected)paint(el,c,path);
      nextCover();
    };
    script.onload=()=>finish(scripts.get(script));
    script.onerror=()=>finish(null);
    loading++;document.head.append(script);
  }
  function paint(el,c,path){
    if(typeof path!=='string'||!path||(!/^file:\/\//i.test(path)&&path.split('/').some(x=>x==='..'||!x)))return;
    if(/^file:\/\//i.test(path)&&location.protocol!=='file:')return;
    const img=new Image();img.alt='';img.decoding='async';
    img.onload=()=>el.classList.add('loaded');
    img.onerror=()=>img.remove();
    img.src=api.previewURL(c,path);
    el.prepend(img);
  }
  function home(main,rows,sort,bindSort){
    const {state,LIB,esc,displayName,fmt,fmtDate,fmtTS}=api;
    const list=onlyPins?rows.filter(c=>pins.has(c.slug)):rows;
    const index=new Map(list.map(c=>[c.slug,c]));
    const media=list.reduce((n,c)=>n+(c.media_files||0),0),posts=list.reduce((n,c)=>n+(c.messages||0),0);
    const mode=listMode?'list':'tiles';
    const type=(c)=>Object.hasOwn(typeNames,c.type)?typeNames[c.type]:'聊天';
    const last=list.map(c=>({c,p:lastRead(c)})).filter(x=>x.p).sort((a,b)=>b.p.time-a.p.time)[0];
    main.innerHTML=`<div class="rd-home"><div class="rd-bound">
      <div class="rd-heading"><div><h1>${onlyPins?'置顶聊天':'聊天档案'}</h1>
      <p>${fmt(list.length)} 个聊天 <span>·</span> ${fmt(posts)} 条消息 <span>·</span> ${fmt(media)} 个媒体</p></div>
      <div class="rd-actions"><label>${icon('Search',16)}<input id="rd-search" type="search" aria-label="搜索档案" placeholder="搜索聊天或 ID" value="${esc(state.q)}" autocomplete="off"></label>
      <div class="rd-layout">${action('tiles','LayoutGrid','卡片视图')}${action('rows','Rows3','列表视图')}</div></div></div>
      ${last&&!state.q?`<button class="rd-resume" data-open="${esc(last.c.slug)}">${icon('Bookmark',17)}<b>继续阅读</b><span>${esc(displayName(last.c))}</span><small>第 ${last.p.page} 页</small>${icon('ArrowRight',15)}</button>`:''}
      <div class="rd-tools"><h2>${state.q?'搜索结果':onlyPins?'已置顶':'全部聊天'}</h2>${sort}</div>
      <div class="rd-cards ${mode}">${list.map((c,i)=>{
        const name=displayName(c),slug=esc(c.slug),pinned=pins.has(c.slug);
        const summary=[type(c), 'ID '+mark(c), fmt(c.messages)+' 条消息', fmt(c.media_files)+' 个媒体', fmt(c.pages)+' 页', '创建 '+fmtDate(c.imported_at),'最新消息 '+fmtTS(c.last_ts),'更新 '+fmtDate(c.updated_at)].join(' · ');
        return `<article class="rd-card">
        <button class="rd-open" data-open="${slug}" title="${esc(summary)}">
          <span class="rd-cover c${i%5}" data-cover="${slug}"><span>${esc([...name].slice(0,2).join(''))}</span></span>
          <span class="rd-copy"><strong dir="auto">${esc(name)}</strong><small>${type(c)} · ${esc(mark(c))}</small>
          <span class="rd-stats"><span>${icon('MessageSquare',14)}${fmt(c.messages)}</span><span>${icon('Images',15)}${fmt(c.media_files)}</span>
          ${c.missing?`<span class="rd-missing">缺 ${fmt(c.missing)}</span>`:''}
          <time>${esc(fmtDate(c.updated_at).split(' ')[0])}</time></span></span>
        </button><button class="rd-pin" data-pin="${slug}" title="${pinned?'取消置顶':'置顶聊天'}" aria-pressed="${pinned}" aria-label="${pinned?'取消置顶':'置顶'} ${esc(name)}">${icon('Pin',16)}</button>
        </article>`;
      }).join('')}</div>
      ${!list.length?`<div class="rd-empty">${icon('BookOpen',32)}<h2>${!LIB.chats.length?'暂无可浏览的聊天':state.q?'没有找到匹配的聊天':onlyPins?'还没有置顶聊天':'当前分组为空'}</h2>
        <p>${!LIB.chats.length?'请确认档案已生成，并在部署范围内。':onlyPins&&!state.q?'在档案卡片上点击图钉即可置顶。':'试试其他名称、分组或 ID。'}</p>
        ${LIB.chats.length?'<button id="rd-clear">查看全部档案</button>':''}</div>`:''}
    </div></div>`;
    bindSort();
    $('#rd-clear')?.addEventListener('click',()=>$('#rd-all').click());
    $('#rd-tiles').setAttribute('aria-pressed',String(!listMode));$('#rd-rows').setAttribute('aria-pressed',String(listMode));
    for(const k of ['tiles','rows'])$('#rd-'+k).onclick=()=>{listMode=k==='rows';storage.set('list',listMode);api.renderMain()};
    for(const el of $$('[data-open]',main))el.onclick=()=>api.selectChat(el.dataset.open);
    for(const el of $$('[data-pin]',main))el.onclick=()=>{
      const slug=el.dataset.pin;
      if(pins.has(slug))pins.delete(slug);else pins.add(slug);
      storage.set('pins',[...pins]);api.renderChatList();header(null);api.renderMain();
      $$('[data-pin]').find(n=>n.dataset.pin===slug)?.focus({preventScroll:true});
    };
    const search=$('#rd-search');
    search.oninput=e=>{
      if(e.isComposing)return;
      const start=search.selectionStart;
      state.q=search.value;homeScroll=0;$('[data-chat-search]').value=state.q;api.renderChatList();api.renderMain();
      const input=$('#rd-search');input.focus({preventScroll:true});input.setSelectionRange(start,start);
    };
    search.oncompositionend=()=>{if(search.isConnected)search.dispatchEvent(new Event('input'))};
    search.onkeydown=e=>{if(e.key==='Enter'&&!e.isComposing)main.querySelector('.rd-open')?.click()};
    observer?.disconnect();pending.clear();
    const nextObserver=new IntersectionObserver(entries=>{
      if(observer!==nextObserver)return;
      for(const item of entries){
        const el=item.target,c=index.get(el.dataset.cover);
        if(!item.isIntersecting||!c){pending.delete(el);continue}
        observer.unobserve(el);
        if(covers.has(c.slug))paint(el,c,covers.get(c.slug));
        else if(c.images||c.videos||c.media_files){pending.set(el,c);nextCover()}
      }
    },{root:$('.rd-home'),rootMargin:'120px'});
    observer=nextObserver;
    $$('.rd-cover',main).forEach(el=>observer.observe(el));
    $('.rd-home').scrollTop=homeScroll;
    $('.rd-home').onscroll=e=>homeScroll=e.currentTarget.scrollTop;
  }
  window.TAKReader={init,select,setHash,header,home,mediaControls,decorateList};
})();
