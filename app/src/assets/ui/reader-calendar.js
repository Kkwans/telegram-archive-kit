// Calendar dates use the same local timezone as the timeline.
(() => {
  'use strict';
  const pad=n=>String(n).padStart(2,'0');
  const weekday=['周日','周一','周二','周三','周四','周五','周六'];
  function calendarData(rows,currentID) {
    const days=new Map();
    let active='';
    for(const m of rows){
      const date=m.ts?new Date(m.ts*1000):new Date(m.date);
      if(!Number.isFinite(+date))continue;
      const key=`${date.getFullYear()}-${pad(date.getMonth()+1)}-${pad(date.getDate())}`;
      if(!/^\d{4}-\d{2}-\d{2}$/.test(key))continue;
      if(String(m.id)===String(currentID))active=key;
      if(!days.has(key))days.set(key,{key,first:m.id,date,count:0,image:0,video:0,preview:null});
      const entry=days.get(key);
      entry.count++;
      for(const row of m.media||[]){
        if(row.kind!=='image'&&row.kind!=='video')continue;
        entry[row.kind]++;
        if(!entry.preview&&(row.thumb||row.kind==='image'&&row.path))entry.preview=row;
      }
    }
    const keys=[...days.keys()].sort();
    const months=[...new Set(keys.map(d=>d.slice(0,7)))];
    return {days,keys,months,active:active||keys.at(-1)};
  }
  function mount(panel,data,preview,jump) {
    const {days,keys,months,active}=data;
    const icon=window.takIcon;
    const host=panel.querySelector('.cal');
    if(!active){host.textContent='这个聊天暂无可定位的日期';return}
    let month=active.slice(0,7),cursor=active;
    const years=[...new Set(months.map(m=>m.slice(0,4)))];
    const find=q=>host.querySelector(q);
    const fmt=n=>n.toLocaleString('zh-CN');
    const options=(values,suffix)=>values.map(v=>`<option value="${v}">${+v} ${suffix}</option>`).join('');
    host.innerHTML=`<div class="cal-left">
      <div class="cal-nav">
        <label><select aria-label="选择年份">${options(years,'年')}</select>${icon('ChevronDown',15)}</label>
        <label><select aria-label="选择月份"></select>${icon('ChevronDown',15)}</label>
        <button data-step="-1">${icon('ChevronLeft',18)}</button>
        <button data-step="1">${icon('ChevronRight',18)}</button>
      </div>
      <div class="cal-week" aria-hidden="true">${Array.from('一二三四五六日',v=>'<span>'+v+'</span>').join('')}</div>
      <div class="cal-days" role="group" aria-label="选择有消息的日期"></div>
      <div class="cal-foot"><button data-edge="first">最早</button><button data-edge="active">当前位置</button><button data-edge="last">最新</button></div>
    </div>
    <div class="cal-side"><div class="cal-total" role="status"></div><div class="cal-list"></div></div>`;
    const [year,mm]=host.querySelectorAll('select');
    if(months.length===1){
      const [y,m]=month.split('-');
      const nav=find('.cal-nav');
      nav.hidden=true;
      const single=document.createElement('div');
      single.className='cal-month';
      single.textContent=y+' 年 '+Number(m)+' 月';
      if([...days.values()].some(d=>d.image||d.video)){
        const legend=document.createElement('small');
        legend.textContent='有图片或视频';single.append(legend);
      }
      nav.after(single);
    }
    const grid=find('.cal-days'),list=find('.cal-list');
    const items=new Map();
    function flag(key,scroll){
      const row=items.get(key);
      const prev=find('.cal-list .matched');
      prev?.classList.remove('matched');
      if(!row)return;
      row.classList.add('matched');
      if(scroll){
        const top=row.offsetTop;
        if(top<list.scrollTop||top+row.offsetHeight>list.scrollTop+list.clientHeight)
          list.scrollTop=Math.max(0,top-Math.floor(list.clientHeight/(2*Math.max(1,row.offsetHeight)))*row.offsetHeight);
      }
    }
    function paint(next,selectKey,focus=false){
      month=next;
      const pos=months.indexOf(month);
      const [y,m]=month.split('-');
      year.value=y;
      mm.innerHTML=options(months.filter(v=>v.startsWith(y+'-')).map(v=>v.slice(5)),'月');
      mm.value=m;
      for(const b of host.querySelectorAll('[data-step]')){
        const to=months[pos+Number(b.dataset.step)];
        b.disabled=!to;
        b.title=to?'转到 '+to.replace('-',' 年 ')+' 月':b.dataset.step==='1'?'已到最后一个月':'已到最早一个月';
        b.setAttribute('aria-label',b.title);
      }
      const offset=(new Date(+y,+m-1,1).getDay()+6)%7;
      const last=new Date(+y,+m,0).getDate();
      const cells=[],fragment=document.createDocumentFragment();
      let total=0;
      items.clear();
      for(let i=1;i<=last;i++){
        const key=month+'-'+pad(i),day=days.get(key);
        const label=key+'，'+(day?fmt(day.count)+' 条消息':'无消息');
        const details=day?[fmt(day.count)+' 条消息',day.image&&fmt(day.image)+' 张图',day.video&&fmt(day.video)+' 个视频'].filter(Boolean).join(' · '):'';
        const style=i===1?` style="grid-column-start:${offset+1}"`:'';
        cells.push(`<button data-day="${key}" tabindex="-1" aria-label="${label}" title="${day?key+' · '+details:label}" ${day?.image||day?.video?'data-media':''} ${day?'':'disabled'} ${style}${key===active?' aria-current="date"':''}>${i}</button>`);
        if(!day)continue;
        total+=day.count;
        const b=document.createElement('button');
        b.dataset.day=key;
        b.setAttribute('aria-label',`定位到 ${key} 的第一条消息`);
        const thumb=document.createElement('span');
        thumb.className='cal-photo';
        thumb.innerHTML=icon(day.image||day.video?'Images':'MessagesSquare',18);
        const url=day.preview&&preview(day.preview);
        if(url){
          const img=new Image();
          img.alt='';img.loading='lazy';img.decoding='async';img.onerror=()=>img.remove();img.src=url;
          thumb.append(img);
        }
        b.innerHTML=`<span class="cal-desc"><b>${+m} 月 ${i} 日 <small>${weekday[day.date.getDay()]}</small></b>
          <small>${details}</small></span>${icon('ChevronRight',15)}`;
        b.prepend(thumb);items.set(key,b);fragment.append(b);
      }
      cursor=items.has(selectKey)?selectKey:items.has(active)?active:items.keys().next().value;
      grid.innerHTML=cells.join('');
      list.replaceChildren(fragment);list.scrollTop=0;
      const totalLabel=find('.cal-total');
      totalLabel.textContent=`本月 ${items.size} 天 · ${fmt(total)} 条消息`;
      if(months.length>1&&grid.querySelector('[data-media]')){
        const legend=document.createElement('small');
        legend.textContent='有图片或视频';totalLabel.append(legend);
      }
      const node=grid.querySelector(`[data-day="${cursor}"]`);
      node.tabIndex=0;
      flag(cursor,true);
      if(focus)node.focus({preventScroll:true});
    }
    function move(amount,focus){
      const to=months[months.indexOf(month)+amount];
      if(to)paint(to,null,focus);
    }
    year.onchange=()=>{
      const available=months.filter(k=>k.startsWith(year.value+'-'));
      const target=year.value+'-'+mm.value;
      paint(available.includes(target)?target:available[0]);
    };
    mm.onchange=()=>paint(year.value+'-'+mm.value);
    host.onclick=e=>{
      const b=e.target.closest('button');if(!b||b.disabled)return;
      const {step,edge,day}=b.dataset;
      if(step)move(Number(step),false);
      if(day||edge){
        if(edge==='active'){
          paint(active.slice(0,7),active,true);
          return;
        }
        const target=day||(edge==='first'?keys[0]:keys.at(-1));
        panel.close();
        jump(days.get(target).first);
      }
    };
    grid.onfocusin=e=>flag(e.target.dataset.day,true);
    grid.onpointerover=e=>{
      if(e.pointerType==='mouse'&&e.target.dataset.day&&!e.target.disabled)flag(e.target.dataset.day,true);
    };
    grid.onkeydown=e=>{
      const key=e.target.dataset.day;if(!key)return;
      const left=['ArrowLeft','ArrowUp'].includes(e.key);
      if(!left&&!['ArrowRight','ArrowDown','PageDown','PageUp','Home','End'].includes(e.key))return;
      e.preventDefault();
      if(e.key.startsWith('Page')){move(e.key==='PageUp'?-1:1,true);return}
      const delta=left?-1:1;
      let i=keys.indexOf(key)+delta;
      if(e.key==='ArrowUp'||e.key==='ArrowDown'){
        const goal=new Date(days.get(key).date);goal.setDate(goal.getDate()+delta*7);
        const date=`${goal.getFullYear()}-${pad(goal.getMonth()+1)}-${pad(goal.getDate())}`;
        while(keys[i]&&(left?keys[i]>date:keys[i]<date))i+=delta;
        i=Math.max(0,Math.min(keys.length-1,i));
      }
      const target=e.key==='Home'?keys[0]:e.key==='End'?keys.at(-1):keys[i];
      if(!target)return;
      if(!items.has(target))return paint(target.slice(0,7),target,true);
      e.target.tabIndex=-1;cursor=target;
      const node=grid.querySelector(`[data-day="${target}"]`);node.tabIndex=0;node.focus();
    };
    paint(month,cursor);
  }
  window.TAKCalendar={calendarData,mount};
})();
