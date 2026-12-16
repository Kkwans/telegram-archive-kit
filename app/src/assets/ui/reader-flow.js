// A bounded window of chronological blocks. Original messages remain addressable even in albums.
(() => {
  'use strict';
  const local = window.__TAK_LOCAL_LIBRARY__ || location.protocol === 'file:';
  // Data scripts use fixed globals. Direct each assignment to its requesting
  // script, including when a slow chat finishes after a later selection.
  const loads=new WeakMap();
  for(const dataKey of local?['__TAK_CHAT_DATA__','__TAK_ARCHIVE__','ARCHIVE']:['__TAK_TIMELINE__']){
    const previous=Object.getOwnPropertyDescriptor(window,dataKey);
    Object.defineProperty(window,dataKey,{configurable:true,
      get:()=>previous?.get?.(),
      set(value){
        const active=loads.get(document.currentScript);
        if(active)active.items=local?value?.messages:value;
        else previous?.set?.(value);
      }
    });
  }
  function fetchRows(chat) {
    return new Promise((resolve,reject)=>{
      const script=document.createElement('script'),sink={};
      loads.set(script,sink);
      const timer=setTimeout(()=>finish(false),45000);
      function finish(ok){
        clearTimeout(timer);script.onload=script.onerror=null;script.remove();
        if(ok&&Array.isArray(sink.items))resolve(sink.items);
        else reject(new Error('没有读到这条时间线'));
      }
      script.src='chats/'+encodeURIComponent(chat.slug)+'/data/'+(local?'archive-data':'timeline')+'.js';
      script.onload=()=>finish(true);script.onerror=()=>finish(false);
      document.head.append(script);
    });
  }
  window.createTimeline=function(host,options){
    const timeline=window.TAKTimeline;
    let messages=[],starts=[],ids=new Map(),owner=null,token=0,low=0,high=0,request=0;
    let pending='',timer,marked=null,reading=null;
    const blockFor=new Map();
    function visible(){
      const top=host.getBoundingClientRect().top+24;
      for(const block of host.querySelectorAll('.timeline-block')){
        if(block.getBoundingClientRect().bottom<top)continue;
        for(const node of block.querySelectorAll('[data-msg]')){
          if(node.getBoundingClientRect().bottom>=top)return node;
        }
      }
      return null;
    }
    function capture(el){
      if(!el||!host.clientHeight)return;
      reading={el,scroll:host.scrollTop,top:el.getBoundingClientRect().top-host.getBoundingClientRect().top};
    }
    function currentMessage(){
      // A centered jump can leave the end of yesterday's conversation visible above it.
      if(reading?.el.isConnected&&Math.abs(host.scrollTop-reading.scroll)<1)return reading.el;
      return visible();
    }
    function remember(){
      const el=currentMessage();
      if(el&&owner){capture(el);options.onPosition(owner,el.dataset.msg)}
    }
    if(typeof ResizeObserver==='function'){
      let width=host.clientWidth;
      new ResizeObserver(()=>{
        if(!host.clientWidth||host.clientWidth===width)return;
        width=host.clientWidth;
        if(!reading?.el.isConnected)return;
        const rect=reading.el.getBoundingClientRect();
        const offset=Math.max(1-rect.height,Math.min(reading.top,host.clientHeight*.7));
        host.scrollTop+=rect.top-host.getBoundingClientRect().top-offset;
        capture(reading.el);
      }).observe(host);
    }
    function make(start){
      const block=document.createElement('div');
      block.className='timeline-block';
      const offset=starts[start];
      const slice=messages.slice(offset,starts[start+1]??messages.length);
      timeline.render(block,slice,{...options,retain,chat:owner,mode:options.getMode(),
        previousTS:messages[offset-1]?.ts,onJump:jump,lookup:id=>messages[ids.get(id)]});
      return block;
    }
    function retain(change){
      const el=currentMessage();
      // A media-query change may already have reflowed the column before
      // its change event fires. Prefer the last measured reading offset.
      const offset=el&&el===reading?.el?reading.top:
        el?.getBoundingClientRect().top-host.getBoundingClientRect().top;
      change();
      if(el?.isConnected){
        host.scrollTop+=el.getBoundingClientRect().top-host.getBoundingClientRect().top-offset;
        capture(el);
      }
    }
    function extend(){
      request=0;
      if(!messages.length||!host.clientHeight||!host.firstElementChild)return;
      const margin=Math.max(360,host.clientHeight*.8);
      if(low>0&&host.scrollTop<margin){
        retain(()=>{
          host.prepend(make(--low));
          if(high-low>6){timeline.dispose(host.lastElementChild);host.lastElementChild.remove();high--}
        });
      }else if(high<starts.length&&host.scrollHeight-host.scrollTop-host.clientHeight<margin){
        retain(()=>{
          host.append(make(high++));
          if(high-low>6){timeline.dispose(host.firstElementChild);host.firstElementChild.remove();low++}
        });
      }
      clearTimeout(timer);timer=setTimeout(remember,120);
    }
    host.addEventListener('scroll',()=>{
      if(!request)request=requestAnimationFrame(extend);
    },{passive:true});
    function draw(start){
      low=Math.max(0,start-1);high=Math.min(starts.length,start+2);
      const fragment=document.createDocumentFragment();
      for(let i=low;i<high;i++)fragment.append(make(i));
      timeline.dispose(host);host.replaceChildren(fragment);
      host.scrollTop=0;
    }
    function jump(id,mark=true){
      if(!messages.length){pending=id;return}
      id=String(id);
      const index=blockFor.get(id);
      if(index==null){options.notify('未找到对应的消息');return}
      if(index<low||index>=high)draw(index);
      const node=host.querySelector('[data-msg="'+CSS.escape(id)+'"]');
      if(!node)return;
      const rect=node.getBoundingClientRect();
      if(id===String(messages[0].id))host.scrollTop=0;
      else host.scrollTop+=rect.top-host.getBoundingClientRect().top-(mark?Math.max(14,(host.clientHeight-rect.height)*.32):16);
      if(mark){
        marked?.classList.remove('located');marked=node;
        node.classList.remove('located');void node.offsetWidth;node.classList.add('located');
      }
      capture(node);
      options.onPosition(owner,id,true);
    }
    function regroup(){
      if(!messages.length)return;
      const id=currentMessage()?.dataset.msg||messages[0].id;
      draw(blockFor.get(String(id))||0);
      jump(id,false);
    }
    async function load(c,target,explicit=false){
      const id=++token;
      clearTimeout(timer);
      pending=target;owner=c;messages=[];ids.clear();starts=[];blockFor.clear();
      marked=null;reading=null;
      timeline.dispose(host);host.innerHTML='<div class="loading">正在打开时间线…</div>';
      try{
        const rows=await fetchRows(c);
        if(token!==id)return;
        if(!rows.length){host.innerHTML='<div class="empty">这个聊天还没有消息</div>';return}
        messages=rows;
        for(let i=0;i<rows.length;i++){
          const m=rows[i],prev=rows[i-1],key=String(m.id);
          // Split on message boundaries and keep adjacent Telegram albums together.
          if(!i||(i-starts.at(-1)>=52&&(!m.grouped_id||m.grouped_id!==prev.grouped_id||i-starts.at(-1)>120)))starts.push(i);
          ids.set(key,i);blockFor.set(key,starts.length-1);
        }
        const dest=String(pending||'');
        const start=blockFor.get(dest)??0;
        draw(start);
        if(dest&&ids.has(dest))jump(dest,explicit);
        else {host.scrollTop=0;options.onPosition(owner,String(rows[0].id),true)}
        pending='';extend();
      }catch(e){
        if(id!==token)return;
        console.error(e);
        host.innerHTML='<div class="empty"><strong>无法显示时间线</strong><span>请检查档案库连接，或重建这个聊天的网页。</span><button class="secondary">重新加载</button></div>';
        host.querySelector('button').onclick=()=>load(c,target);
      }
    }
    return {load,jump,regroup,retain,remember,messages:()=>messages,currentID:()=>currentMessage()?.dataset.msg,
      updateFavorites(){if(owner&&messages.length)timeline.updateFavorites(host,owner)}
    };
  };
})();
