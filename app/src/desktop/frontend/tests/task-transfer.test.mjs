import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import { Window } from "happy-dom";
import { createServer } from "vite";
import reactPlugin from "@vitejs/plugin-react";

const dom = new Window({ url: "http://localhost/" });
Object.assign(globalThis, {
  window: dom,
  document: dom.document,
  HTMLElement: dom.HTMLElement,
  Node: dom.Node,
  Event: dom.Event,
  MouseEvent: dom.MouseEvent,
  IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.navigator });

let server;
let React;
let createRoot;
let TaskDetailView;

before(async () => {
  React = await import("react");
  ({ createRoot } = await import("react-dom/client"));
  server = await createServer({
    configFile: false,
    plugins: [reactPlugin()],
    server: { middlewareMode: true, hmr: false },
    appType: "custom",
    logLevel: "silent",
  });
  ({ TaskDetailView } = await server.ssrLoadModule("/src/TaskCenter.tsx"));
});

after(async () => {
  await server?.close();
  await dom.happyDOM.close();
});

test("task rows preserve small-file feedback and classify unrounded speeds at all boundaries", async () => {
  const oldFetch = globalThis.fetch;
  globalThis.fetch = async () => ({ ok: true, json: async () => ({ok:true,result:{}}) });
  const root = createRoot(document.body.appendChild(document.createElement("div")));
  const mb = 1024 * 1024;
  const file = {id:"7",name:"sample.jpg",kind:"image",speed:0,transferred:0,expected:mb,percent:0,elapsedMs:0};
  const task = {id:"task",kind:"sync",state:"running",phase:"downloading",startedAt:Date.now(),percent:0,active:[file]};
  const render = (task) => React.act(async () => {
    root.render(React.createElement(TaskDetailView, {task, sameLibrary:true, taskIds:new Set(), toast:()=>{}}));
  });
  try {
    await render(task);
    const row = document.querySelector(".transfer-row");
    assert.equal(document.querySelector(".overview-rate svg"),null);
    assert.match(document.querySelector(".overview-rate").textContent,/测速中/);
    assert.match(row.textContent,/接收中/);
    assert.equal(row.querySelector('[role="progressbar"]').hasAttribute("aria-valuenow"),false);
    assert.equal(row.querySelector(".speed-reading").textContent,"测速中");
    const completed = [20,10,3,1,0.99].map((speed,i)=>({...file,id:String(i+7),transferred:mb,percent:100,speed:speed*mb,elapsedMs:50+i,done:true}));
    await render({...task,active:[],completed});
    assert.equal(document.querySelectorAll(".transfer-list:not(.is-recent) .transfer-row").length,0);
    const rows = [...document.querySelectorAll(".is-recent .transfer-row")];
    assert.deepEqual(rows.map(r=>r.querySelector(".speed-reading").dataset.tip.split(" · ")[0]),["飞速","很快","较快","普通","较慢"]);
    for (const row of rows) assert.equal(row.querySelector(".transfer-name").textContent,file.name);
    assert.match(rows[0].textContent,/50 ms/);
    assert.equal(document.querySelectorAll(".task-facts-copy").length,1);
    assert.match(document.querySelector(".facts-timeline").textContent,/预计剩余估算中/);
    for (const [etaMs,expected] of [[1946000,"32 分 26 秒"],[1945000,"32 分 25 秒"],[7203000,"2:00:03"]]) {
      await render({...task,kind:"sync-plan",title:"每日归档",chat:"城市影像研究所",planKnown:true,done:0,total:17,
        series:[{now:mb,at:task.startedAt},{now:2*mb,at:task.startedAt+2000}],
        bytes:1842*mb,totalBytes:5734*mb,speedNow:2*mb,etaMs});
      assert.equal(document.querySelector(".overview-identity h2").textContent,"城市影像研究所");
      assert.equal(document.querySelector(".overview-title h2 + .overview-state").textContent,"下载中");
      assert.match(document.querySelector(".overview-meta").textContent,/计划同步.*开始于/);
      assert.match(document.querySelector(".overview-rate .normal").textContent,/2\.0 MB\/s/);
      assert.equal(document.querySelectorAll(".overview-rate svg path").length,2);
      assert.equal(document.querySelector(".overview-metrics > div:last-child dd").textContent,expected);
      assert.equal(document.querySelector(".facts-timeline > div:last-child dd").textContent,expected);
    }
    const largeFile = {...file,kind:"file",transferred:1842*mb,expected:2458*mb};
    const plan = {...task,title:"下载",images:8,videos:8,files:1,done:0,total:17,
      bytes:1842*mb,totalBytes:5734*mb,active:[largeFile],recordsComplete:true};
    await render({...plan,planMediaBytes:{image:12*mb,video:3264*mb,file:2458*mb}});
    const filePanel = () => document.querySelector(".download-media-card.file");
    assert.match(filePanel().textContent,/2\.4 GB/);
    assert.equal(filePanel().querySelector(".overview-size").textContent,"1.8 GB / 2.4 GB");
    await render(plan);
    assert.match(filePanel().querySelector(".overview-count").textContent,/0 \/ 1/);
    assert.equal(filePanel().querySelector(".overview-size").textContent,"1.8 GB / —");
    for (const [state,tone] of [["paused","warning"],["retrying","warning"],["partial","warning"],
      ["stopped","stopped"],["failed","failed"],["done","done"],["running","running"]]) {
      await render({...plan,state,percent:32,done:5,concurrent:3,threads:6,stallTimeoutSeconds:90,transferAdjustment:"keep"});
      const header = document.querySelector(".download-hero");
      assert.ok(header.classList.contains(tone));
      assert.equal(!!header.querySelector(".overview-head .download-hero-watermark"),state!=="running");
      assert.equal(!!header.querySelector(".overview-rate"),state==="running");
      assert.doesNotMatch(header.querySelector(".overview-meta").textContent,/5 \/ 17/);
      assert.ok(header.querySelector(".overview-title h2 + .overview-state"));
      assert.equal(header.querySelector(".overview-meta .overview-state"),null);
      const metrics = [...header.querySelectorAll(".overview-metrics dt")].map(el=>el.textContent);
      assert.deepEqual(metrics.slice(0,4),["已下载 / 总大小","已完成 / 总媒体","平均速度","峰值速度"]);
      assert.match(header.querySelector(".overview-metrics > div:nth-child(2) dd").textContent,/5 \/ 17 个/);
      assert.match(document.querySelector(".download-config-panel").textContent,/90 秒.*保持当前配置/);
    }
    await render({...task,phase:"preparing",preparePermille:746,prepareCurrent:4,prepareTotal:8,prepareUnit:"条消息"});
    assert.match(document.querySelector(".download-hero-icon").textContent,/74\.6%/);
    assert.match(document.querySelector(".overview-title h2 + .overview-state").textContent,/准备中/);
    assert.match(document.querySelector(".prep-count").textContent,/本步 50%/);
    assert.equal(document.querySelector(".overview-metrics"),null);
    await render({...task,state:"failed",active:[],chat:"同名群",chatId:"12345",detail:"连接中断",
      finishedAt:task.startedAt+2000,elapsedMs:2000,total:2,done:1,totalBytes:2*mb,bytes:mb,
      percent:50,avgSpeed:mb,peakSpeed:20*mb});
    const facts = document.querySelector(".task-facts");
    assert.match(document.querySelector(".download-config-panel").textContent,/未记录/);
    assert.match(facts.querySelector(".facts-context").textContent,/同名群ID 12345/);
    assert.match(facts.querySelector(".facts-timeline").textContent,/结束时间/);
    assert.equal(facts.querySelector(".facts-track i").style.width,"50%");
    assert.equal(facts.querySelector(".task-facts-result").textContent,"失败原因连接中断");
    assert.match(facts.querySelector(".facts-speeds .normal").dataset.tip,/普通/);
    await render({...task,kind:"online-update-batch",title:"批量更新",batch:[
      {name:"群一",slug:"one",state:"done"},{name:"群二",slug:"two",state:"running"},
    ],totalBytes:2*mb,percent:60});
    assert.match(document.querySelector(".facts-volume").textContent,/已完成 1 \/ 2 个聊天/);
    assert.match(document.querySelector(".overview-metrics > div:nth-child(2)").textContent,/1 \/ 2 个/);
    assert.doesNotMatch(document.querySelector(".facts-volume").textContent,/0 B/);
  } finally {
    await React.act(async()=>root.unmount());
    globalThis.fetch = oldFetch;
  }
});
