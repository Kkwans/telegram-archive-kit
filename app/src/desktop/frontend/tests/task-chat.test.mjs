import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import { Window } from "happy-dom";
import { createServer } from "vite";
import react from "@vitejs/plugin-react";

const dom=new Window({url:"http://localhost/"});
Object.assign(globalThis,{window:dom,document:dom.document,HTMLElement:dom.HTMLElement,
  Node:dom.Node,Event:dom.Event,MouseEvent:dom.MouseEvent,IS_REACT_ACT_ENVIRONMENT:true,
  ResizeObserver:dom.ResizeObserver,requestAnimationFrame:dom.requestAnimationFrame.bind(dom),
  cancelAnimationFrame:dom.cancelAnimationFrame.bind(dom),localStorage:dom.localStorage});
Object.defineProperty(globalThis,"navigator",{configurable:true,value:dom.navigator});
let React,createRoot,server,ui;
before(async()=>{
  React=await import("react");
  ({createRoot}=await import("react-dom/client"));
  server=await createServer({configFile:false,plugins:[react()],server:{middlewareMode:true,hmr:false},appType:"custom",logLevel:"silent"});
  ui=await server.ssrLoadModule("/src/TaskChatButton.tsx");
});
after(async()=>{await server?.close();await dom.happyDOM.close()});

const chat=(slug,id="77",type="private_group")=>({slug,id,type,name:"相同名称"});
function deferred(){
  let resolve;
  const promise=new Promise(r=>resolve=r);
  return {promise,resolve};
}
async function mount(t,rows,targets,load){
  const opened=[],closed=[],warnings=[];
  const host=document.createElement("div");
  document.body.append(host);
  const root=createRoot(host);
  const reload=t.mock.fn(load);
  const render=(libraryKey="lib")=>React.act(async()=>{
    root.render(React.createElement(ui.TaskChatProvider,{libraryKey,chats:rows,reload,
      open:slug=>opened.push(slug),toast:text=>warnings.push(text)},
      targets.map((target,i)=>React.createElement(ui.TaskChatButton,{...target,key:i,beforeOpen:()=>closed.push(i)}))));
  });
  t.after(async()=>{await React.act(async()=>root.unmount());host.remove()});
  await render();
  return {opened,closed,warnings,host,render,reload};
}
test("a renamed workspace resolves by compatible ID, never the first same-name result",async t=>{
  const {host,opened,reload}=await mount(t,[chat("old","33"),chat("private","77","personal_chat"),chat("new")],
    [{slug:"old",chatId:"77",chatType:"group"},{peer:"chat:77"}],async()=>null);
  for(const button of host.querySelectorAll("button"))await React.act(async()=>button.click());
  assert.deepEqual(opened,["new","new"]);
  assert.equal(reload.mock.callCount(),0);
});
test("one click during a delayed list refresh opens the new archive and only then dismisses the parent",async t=>{
  const load=deferred();
  const {host,opened,closed,reload,warnings}=await mount(t,[],[{slug:"new",chatId:"77"},{slug:"other",peer:"user:88"}],()=>load.promise);
  await React.act(async()=>host.querySelector("button").click());
  assert.deepEqual(closed,[]);
  assert.equal(reload.mock.callCount(),1);
  await React.act(async()=>load.resolve({libraryKey:"lib",chats:[chat("new")]}));
  assert.deepEqual(opened,["new"]);
  assert.deepEqual(closed,[0]);
  assert.deepEqual(warnings,[]);
});
test("deleted, ambiguous and wrong-library targets have no working detail button",async t=>{
  const rows=[chat("first"),chat("second"),chat("reused","12")];
  const {host,opened}=await mount(t,rows,[{slug:"gone",chatId:"77"},{slug:"reused",peer:"user:14"},
    {slug:"first",libraryKey:"other"},{name:"相同名称"},{slug:"removed"}],
    async()=>({libraryKey:"lib",chats:rows}));
  assert.equal(host.querySelectorAll("button:not(:disabled)").length,0);
  assert.deepEqual(opened,[]);
});
test("late results cannot open a matching slug in another library",async t=>{
  const load=deferred();
  const {host,opened,closed,render}=await mount(t,[],[{slug:"x",chatId:"77",libraryKey:"lib"}],()=>load.promise);
  await React.act(async()=>host.querySelector("button").click());
  await render("replacement");
  await React.act(async()=>load.resolve({libraryKey:"lib",chats:[chat("x")]}));
  assert.deepEqual(opened,[]);
  assert.deepEqual(closed,[]);
});

test("plan results with a cleaned-up task still open the verified local conversation",async t=>{
  const {SyncPlans}=await server.ssrLoadModule("/src/SyncPlans.tsx");
  const target={peer:"chat:77",slug:"old",name:"相同名称",taskId:"removed",state:"succeeded"};
  const plan={id:"plan",libraryId:"disk",targets:[target],name:"归档",state:"succeeded",schedule:{kind:"daily",time:"10:00"},mediaKinds:[]};
  const run={id:"run",planId:plan.id,targets:[target],state:"succeeded",trigger:"manual"};
  t.mock.method(globalThis,"fetch",async()=>({ok:true,json:async()=>({ok:true,result:{plans:[plan],runs:[run],currentLibraryId:"disk"}})}));
  const host=document.body.appendChild(document.createElement("div"));
  const root=createRoot(host),opened=[],openedTasks=[];
  t.after(async()=>{await React.act(async()=>root.unmount());host.remove()});
  await React.act(async()=>root.render(React.createElement(ui.TaskChatProvider,{
    libraryKey:"lib",chats:[chat("private","77","personal_chat"),chat("new")],reload:async()=>null,open:s=>opened.push(s)},
    React.createElement(SyncPlans,{boot:{libraryKey:"lib"},tasks:[],location:{planId:"plan",runId:"run"},
      onNavigate:()=>{},onOpenTask:id=>openedTasks.push(id)}))));
  const button=host.querySelector(".plan-target-name .task-chat-link");
  assert.ok(button,"missing conversation link for the retained plan result");
  await React.act(async()=>button.click());
  assert.deepEqual(opened,["new"]);
  assert.deepEqual(openedTasks,[]);
});

test("task detail remains open through finalization and follows the refreshed list on a single click",async t=>{
  const {TaskDetailView}=await server.ssrLoadModule("/src/TaskCenter.tsx");
  t.mock.method(globalThis,"fetch",async()=>({ok:true,json:async()=>({ok:true,result:{}})}));
  const host=document.body.appendChild(document.createElement("div"));
  const root=createRoot(host),opened=[],load=deferred();
  const task={id:"download",kind:"sync-plan",libraryKey:"lib",chat:"群组",title:"计划 · 群组",startedAt:Date.now(),percent:100};
  t.after(async()=>{await React.act(async()=>root.unmount());host.remove()});
  function Surface({done}){
    const [chats,setChats]=React.useState([]);
    const reload=React.useCallback(async()=>{
      const result=await load.promise;
      setChats(result.chats);
      return result;
    },[]);
    return React.createElement(ui.TaskChatProvider,{libraryKey:"lib",chats,reload,open:slug=>opened.push(slug)},
      React.createElement(TaskDetailView,{task:{...task,slug:"archive",chatId:"77",chatType:"group",
        phase:done?"done":"building",state:done?"done":"running"},sameLibrary:true,taskIds:new Set(),toast:()=>{}}));
  }
  await React.act(async()=>root.render(React.createElement(Surface,{done:false})));
  await React.act(async()=>root.render(React.createElement(Surface,{done:true})));
  const link=host.querySelector(".download-detail-head .actions button");
  assert.match(link.textContent,/查找聊天/);
  await React.act(async()=>link.click());
  await React.act(async()=>load.resolve({libraryKey:"lib",chats:[chat("archive")]}));
  assert.deepEqual(opened,["archive"]);
  assert.match(host.querySelector(".download-detail-head .actions button").textContent,/聊天详情/);
});
