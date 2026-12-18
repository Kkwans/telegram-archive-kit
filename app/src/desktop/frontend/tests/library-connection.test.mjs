import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import { Window } from "happy-dom";
import { createServer } from "vite";
import reactPlugin from "@vitejs/plugin-react";

const dom = new Window({ url: "http://localhost/" });
Object.assign(globalThis, {
  window: dom, document: dom.document, HTMLElement: dom.HTMLElement, Element: dom.Element,
  Node: dom.Node, Event: dom.Event, MouseEvent: dom.MouseEvent, localStorage: dom.localStorage,
  requestAnimationFrame: dom.requestAnimationFrame.bind(dom), IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.navigator });

let React, createRoot, server, Library;
before(async () => {
  React = await import("react");
  ({ createRoot } = await import("react-dom/client"));
  server = await createServer({
    configFile: false, plugins: [reactPlugin()],
    server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent",
  });
  ({ Library } = await server.ssrLoadModule("/src/pages.tsx"));
});
after(async () => {
  await server?.close();
  await dom.happyDOM.close();
});

async function mount(t) {
  const calls = [], notices = [];
  const ctx = {
    boot: {libraryKey: "old",libraryRoot: "M:/archive"}, chats: [], chatGroups: [], chatsStatus: "error",
    localAvatars: {}, tasks: [], refresh: t.mock.fn(), toast: text => notices.push(text),
  };
  let reachable = false, complete;
  const reply = (root, online) => ({ ok: true, json: async () => ({
    ok: true, result: {remote: true, root, reachable: online, error: online ? "" : "测试连接等待重试"},
  }) });
  t.mock.method(globalThis, "fetch", async (_url, options) => {
    const req = JSON.parse(options.body);
    if (req.method !== "remoteStatus") throw Error(req.method);
    calls.push(req);
    const root = ctx.boot.libraryRoot;
    if (!req.params?.retry) return reply(root, reachable);
    return new Promise(resolve => { complete = () => resolve(reply(root,true)); });
  });
  const node=document.createElement("div");
  document.body.append(node);
  const root = createRoot(node);
  const render = () => React.act(async () => root.render(React.createElement(Library, {ctx})));
  t.after(async () => { await React.act(async () => root.unmount()); node.remove(); });
  await render();
  return {node, ctx, calls, notices, render, complete:()=>complete(), online:()=>{reachable=true;}};
}

test("offline library does not claim the archive is empty and retry waits for real recovery",async t=>{
  const {node,ctx,calls,notices,complete}=await mount(t);
  assert.doesNotMatch(node.textContent,/还没有聊天/);
  const button=node.querySelector(".remote-offline-banner button");
  assert.ok(button);
  await React.act(async()=>button.click());
  assert.equal(button.disabled,true);
  assert.deepEqual(calls.at(-1),{method:"remoteStatus",params:{retry:true,libraryKey:"old"}});
  await React.act(async()=>{button.click();complete()});
  assert.equal(calls.length,2);
  assert.equal(ctx.refresh.mock.callCount(),1);
  assert.equal(node.querySelector(".remote-offline-banner"),null);
  assert.deepEqual(notices,["远程档案库已恢复连接"]);
});

test("automatic recovery event removes the banner without a manual retry",async t=>{
  const {node,calls,online}=await mount(t);
  online();
  await React.act(async()=>dom.dispatchEvent(new dom.Event("tak:remote-library-changed")));
  assert.equal(node.querySelector(".remote-offline-banner"),null);
  assert.equal(calls.length,2);
  assert.ok(calls.every(c=>!c.params?.retry));
});

test("late manual retry does not update a different library",async t=>{
  const {node,ctx,render,complete,notices}=await mount(t);
  await React.act(async()=>node.querySelector(".remote-offline-banner button").click());
  ctx.boot={libraryKey:"other",libraryRoot:"N:/other"};
  await render();
  await React.act(async()=>complete());
  assert.ok(node.querySelector(".remote-offline-banner"));
  assert.equal(ctx.refresh.mock.callCount(),0);
  assert.equal(notices.length,0);
});
