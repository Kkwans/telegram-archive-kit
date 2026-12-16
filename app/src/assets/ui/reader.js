// 映序 · independent media and conversation browser. No Prism shell on this page.
(() => {
  'use strict';
  const $ = (q,el=document) => el.querySelector(q);
  const $$ = (q,el=document) => [...el.querySelectorAll(q)];
  const icon = window.takIcon;
  const esc = v=>String(v??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'})[c]);
  const count = n=>Number(n||0).toLocaleString('zh-CN');
  const pad = n=>String(n).padStart(2,'0');
  const name = c=>c.display_name||c.name||c.slug;
  const day = ts=>{const d=new Date(ts*1000);return ts?`${d.getFullYear()}-${pad(d.getMonth()+1)}-${pad(d.getDate())}`:''};
  const duration = n=>n?[Math.floor(n/3600)||'',pad(Math.floor(n/60)%60),pad(n%60)].filter(Boolean).join(':'):'';
  function bytes(n){
    if(!n)return '';
    let k=0;while(n>=1024&&k<4){n/=1024;k++}
    return Number(n.toFixed(1))+' '+['B','KB','MB','GB','TB'][k];
  }
  const api = window.TAKMediaSource, fav = window.TAKFavorites;
  const lib = window.__TAK_LIBRARY__||{}, groups=lib.groups||[];
  const chats = (lib.chats||[]).filter(c=>c.slug&&!/[\/\\]/.test(c.slug)&&!['.','..'].includes(c.slug));
  const catalog = new Map(chats.map(c=>[c.slug,c]));
  const nameCounts=new Map();
  for(const c of chats)nameCounts.set(name(c),(nameCounts.get(name(c))||0)+1);
  const base = new URL('.',location.href).pathname;
  const read = (key,def)=>{try{return JSON.parse(localStorage.getItem('tak-reader-'+key))??def}catch{return def}};
  const write = (key,value)=>{try{localStorage.setItem('tak-reader-'+key,JSON.stringify(value));return true}catch{return false}};
  const pref=read('settings-v1',{});
  const limit=(v,a,b,def)=>Number.isFinite(v)?Math.min(b,Math.max(a,v)):def;
  const mobile=matchMedia('(max-width: 820px)');
  const timelineKey=()=>mobile.matches?'timeline-size-mobile':'timeline-size';
  const defaultSize=()=>mobile.matches?184:340;
  const settings={
    dark:pref.dark===true, font:limit(pref.font,13,23,15),
    size:limit(read(timelineKey(),null),84,400,defaultSize()),
    fit:read('timeline-fit','cover')==='contain'?'contain':'cover'
  };
  const modes={classic:'智能合并',original:'原版（严格）',reconstructed:'原版（还原）',minute:'同分钟合并',sender:'同发送者合并',media:'媒体批次合并'};
  const places={timeline:['GalleryVerticalEnd','时间线'],media:['Images','媒体库'],saved:['Heart','收藏'],recent:['History','最近看过']};
  const categories={all:'全部',image:'图片',video:'视频',audio:'音频',file:'文件'};
  const ordering={newest:'最新优先',oldest:'最早优先',large:'从大到小',small:'从小到大',long:'长视频优先',short:'短视频优先',az:'名称升序',za:'名称降序'};
  const root=$('#library'), popup=$('#popup'), view=$('#viewport'), wall=$('#wall'), query=$('#query');
  const zoom=$('#zoom'), rail=$('#rail'), railList=$('#rail-content'), stream=$('#stream');
  const pinned=new Set([read('pins',[])].flat().filter(s=>catalog.has(s)));
  const posKey=c=>'position:'+base+':'+c.slug+':'+(c.id||c.slug);
  const historyKey='views:'+base;
  let historyItems=read(historyKey,[]);
  if(!Array.isArray(historyItems))historyItems=[];
  historyItems=historyItems.filter(x=>Array.isArray(x)&&catalog.has(x[0])&&x[1]===catalog.get(x[0]).id).slice(0,160);
  const key=(c,r)=>JSON.stringify([c.slug,c.id,r.id,r.path]);
  const visual=r=>r.kind==='image'||r.kind==='video';
  let current,place='timeline',anchor='',focused=false,idxVisible=false;
  let loadToken=0,records=[],indexKind='all',railPage=0,lastActive='',sideOpen=read('index',true);
  let mounted=null;
  const mediaPages=new Map(),railOffsets=new Map();
  let mode=read('timeline-mode','classic');
  if(!Object.hasOwn(modes,mode))mode='classic';
  let type='all',sort=read('sort','newest'),caption=read('show-notes',false),fit=read('grid-fit',false);
  let since='',until='',onlyNotes=false,selecting=false,selected=new Map(),searchId=0;
  let result=[],chunk=0,changing=false,noticeTimer,sourceQuery='',sourceGroup='*';
  const batchSize=120;
  const labels=(el,t)=>{el.title=t;el.setAttribute('aria-label',t)};
  const pressed=(el,v)=>el.setAttribute('aria-pressed',String(!!v));
  const button=(action,symbol,title,extra='')=>`<button type="button" data-do="${action}" title="${esc(title)}" aria-label="${esc(title)}" ${extra}>${icon(symbol,17)}</button>`;
  const empty=(symbol,title,desc='',action='')=>`<div class="empty">${icon(symbol,32)}<strong>${esc(title)}</strong>${desc?`<span>${esc(desc)}</span>`:''}${action}</div>`;
  function notify(text){
    const box=$('#notice');
    clearTimeout(noticeTimer);$('span',box).textContent=text;box.hidden=false;
    noticeTimer=setTimeout(()=>box.hidden=true,2600);
  }
  function setMode(){
    document.documentElement.dataset.mode=settings.dark?'dark':'light';
    const btn=$('#scheme');btn.innerHTML=icon(settings.dark?'Sun':'Moon',19);
    labels(btn,settings.dark?'切换浅色':'切换深色');
    write('settings-v1',settings);
  }
  function track(c,r){
    const id=key(c,r);
    historyItems=[JSON.parse(id),...historyItems.filter(x=>JSON.stringify(x)!==id)].slice(0,160);
    write(historyKey,historyItems);
  }
  function railState(show){
    idxVisible=place==='timeline'&&!!current&&show;
    root.classList.toggle('with-index',idxVisible);
    const floating=idxVisible&&mobile.matches;
    $('#veil').hidden=!floating;
    rail.inert=!idxVisible;
    for(const node of [stream,$('#mast'),$('#toolrow')])node.inert=floating;
    $('#show-index').setAttribute('aria-expanded',String(idxVisible));
    $('#show-index').innerHTML=icon(idxVisible?'PanelRightClose':'PanelRightOpen',18)+'<span>媒体索引</span>';
    labels($('#show-index'),idxVisible?'收起媒体索引':'打开媒体索引');
    if(floating)$('#rail-close').focus();
  }
  function toggleIndex(show){
    if(!mobile.matches){sideOpen=show;write('index',show)}
    railState(show);if(!show)$('#show-index').focus();
  }
  function focus(on){
    focused=on;root.classList.toggle('focused',on);

    if(!on&&idxVisible&&mobile.matches)railState(false);
  }
  function openPanel(title,body,kind=''){
    popup.className=kind;popup.setAttribute('aria-label',title);
    popup.innerHTML=`<header><h2>${esc(title)}</h2>${button('close','X','关闭')}</header>${body}`;
    $('[data-do=close]',popup).onclick=()=>popup.close();
    if(!popup.open)popup.showModal();
  }
  function sourcePanel(){
    const sorters={updated_at:'更新时间',imported_at:'创建时间',last_ts:'最新消息',messages:'消息数',media_files:'媒体数'};
    const savedSort=read('source-sort','updated_at');
    let direction=read('source-order',-1)===1?1:-1;
    openPanel('选择聊天',`<label class="look">${icon('Search')}<input id="source-search" type="search" placeholder="搜索聊天名称或 ID" aria-label="搜索聊天名称或 ID" autocomplete="off"></label>
      <div class="switch-row"><select aria-label="按分组筛选" id="groups"><option value="*">全部分组</option><option value="-">未分组</option>
      ${groups.map(g=>`<option value="${esc(g.id)}">${esc(g.name)}</option>`).join('')}</select>
      <select aria-label="聊天排序" id="sort-source">${Object.entries(sorters).map(([id,l])=>`<option value="${id}">${l}</option>`).join('')}</select>
      ${button('order','ArrowDownWideNarrow','切换排序方向')}</div>
      <div id="sources"></div>`,'sources-panel');
    const list=$('#sources'),q=$('#source-search'),g=$('#groups'),k=$('#sort-source'),dir=$('[data-do=order]');
    q.value=sourceQuery;g.value=sourceGroup;k.value=Object.hasOwn(sorters,savedSort)?savedSort:'updated_at';
    function render(){
      sourceQuery=q.value;sourceGroup=g.value;
      const filtered=chats.filter(c=>(g.value==='*'||(c.group_id||'-')===g.value)&&
        [name(c),c.name,c.id].join(' ').toLowerCase().includes(q.value.toLowerCase().trim()));
      const cmp=new Intl.Collator('zh-CN',{numeric:true});
      filtered.sort((a,b)=>Number(pinned.has(b.slug))-Number(pinned.has(a.slug))||direction*cmp.compare(String(a[k.value]||''),String(b[k.value]||'')));
      dir.innerHTML=icon(direction===1?'ArrowUpNarrowWide':'ArrowDownWideNarrow',18);
      labels(dir,direction===1?'当前升序，切换降序':'当前降序，切换升序');
      list.innerHTML=filtered.map(c=>`<div class="source-row ${current===c?'active':''}" data-slug="${esc(c.slug)}">
      <button class="switch" title="${esc(name(c))} · ID ${esc(c.id||c.slug)}"><span class="monogram">${esc(Array.from(name(c))[0])}</span><span><b>${esc(name(c))}</b>
      <small>${count(c.messages)} 条消息 · ${count(c.media_files)} 个媒体</small><small class="source-id" ${nameCounts.get(name(c))>1?'':'hidden'}>ID ${esc(c.id||c.slug)}</small></span></button>
      ${button('pin',pinned.has(c.slug)?'PinOff':'Pin',(pinned.has(c.slug)?'取消置顶 ':'置顶 ')+name(c),`aria-pressed="${pinned.has(c.slug)}"`)}</div>`).join('')||empty('Search','没有匹配的聊天');
    }
    list.onclick=e=>{
      const row=e.target.closest('[data-slug]');if(!row)return;
      const slug=row.dataset.slug;
      if(e.target.closest('[data-do=pin]')){
        if(pinned.has(slug))pinned.delete(slug);else pinned.add(slug);
        write('pins',[...pinned]);render();return;
      }
      popup.close();navigate(catalog.get(slug),place==='timeline'?'timeline':'media');
    };
    dir.onclick=()=>{direction*=-1;write('source-order',direction);render()};
    k.onchange=()=>{write('source-sort',k.value);render()};g.onchange=q.oninput=render;
    q.onkeydown=e=>{
      if(e.key==='Enter'&&!e.isComposing){
        e.preventDefault();list.querySelector('.switch')?.click();
      }
    };
    render();q.focus();q.select();
  }

  // Only one conversation is mounted. Switching surfaces keeps the conversation and its scroll position alive.
  function refreshMedia(c){
    const token=++loadToken;
    records=[];lastActive='';railPage=0;mediaPages.clear();
    $('#rail-count').textContent='';$('#rail-tabs').replaceChildren();
    $('#rail-play').disabled=true;
    railList.innerHTML='<div class="loading">正在读取媒体…</div>';
    api.load(c).then(rows=>{
      if(token!==loadToken)return;
      records=rows;
      for(const row of rows)mediaPages.set(row.id,row.page);
      renderRail();highlight(anchor,true);
    }).catch(()=>{
      if(token!==loadToken)return;
      railList.innerHTML=empty('CloudOff','媒体索引暂不可用','', '<button class="secondary">重试</button>');
      $('button',railList).onclick=()=>{api.invalidate(c);refreshMedia(c)};
    });
  }
  const rowUrl=(c,r)=>api.url(c,r.thumb)||(r.kind==='image'?api.url(c,r.path):'');
  function poster(c,r){
    const url=rowUrl(c,r);
    const fallback=icon(r.kind==='video'?'Film':'ImageOff',21);
    return `<span class="poster">${fallback}${url?`<img alt="" src="${esc(url)}" loading="lazy" decoding="async">`:''}</span>`+
      (r.kind==='video'?`<span class="duration">${icon('Play',11)}${duration(r.dur)}</span>`:'');
  }
  function pageButtons(n,total){
    if(total<=1)return '';
    return `<div class="turn">${button('prev','ChevronLeft','上一页',n?'':'disabled')}<label><input type="number" min="1" max="${total}" value="${n+1}" aria-label="跳转页码"> / ${total}</label>${button('next','ChevronRight','下一页',n===total-1?'disabled':'')}</div>`;
  }
  function bindTurn(host,move,number,max){
    const turn=$('.turn',host);if(!turn)return;
    $('[data-do=prev]',turn).onclick=()=>move(number-1);
    $('[data-do=next]',turn).onclick=()=>move(number+1);
    const input=$('input',turn);
    input.onchange=()=>{const n=+input.value;if(Number.isInteger(n)&&n>0&&n<=max)move(n-1);else input.value=number+1};
    input.onkeydown=e=>{if(e.key==='Enter')input.blur()};
  }
  // Avoid a single thumbnail on every line for sparse diaries and mixed favorites.
  function dateLabels(rows,expected) {
    const dates=rows.map(r=>day(r.ts));
    for(const length of [10,7,4]){
      const values=dates.map(d=>d.slice(0,length));
      const groups=new Set(values).size;
      if(groups===1||values.length>=groups*expected){
        return values.map(v=>v.replace(/^(\d{4})(?:-0?(\d+))?(?:-0?(\d+))?$/,(_,y,m,d)=>
          y+' 年'+(m?' '+m+' 月':'')+(d?' '+d+' 日':'')));
      }
    }
    return dates.map(()=>'全部媒体');
  }
  let railRows=[];
  function renderRail(){
    const media=records.filter(visual);
    $('#rail-count').textContent=count(media.length);
    $('#rail-tabs').innerHTML=[['all','全部'],['image','图片'],['video','视频'],['saved','收藏']].map(([id,text])=>
      `<button data-kind="${id}" aria-pressed="${indexKind===id}">${id==='saved'?icon('Heart',14):''}${text}</button>`).join('');
    railRows=media.filter(r=>indexKind==='all'||(indexKind==='saved'?fav.has(current,r):r.kind===indexKind));
    railOffsets.clear();
    railRows.forEach((r,i)=>{if(!railOffsets.has(r.id))railOffsets.set(r.id,i)});
    $('#rail-play').disabled=!railRows.length;
    const n=Math.ceil(railRows.length/90);
    railPage=Math.max(0,Math.min(railPage,n-1));
    const offset=railPage*90;
    let html='',previous=null;
    const batch=railRows.slice(offset,offset+90),labels=dateLabels(batch,2.5);
    batch.forEach((r,i)=>{
      const date=labels[i];
      if(date!==previous){
        if(date!=='全部媒体')html+=`<h3>${date||'无日期'}</h3>`;
        previous=date;
      }
      html+=`<button class="rail-item" data-i="${offset+i}" data-id="${esc(r.id)}" title="${esc('定位原消息 · '+(r.caption||r.name))}" aria-label="${esc('定位 '+r.name)}" aria-current="${lastActive===r.id}">
      ${poster(current,r)}<span class="loved" ${fav.has(current,r)?'':'hidden'}>${icon('Heart',13)}</span></button>`;
    });
    railList.innerHTML=html?`<div class="rail-grid">${html}</div>${pageButtons(railPage,n)}`:empty(indexKind==='saved'?'Heart':'Images',indexKind==='saved'?'这个聊天还没有收藏':'暂无对应影像');
    bindTurn(railList,x=>{railPage=x;renderRail();railList.scrollTop=0},railPage,n);
  }
  function highlight(msg,reveal=false){
    if(!msg||!railRows.length)return;
    const i=railOffsets.get(msg);
    if(i===undefined)return;
    const target=Math.floor(i/90);
    if(target!==railPage&&reveal){railPage=target;renderRail()}
    if(msg===lastActive&&!reveal)return;
    lastActive=msg;
    $$('.rail-item',railList).forEach(b=>b.setAttribute('aria-current',String(b.dataset.id===msg)));
    const active=$('[aria-current=true]',railList);
    if(!active||!idxVisible||mobile.matches)return;
    const a=active.getBoundingClientRect(),b=railList.getBoundingClientRect();
    if(a.top<b.top||a.bottom>b.bottom)railList.scrollTop+=a.top-b.top-b.height/3;
  }
  $('#rail-tabs').onclick=e=>{
    const b=e.target.closest('[data-kind]');if(!b)return;
    indexKind=b.dataset.kind;railPage=0;renderRail();railList.scrollTop=0;
  };
  railList.onclick=e=>{
    const b=e.target.closest('[data-i]');if(!b)return;
    if(mobile.matches)toggleIndex(false);
    flow.jump(railRows[+b.dataset.i].id);highlight(railRows[+b.dataset.i].id,true);
  };
  function changeFavorite(c,row){
    const added=fav.toggle(c,row);
    notify((added?'已加入收藏':'已取消收藏')+(fav.persisted()?'':'，仅本次有效'));
  }
  function openCinema(sequence,idx,autoplay=false){
    const movie=sequence.map(({c,r})=>({
      type:r.kind,src:api.url(c,r.path),thumb:rowUrl(c,r),msgId:r.id,page:r.page,
      caption:r.caption,name:r.name,size:r.size,dur:r.dur,source:name(c),ts:r.ts,c,r
    }));
    if(!movie.length)return;
    $$('audio,video',root).forEach(v=>v.pause());
    window.TAKLightbox.open(movie,idx,{
      autoplay,
      isFavorite:({c,r})=>fav.has(c,r),
      onFavorite:({c,r})=>fav.toggle(c,r),
      onChange:({c,r})=>track(c,r),
      onJump:({c,r})=>navigate(c,'timeline',r.id),
      onClose:()=>{if(place==='recent'||place==='saved')collect(true)}
    });
  }
  function viewPhoto(row){
    const c=current;
    const images=records.filter(visual);
    const i=images.findIndex(r=>r.id===row.id&&r.path===row.path);
    if(i>=0)openCinema(images.map(r=>({c,r})),i);
    else openCinema([{c,r:row}],0);
  }
  $('#rail-play').onclick=()=>openCinema(railRows.map(r=>({c:current,r})),Math.max(0,railRows.findIndex(r=>r.id===lastActive)),true);
  $('#rail-expand').onclick=()=>{navigate(current,'media');type=indexKind==='saved'?'all':indexKind;applyFilters()};
  function syncHearts(){
    flow.updateFavorites();
    if(indexKind==='saved'&&current)renderRail();
    else for(const el of $$('.rail-item',railList))$('.loved',el).hidden=!fav.has(current,railRows[+el.dataset.i]);
    if(place==='saved'&&!window.TAKLightbox.isOpen())collect(true);
    else for(const el of $$('[data-fav]',wall)){
      const it=result[+el.dataset.fav];if(!it)continue;
      const loved=fav.has(it.c,it.r);pressed(el,loved);labels(el,loved?'取消收藏':'收藏');
    }
  }
  fav.subscribe(()=>{if(!changing)syncHearts()});

  // The history, favorites and media tabs use the same sequence as the viewer.
  // Only favorites/history need more than the selected chat, and load on demand.
  let pool=[],scan=0,errors=0;
  const returnPoints=new Map();
  const surfaceKey=()=>place==='media'?place+':'+current?.slug:place;
  async function collect(keep=false,previous=null){
    const id=++scan,screen=place;
    const targets=screen==='recent'?chats.filter(c=>historyItems.some(x=>x[0]===c.slug)):
      screen==='saved'?chats.filter(c=>fav.count(c)):current?[current]:[];
    let cursor=0;
    const data=[];
    if(!keep){wall.innerHTML='<div class="loading">正在整理媒体…</div>';$('#end').replaceChildren();view.scrollTop=0}
    let failed=0;
    async function next(){
      while(cursor<targets.length&&id===scan){
        const c=targets[cursor++];
        try{
          const rows=await api.load(c);
          for(const r of rows){
            if(screen==='saved'&&!fav.has(c,r))continue;
            if(screen==='recent'&&!visual(r))continue;
            data.push({c,r});
          }
        }catch{failed++}
      }
    }
    await Promise.all([next(),next()]);
    if(id!==scan)return;
    errors=failed;
    if(screen==='recent'){
      const byKey=new Map(data.map(({c,r})=>[key(c,r),{c,r}]));
      pool=historyItems.map(x=>byKey.get(JSON.stringify(x))).filter(Boolean);
    }else pool=data;
    if(previous)chunk=previous.chunk;
    applyFilters(keep||!!previous);
    if(previous)view.scrollTop=previous.top;
  }
  function applyFilters(keep=false){
    const q=query.value.trim().toLowerCase();
    const counts={all:0,image:0,video:0,audio:0,file:0};
    result=pool.filter(({c,r})=>{
      if(onlyNotes&&!r.caption?.trim())return false;
      if((since||until)&&(!r.ts||(since&&day(r.ts)<since)||(until&&day(r.ts)>until)))return false;
      if(q&&![r.name,r.caption,r.author,r.id,name(c),c.id].some(v=>String(v??'').toLowerCase().includes(q)))return false;
      counts.all++;counts[r.kind]++;
      return type==='all'||type===r.kind;
    });
    if(place!=='recent')result.sort(({r:a},{r:b})=>{
      if(sort==='oldest')return a.ts-b.ts||Number(a.id)-Number(b.id);
      if(sort==='large'||sort==='small')return (b.size-a.size)*(sort==='large'?1:-1);
      if(sort==='long'||sort==='short')return (!!b.dur-!!a.dur)||(b.dur-a.dur)*(sort==='long'?1:-1);
      if(sort==='az'||sort==='za')return a.name.localeCompare(b.name,'zh-CN',{numeric:true})*(sort==='az'?1:-1);
      return b.ts-a.ts||Number(b.id)-Number(a.id);
    });
    $('#types').innerHTML=Object.entries(categories).filter(([id])=>id==='all'||counts[id]||type===id).map(([id,title])=>
      `<button data-type="${id}" aria-pressed="${type===id}">${title}<span>${count(counts[id])}</span></button>`).join('');
    $('#play').disabled=!result.some(x=>visual(x.r));
    $('#choose').disabled=!result.length&&!selecting;
    pressed($('#filters'),since||until||onlyNotes||sort!=='newest'&&place!=='recent');
    $('#status').innerHTML=errors?`有 ${errors} 个聊天未能读取 <button class="secondary">重试</button>`:'';
    if(errors)$('#status button').onclick=()=>collect(true);
    if(!keep)chunk=0;
    drawMedia(keep);
  }
  function drawMedia(keep=false){
    const total=Math.ceil(result.length/batchSize),scroll=keep?view.scrollTop:0;
    chunk=Math.max(0,Math.min(total-1,chunk));
    const offset=chunk*batchSize;
    let last=null,html='';
    const part=result.slice(offset,offset+batchSize);
    const dates=dateLabels(part.map(x=>x.r),4);
    for(const [i,{c,r}] of part.entries()){
      const idx=offset+i,isVisual=visual(r),loved=fav.has(c,r);
      const date=place==='recent'?'最近看过':sort==='oldest'||sort==='newest'?dates[i]:ordering[sort];
      if(date!==last){
        last=date;
        html+=`<h2 class="stamp">${esc(date||'无日期')}</h2>`;
      }
      const meta=isVisual?poster(c,r):`<span class="doc">${icon(r.kind==='audio'?'Music':'FileText',31)}<b>${esc(r.name)}</b><small>${bytes(r.size)} ${duration(r.dur)}</small></span>`;
      const selectedNow=selected.has(key(c,r));
      html+=`<div class="shot" data-id="${idx}" data-selected="${selectedNow}">
        <button class="see" data-open="${idx}" aria-label="${esc((selecting?'选择 ':'查看 ')+r.name)}" title="${esc([r.caption,r.name,name(c)].filter(Boolean).join('\n'))}">${meta}
        ${selecting?`<span class="pick">${icon('Check',16)}</span>`:''}</button>
        <button class="love" data-fav="${idx}" title="${loved?'取消收藏':'收藏'}" aria-label="${loved?'取消收藏':'收藏'}" aria-pressed="${loved}">${icon('Heart',17)}</button>
        ${button('locate','MessagesSquare','查看原消息')}
        ${place!=='media'?`<span class="source-note">${esc(name(c))}</span>`:''}
        ${caption&&isVisual?`<p>${esc(r.caption||r.name)}</p>`:''}</div>`;
    }
    const filtered=!!(query.value||onlyNotes||since||until||type!=='all');
    wall.innerHTML=html||empty(filtered?'Search':place==='saved'?'Heart':'Images',filtered?'没有符合条件的内容':place==='saved'?'还没有收藏':place==='recent'?'还没有观看记录':'这个聊天暂无媒体',
      filtered?'':place==='saved'?'在时间线、媒体库或灯箱点爱心，这里就能找到。':place==='recent'?'打开过的照片和视频会显示在这里。':'消息仍可以在时间线中查看。',
      `<button class="secondary" data-reset>${filtered?'清除筛选':'去时间线'}</button>`);
    $('#end').innerHTML=pageButtons(chunk,total);
    bindTurn($('#end'),p=>{chunk=p;drawMedia()},chunk,total);
    view.scrollTop=scroll;
    $('#up').hidden=view.scrollTop<250;
  }
  function startSelection(start){
    selecting=start;selected.clear();root.classList.toggle('selecting',start);
    pressed($('#choose'),start);refreshSelection();drawMedia(true);
  }
  function refreshSelection(){
    const el=$('#selection');el.hidden=!selecting;
    if(!selecting)return;
    el.innerHTML=`<strong>已选 ${selected.size} 项</strong><button data-which="page">选中本页</button><button data-which="save" ${selected.size?'':'disabled'}>${place==='saved'?'移出收藏':'加入收藏'}</button><button data-which="cancel">取消</button>`;
  }
  $('#selection').onclick=e=>{
    const what=e.target.closest('button')?.dataset.which;
    if(what==='page'){
      for(const x of result.slice(chunk*batchSize,(chunk+1)*batchSize))selected.set(key(x.c,x.r),x);
      refreshSelection();drawMedia(true);
    }else if(what==='save'){
      const byChat=new Map();
      for(const {c,r} of selected.values()){
        if(!byChat.has(c))byChat.set(c,[]);
        byChat.get(c).push(r);
      }
      const save=place!=='saved';
      changing=true;
      let ok=true;
      try{for(const [c,rows] of byChat)if(!fav.setMany(c,rows,save))ok=false}finally{changing=false}
      notify((save?'已加入收藏':'已移出收藏')+' · '+selected.size+' 项'+(ok?'':'，仅本次有效'));
      startSelection(false);syncHearts();
    }else if(what==='cancel')startSelection(false);
  };
  function showFile(c,r){
    const d=$('#audio-sheet');
    const href=esc(api.url(c,r.path));
    d.innerHTML=`<header><h2>${r.kind==='audio'?'播放音频':'文件详情'}</h2>${button('close','X','关闭')}</header>
    <strong>${esc(r.name)}</strong><p>${esc(r.caption)}</p>
    ${r.kind==='audio'?`<audio controls autoplay src="${href}"></audio>`:''}
    <footer><button class="secondary">原消息</button><a class="primary" href="${href}" download="${esc(r.name)}">下载 ${bytes(r.size)}</a></footer>`;
    $('header button',d).onclick=()=>d.close();$('footer button',d).onclick=()=>{d.close();navigate(c,'timeline',r.id)};
    d.onclose=()=>{$('audio',d)?.pause();d.replaceChildren()};
    d.showModal();
  }
  wall.onclick=e=>{
    if(e.target.closest('[data-reset]')){if(!result.length&&!query.value&&!onlyNotes&&!since&&!until&&type==='all')navigate(current,'timeline');else resetFilters();return}
    const tile=e.target.closest('.shot');if(!tile)return;
    const x=result[+tile.dataset.id],{c,r}=x;
    if(selecting){
      const k=key(c,r);if(selected.has(k))selected.delete(k);else selected.set(k,x);
      tile.dataset.selected=String(selected.has(k));refreshSelection();
    }else if(e.target.closest('[data-fav]'))changeFavorite(c,r);
    else if(e.target.closest('[data-do=locate]'))navigate(c,'timeline',r.id);
    else if(visual(r)){const pictures=result.filter(x=>visual(x.r));openCinema(pictures,pictures.indexOf(x))}
    else showFile(c,r);
  };
  function scaleMedia(){
    document.documentElement.style.setProperty('--tile',zoom.value+'px');
    zoom.title='预览图大小 · '+zoom.value+' px';
    wall.classList.toggle('contain',!!fit);
    pressed($('#caption'),caption);
    labels($('#caption'),caption?'隐藏媒体说明':'显示媒体说明');
  }
  function keepTile(fn){
    const top=view.getBoundingClientRect().top;
    const first=$$('.shot',wall).find(x=>x.getBoundingClientRect().bottom>top);
    const pos=first?.offsetTop;
    fn();if(first?.isConnected)view.scrollTop+=first.offsetTop-pos;
  }
  function resetFilters(){
    query.value='';type='all';since=until='';onlyNotes=false;sort='newest';applyFilters();
  }
  const tileKey=()=>mobile.matches?'tile-mobile':'tile-size';
  function resetZoom(){
    const minTile=mobile.matches?Math.floor(Math.min(154,(innerWidth-42)/3)/4)*4:200;
    zoom.value=limit(read(tileKey(),null),84,400,minTile);scaleMedia();
  }
  resetZoom();
  zoom.oninput=()=>keepTile(scaleMedia);zoom.onchange=()=>write(tileKey(),+zoom.value);
  query.oninput=()=>{clearTimeout(searchId);searchId=setTimeout(()=>applyFilters(),90)};
  view.onscroll=()=>$('#up').hidden=view.scrollTop<250;
  $('#types').onclick=e=>{const v=e.target.closest('button')?.dataset.type;if(v){type=v;applyFilters()}};
  $('#choose').onclick=()=>startSelection(!selecting);
  $('#caption').onclick=()=>{caption=!caption;write('show-notes',caption);scaleMedia();drawMedia(true)};
  $('#play').onclick=()=>{
    const pictures=result.filter(x=>visual(x.r));
    const next=$$('.shot').find(el=>el.getBoundingClientRect().bottom>view.getBoundingClientRect().top&&visual(result[+el.dataset.id].r));
    openCinema(pictures,next?pictures.indexOf(result[+next.dataset.id]):0,true);
  };

  function locateDate(){
    const data=window.TAKCalendar.calendarData(flow.messages(),flow.currentID()||anchor);
    openPanel('按日期定位','<div class="cal"></div>','date-panel');
    window.TAKCalendar.mount(popup,data,row=>rowUrl(current,row),id=>flow.jump(id));
  }
  function searchMessages(term=''){
    const rows=flow.messages();
    openPanel('查找消息',`<label class="look">${icon('Search')}
      <input type="search" aria-label="查找消息" placeholder="搜索文字、发送者、文件名或消息 ID" autocomplete="off" value="${esc(term)}"></label>
      <div id="result-info"></div><div id="hits" class="choices"></div>`,'search-panel');
    const input=$('input',popup),list=$('#hits');
    let matches=[],active=-1;
    function paint(){
      const max=matches.length,part=matches.slice(list.children.length,list.children.length+60);
      list.insertAdjacentHTML('beforeend',part.map(m=>{
        const preview=m.media?.find(visual);
        const url=preview&&rowUrl(current,preview);
        const summary=m.entities?.some(x=>x.type==='spoiler')?'剧透内容':m.text||m.media?.map(x=>x.name).join('、')||'媒体消息';
        return `<button data-match="${esc(m.id)}">
        ${url?`<img loading="lazy" alt="" src="${esc(url)}">`:''}
        <b>${esc(m.from||name(current))}</b><small>${esc(day(m.ts)+' · #'+m.id)}</small>
        <span>${esc(summary.slice(0,230))}</span></button>`;
      }).join(''));
      $('#result-info').textContent=max?count(max)+' 条消息':'没有匹配的结果';
    }
    function search(){
      const q=input.value.trim().toLowerCase();
      matches=rows.filter(m=>!q||[m.text,m.from,m.id,...(m.media||[]).map(r=>r.name)].some(v=>String(v||'').toLowerCase().includes(q)));
      active=-1;list.replaceChildren();paint();list.scrollTop=0;
    }
    list.onclick=e=>{const b=e.target.closest('[data-match]');if(b){popup.close();flow.jump(b.dataset.match)}};
    list.onscroll=()=>{if(list.scrollTop+list.clientHeight>list.scrollHeight-140)paint()};
    input.oninput=search;input.onkeydown=e=>{
      if(e.isComposing)return;
      // Closing the dialog returns focus to the opener. Do not let the
      // same Enter also activate that button and immediately reopen it.
      if(e.key==='Enter'){e.preventDefault();list.children[Math.max(0,active)]?.click();return}
      if(['ArrowUp','ArrowDown'].includes(e.key)){
        e.preventDefault();list.children[active]?.classList.remove('active');
        active=limit(active+(e.key==='ArrowDown'?1:-1),0,matches.length-1,0);
        if(active>=list.children.length)paint();
        const el=list.children[active];el?.classList.add('active');el?.scrollIntoView({block:'nearest'});
      }
    };
    search();input.focus();input.select();
  }
  const flow=window.createTimeline(stream,{
    getMode:()=>mode,settings,notify,onTag:text=>searchMessages(text),
    onOpen:r=>visual(r)?viewPhoto(r):showFile(current,r),onHeart:r=>changeFavorite(current,r),
    onPosition(c,id,reveal){
      if(c!==current)return;
      anchor=id;highlight(id,reveal);
      const pos={msg:id,page:mediaPages.get(id)||1,time:Date.now()};
      write(posKey(c),pos);
    }
  });
  function applyStyle(){
    stream.style.setProperty('--reader-size',settings.size+'px');stream.style.setProperty('--reader-font',settings.font+'px');
    stream.style.setProperty('--reader-fit',settings.fit);
    write(timelineKey(),settings.size);write('timeline-fit',settings.fit);write('settings-v1',settings);
  }
  const slider=(key,title,min,max,step,value)=>`<label class="slider"><span>${title}</span><output>${value} px</output><input data-slider="${key}" aria-label="${title}" type="range" min="${min}" max="${max}" step="${step}" value="${value}"></label>`;
  function displayOptions(){
    const isFlow=place==='timeline';
    openPanel('显示设置',`<div class="option-body">${isFlow?
      slider('size','图片与视频大小',84,400,4,settings.size)+slider('font','文字大小',13,23,1,settings.font):
      slider('zoom','预览图大小',84,400,4,+zoom.value)}
      <div class="field"><span>预览方式</span><div id="fits"><button data-fit="contain">完整</button><button data-fit="cover">填满</button></div></div>
      ${isFlow?'':'<label class="field">显示媒体说明<input id="notes" type="checkbox"></label>'}</div>
      <footer><button class="secondary" id="reset">恢复默认</button><button class="primary" id="done">完成</button></footer>`);
    const update=()=>{for(const b of $$('[data-fit]',popup))pressed(b,b.dataset.fit===(isFlow?settings.fit:fit?'contain':'cover'))};
    update();
    for(const el of $$('input[type=range]',popup))el.oninput=()=>{
      const k=el.dataset.slider;el.previousElementSibling.value=el.value+' px';
      if(isFlow)flow.retain(()=>{settings[k]=+el.value;applyStyle()});
      else{zoom.value=el.value;zoom.oninput();zoom.onchange()}
    };
    $('#fits').onclick=e=>{
      const next=e.target.dataset.fit;if(!next)return;
      if(isFlow)flow.retain(()=>{settings.fit=next;applyStyle()});
      else{fit=next==='contain';write('grid-fit',fit);scaleMedia()}
      update();
    };
    if(!isFlow){$('#notes').checked=caption;$('#notes').onchange=$('#caption').onclick}
    $('#done').onclick=()=>popup.close();
    $('#reset').onclick=()=>{
      if(isFlow)flow.retain(()=>{Object.assign(settings,{size:defaultSize(),font:15,fit:'cover'});applyStyle()});
      else{zoom.value=mobile.matches?108:200;zoom.onchange();fit=false;write('grid-fit',false);caption=false;write('show-notes',false);scaleMedia();drawMedia(true)}
      displayOptions();
    };
  }
  function filters(){
    openPanel('筛选和排序',`<div class="option-body">
      ${place==='recent'?'':`<label class="field">排序<select id="sort">${Object.entries(ordering).map(([id,t])=>`<option value="${id}">${t}</option>`).join('')}</select></label>`}
      <label class="field">只看有说明的媒体<input id="with-notes" type="checkbox"></label>
      ${[['since','开始日期'],['until','结束日期']].map(([id,title])=>`<label class="field">${title}
        <span class="date-control"><input type="date" id="${id}" aria-label="${title}">
        <span aria-hidden="true">不限</span>${icon('CalendarDays',17)}</span></label>`).join('')}
      <small role="alert"></small></div>
      <footer><button class="secondary" id="reset">重置</button><button class="primary" id="done">应用</button></footer>`);
    if($('#sort'))$('#sort').value=sort;
    $('#with-notes').checked=onlyNotes;$('#since').value=since;$('#until').value=until;
    for(const field of $$('.date-control input',popup)){
      const sync=()=>field.parentElement.classList.toggle('empty-date',!field.value);
      field.oninput=sync;sync();
    }
    $('#done').onclick=()=>{
      const a=$('#since').value,b=$('#until').value;
      if(a&&b&&a>b){$('[role=alert]',popup).textContent='结束日期不能早于开始日期';return}
      since=a;until=b;onlyNotes=$('#with-notes').checked;
      sort=$('#sort')?.value||sort;write('sort',sort);
      popup.close();applyFilters();
    };
    $('#reset').onclick=()=>{popup.close();resetFilters()};
  }
  function info(){
    const c=current;if(!c)return;
    const fields=[['聊天名称',c.name],['聊天 ID',c.id],['分组',groups.find(g=>g.id===c.group_id)?.name||'未分组'],['消息',count(c.messages)],
      ['图片 / 视频',count(c.images)+' / '+count(c.videos)],['音频 / 文件',count(c.audio)+' / '+count(c.files)],['缺失媒体',count(c.missing)],
      ['最早消息',day(c.first_ts)],['最新消息',day(c.last_ts)],['更新于',c.updated_at&&new Date(c.updated_at).toLocaleString('zh-CN')]];
    openPanel('聊天详情','<dl>'+fields.map(([k,v])=>`<dt>${k}</dt><dd>${esc(v||'—')}</dd>`).join('')+'</dl>');
  }
  function mergeOptions(){
    const tips=['紧邻的同一发送者消息分组呈现','仅保留 Telegram 记录的相册','保留原相册，并识别连续的文档','同一发送者在同一分钟内的消息','同一发送者一小时内的相邻消息','同一发送者三分钟内的连续媒体'];
    openPanel('消息合并方式','<div class="choices">'+Object.entries(modes).map(([id,v],i)=>
      `<button data-mode-choice="${id}" aria-pressed="${id===mode}"><b>${v}</b>${id===mode?icon('Check'):''}<span>${tips[i]}</span></button>`).join('')+'</div>');
    $('.choices',popup).onclick=e=>{
      const v=e.target.closest('button')?.dataset.modeChoice;if(!v)return;
      mode=v;write('timeline-mode',mode);popup.close();flow.regroup();updateChrome();
    };
  }
  function more(){
    const list=new Set(window.__TAK_THEMES__||[]),suffix=current?'#chat='+encodeURIComponent(current.slug):'';
    const link=(href,sym,label)=>`<a href="${href}${suffix}">${icon(sym,18)}${label}${icon('ArrowUpRight',15)}</a>`;
    const option=(id,sym,title)=>`<button data-option="${id}">${icon(sym,18)}${title}</button>`;
    openPanel('更多选项',`<div class="menu-list">
      ${current?option('source','MessagesSquare','切换聊天')+option('info','Info','聊天详情'):''}
      ${place==='timeline'&&current?option('first','ArrowUp','最早的消息')+option('last','ArrowDown','最新的消息')+option('focus','Maximize','专注浏览')+option('mode','Rows3','消息合并方式'):''}
      ${option('theme',settings.dark?'Sun':'Moon',settings.dark?'切换浅色':'切换深色')}
      ${place!=='timeline'?option('multi','CircleCheck','多选收藏')+option('display','SlidersHorizontal','显示设置'):''}
      ${list.has('gallery')?link('gallery.html','Aperture','拾光 · 轻享版'):''}
      ${list.has('classic')?link('index.html','Archive','经典版 · Prism Archive'):''}
      ${current?`<a href="reader.html${suffix}${anchor?'&amp;msg='+encodeURIComponent(anchor):''}" target="_blank" rel="noopener">${icon('ExternalLink')}在新窗口打开当前位置</a>`:''}
    </div>`,'compact');
    $('.menu-list',popup).onclick=e=>{
      const item=e.target.closest('button')?.dataset.option;
      if(!item)return;
      popup.close();
      const commands={source:sourcePanel,info,first:()=>flow.jump(flow.messages()[0]?.id),last:()=>flow.jump(flow.messages().at(-1)?.id),
        focus:()=>focus(true),mode:mergeOptions,theme:()=>$('#scheme').click(),multi:()=>startSelection(true),display:displayOptions};
      commands[item]();
    };
  }
  function updateChrome(){
    root.dataset.place=place;
    for(const el of $$('[data-place-id]'))el.setAttribute('aria-current',String(place===el.dataset.placeId));
    const heading=$('#scope'),single=place==='timeline'||place==='media';
    heading.disabled=!single||!chats.length;
    heading.innerHTML=single&&current?`<span class="monogram">${esc(Array.from(name(current))[0])}</span><span class="title"><b>${esc(name(current))} ${icon('ChevronDown',16)}</b>
     <small>${nameCounts.get(name(current))>1?'ID '+esc(current.id||current.slug):count(current.messages)+' 条消息 &nbsp;·&nbsp; '+count(current.media_files)+' 个媒体'}</small></span>`:
      `<b>${single?'尚无聊天':places[place][1]}</b>`;
    heading.title=single&&current?name(current)+' · ID '+(current.id||current.slug)+' · 切换聊天':'';
    $('#details').hidden=!single||!current;
    $('#timeline-tools').hidden=!current;
    document.title=(current&&single?name(current):places[place][1])+' · 映序';
    $('#merge').innerHTML=icon('Rows3',17)+'<span>'+modes[mode]+'</span>';
    labels($('#merge'),'消息合并方式 · '+modes[mode]);
    $('#scope').setAttribute('aria-label',single&&current?'切换聊天 · '+name(current):places[place][1]);
  }
  function navigate(c,where='timeline',id='',restore=false){
    const changed=c!==current;
    const was=place;
    if(was!=='timeline'&&current){
      returnPoints.set(surfaceKey(),{type,query:query.value,since,until,onlyNotes,chunk,top:view.scrollTop});
    }
    if(was==='timeline'&&current&&(changed||where!==place))flow.remember();
    if(changed||where!==place)$$('audio,video',stream).forEach(v=>v.pause());
    focus(false);clearTimeout(searchId);scan++;popup.close();
    if(selecting)startSelection(false);
    root.classList.remove('searching');
    place=where;current=c;
    if(!restore){
      const hash=new URLSearchParams();
      if(c)hash.set('chat',c.slug);
      if(where!=='timeline')hash.set('view',where);
      if(id)hash.set('msg',id);
      if(location.hash!=='#'+hash)try{history.pushState(null,'','#'+hash)}catch{location.hash=hash}
    }
    if(changed&&c){
      anchor='';indexKind='all';railRows=[];write('last:'+base,c.slug);
      ++loadToken;mounted=null;records=[];mediaPages.clear();
    }
    updateChrome();railState(!mobile.matches&&sideOpen);
    if(!c){
      const message=empty('Images','没有可浏览的聊天','请选择要发布的聊天，或先完成归档。');
      stream.innerHTML=message;wall.innerHTML=message;$('#tools').hidden=true;
      return;
    }
    if(where==='timeline'){
      if(mounted!==c){
        mounted=c;refreshMedia(c);
        const saved=read(posKey(c),null)||read('position:'+c.slug+':'+(c.id||c.slug),null);
        flow.load(c,id||saved?.msg||'',!!id);
      }else if(id)flow.jump(id);
      if(was!=='timeline'&&!id)highlight(anchor,true);
    }else{
      const previous=returnPoints.get(surfaceKey());
      type=previous?.type||'all';query.value=previous?.query||'';
      since=previous?.since||'';until=previous?.until||'';onlyNotes=!!previous?.onlyNotes;
      if(query.value&&mobile.matches)root.classList.add('searching');
      pool=[];result=[];chunk=0;collect(false,previous);
    }
  }
  function route(){
    const args=new URLSearchParams(location.hash.slice(1));
    const first=chats.slice().sort((a,b)=>(Number(b.last_ts)||0)-(Number(a.last_ts)||0))[0];
    const c=catalog.get(args.get('chat'))||catalog.get(read('last:'+base,''))||first;
    const where=Object.hasOwn(places,args.get('view'))?args.get('view'):'timeline';
    const msg=c?.slug===args.get('chat')?args.get('msg')||'':'';
    navigate(c,where,msg,true);
  }
  for(const b of $$('[data-icon]')){
    b.innerHTML=icon(b.dataset.icon,b.closest('#brand')?23:18);
    if(b.getAttribute('aria-label'))b.title=b.getAttribute('aria-label');
  }
  $('#places').innerHTML=Object.entries(places).map(([id,[sym,t]])=>
    `<button data-place-id="${id}" aria-label="${t}">${icon(sym,18)}<span>${t}</span></button>`).join('');
  $('#places').onclick=e=>{
    const id=e.target.closest('[data-place-id]')?.dataset.placeId;
    if(id&&id!==place)navigate(current,id);
  };
  $('#brand').onclick=()=>navigate(current);
  $('#scheme').onclick=()=>{settings.dark=!settings.dark;setMode()};
  $('#options').onclick=more;
  $('#scope').onclick=sourcePanel;
  $('#find-msg').onclick=()=>searchMessages();
  $('#details').onclick=info;$('#dates').onclick=locateDate;
  $('#appearance').onclick=$('#display').onclick=displayOptions;$('#merge').onclick=mergeOptions;
  $('#filters').onclick=filters;
  $('#focus').onclick=()=>focus(true);$('#unfocus').onclick=()=>focus(false);
  $('#show-index').onclick=()=>toggleIndex(!idxVisible);
  $('#veil').onclick=$('#rail-close').onclick=()=>toggleIndex(false);
  $('#up').onclick=()=>view.scrollTop=0;
  $('#show-search').onclick=()=>{root.classList.add('searching');query.focus()};
  $('#cancel-search').onclick=()=>{root.classList.remove('searching');query.value='';applyFilters()};
  $('#notice button').onclick=()=>$('#notice').hidden=true;
  mobile.addEventListener('change',()=>{
    settings.size=limit(read(timelineKey(),null),84,400,defaultSize());
    flow.retain(()=>{applyStyle();railState(!mobile.matches&&sideOpen)});resetZoom();
  });
  document.addEventListener('error',e=>{
    const el=e.target;
    if(el.matches?.('.poster img')){el.remove()}
  },true);
  for(const d of [popup,$('#audio-sheet')])d.addEventListener('click',e=>{if(e.target===d)d.close()});
  window.addEventListener('hashchange',route);
  document.addEventListener('keydown',e=>{
    if(e.defaultPrevented||e.isComposing||document.querySelector('dialog[open]'))return;
    if(e.key==='Escape'){
      if(focused)focus(false);
      else if(mobile.matches&&idxVisible)toggleIndex(false);
      else if(selecting)startSelection(false);
      else if(root.classList.contains('searching'))$('#cancel-search').click();
      return;
    }
    if(e.target.matches('input,select,textarea,audio,video'))return;
    if((e.key==='/'||((e.ctrlKey||e.metaKey)&&e.key.toLowerCase()==='k'))&&current){
      e.preventDefault();
      if(place==='timeline'){if(mobile.matches&&idxVisible)toggleIndex(false);searchMessages()}
      else{if(mobile.matches)root.classList.add('searching');query.focus()}
    }
  });
  window.addEventListener('pagehide',()=>{if(place==='timeline')flow.remember()});
  applyStyle();setMode();scaleMedia();route();
})();
