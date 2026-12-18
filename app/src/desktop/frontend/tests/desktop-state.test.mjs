import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import { Window } from "happy-dom";
import { createServer } from "vite";
import reactPlugin from "@vitejs/plugin-react";

const dom = new Window({ url: "http://localhost/" });
Object.assign(globalThis, {
  window: dom, document: dom.document, HTMLElement: dom.HTMLElement, Element: dom.Element,
  Node: dom.Node, Event: dom.Event, MouseEvent: dom.MouseEvent, localStorage: dom.localStorage,
  ResizeObserver: dom.ResizeObserver, cancelAnimationFrame: dom.cancelAnimationFrame.bind(dom),
  requestAnimationFrame: dom.requestAnimationFrame.bind(dom), IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.navigator });

let React, createRoot, server, pages;
before(async () => {
  React = await import("react");
  ({ createRoot } = await import("react-dom/client"));
  server = await createServer({
    configFile: false, plugins: [reactPlugin()],
    server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent",
  });
  pages = await server.ssrLoadModule("/src/pages.tsx");
});
after(async () => {
  await server?.close();
  await dom.happyDOM.close();
});

const chat = slug => ({ slug, name: slug, dir: slug, media: 0, messages: 0, pages: 0, official: 0, missing: 0 });
const storage = { diskFree: 10, diskTotal: 100 };
async function mount(t, component, methods, context = {}) {
  const calls = [], notices = [];
  const ctx = {
    boot: { libraryKey: "one", libraryRoot: "M:/one", hasSession: true }, chats: [chat("first")],
    selected: "first", setSelected: t.mock.fn(), chatsStatus: "ready", localAvatars: {}, tasks: [],
    refresh: t.mock.fn(), refreshSession: t.mock.fn(), toast: (...args) => notices.push(args), ...context,
  };
  t.mock.method(globalThis, "fetch", async (_url, options) => {
    const req = JSON.parse(options.body);
    calls.push(req);
    if (!(req.method in methods)) throw Error(req.method);
    const method = methods[req.method];
    const result = typeof method === "function" ? await method(req.params) : method;
    return { ok: true, json: async () => ({ ok: true, result }) };
  });
  const node = document.createElement("div");
  document.body.append(node);
  const root = createRoot(node);
  const render = () => React.act(async () => root.render(React.createElement(component, { ctx })));
  const click = text => React.act(async () => {
    const button = [...document.querySelectorAll("button")].find(b => b.textContent.trim() === text);
    assert.ok(button, text);
    button.click();
  });
  t.after(async () => { await React.act(async () => root.unmount()); node.remove(); });
  await render();
  return { node, ctx, calls, notices, render, click };
}

test("home uses the visible chat after the previous selection disappears", async t => {
  const { ctx, calls, render, click, node } = await mount(t, pages.Home, { homeStorage: storage, openLibrary: null });
  ctx.chats = [chat("second")];
  ctx.selected = "second";
  await render();
  assert.match(node.querySelector(".sync-field").textContent, /second/);
  await click("打开档案库网页");
  assert.equal(calls.at(-1).params.slug, "second");
});

test("home distinguishes waiting for retry from a failed task", async t => {
  const { node } = await mount(t, pages.Home, { homeStorage: storage }, {
    tasks: [{ id: "retry", kind: "sync", state: "retrying" }],
  });
  assert.match(node.querySelector(".home-task").textContent, /重试/);
});

test("media scan failure preserves refreshed disk space without announcing success", async t => {
  const realTimer = dom.setTimeout.bind(dom);
  t.mock.method(dom, "setTimeout", (fn, ms, ...args) => {
    if (ms === 450) { fn(); return 0; }
    return realTimer(fn, ms, ...args);
  });
  const { node, notices } = await mount(t, pages.Home, {
    homeStorage: storage, refreshHomeStorage: { diskFree: 25, diskTotal: 100 },
    refreshLibraryMediaSummaries: () => { throw Error("媒体扫描异常"); },
  });
  await React.act(async () => node.querySelector('[aria-label="刷新存储容量与媒体体积"]').click());
  assert.match(node.querySelector(".storage-labels").textContent, /75%/);
  assert.equal(notices.length, 1);
  assert.match(notices[0][0], /媒体扫描异常/);
  assert.notEqual(notices[0][1], "success");
});

test("late verification results cannot describe another selected chat", async t => {
  const verification = Promise.withResolvers();
  const { ctx, node, render, click } = await mount(t, pages.Chats, {
    verifyChat: () => verification.promise, chatMedia: () => new Promise(() => {}),
  }, { chats: [chat("first"), chat("second")] });
  await click("核对完整性");
  ctx.selected = "second";
  await render();
  await React.act(async () => verification.resolve({ messages: 555, media: 0 }));
  assert.ok(!node.querySelector(".chat-verify"));
});

test("logout updates the shell and ignores checks from the previous session", async t => {
  let signedIn = true;
  const check = Promise.withResolvers();
  const { ctx, node, click } = await mount(t, pages.Account, {
    tdlInfo: { exe: "tdl" }, accountInfo: () => ({ hasSessionFile: signedIn }),
    accountProfile: null, sessionCheck: () => check.promise, logoutTdl: () => { signedIn = false; },
  });
  await click("退出登录");
  await click("退出会话");
  await React.act(async () => check.resolve({ state: "ready", profile: { userId: 1, name: "Old account", checkedAt: Date.now() } }));
  assert.doesNotMatch(node.textContent, /Old account/);
  assert.equal(ctx.refreshSession.mock.callCount(), 1);
});

test("settings offer a retry after a failed initial read", async t => {
  let first = true;
  const { node, click } = await mount(t, pages.SettingsPage, {
    getSettings: () => { if (first) { first = false; throw Error("配置不可读"); } return { tdlNamespace: "test" }; },
  });
  assert.match(node.textContent, /配置不可读/);
  await click("重新读取");
  assert.match(node.textContent, /系统设置/);
});

test("reopened plan editor uses the current snapshot even when namespace and timestamp match", async t => {
  const { SyncPlans } = await server.ssrLoadModule("/src/SyncPlans.tsx");
  const snapshot = (name, id) => ({
    fetchedAt: 100, accountKey: "shared", chats: [{ name, id, peer: "user:" + id, type: "private" }],
  });
  let current = snapshot("First account", 1);
  const { node, click } = await mount(t, ({ctx}) => React.createElement(SyncPlans, ctx), {
    syncPlanList: { plans: [] }, onlineChatsCached: () => current,
  });
  await click("新建计划");
  assert.match(node.querySelector(".plan-chat-list").textContent, /First account/);
  await click("取消");
  current = snapshot("Second account", 2);
  await click("新建计划");
  assert.match(node.querySelector(".plan-chat-list").textContent, /Second account/);
});

test("refreshing the proxy node clears the previous egress while the new probe is pending", async t => {
  const { ProxyPage } = await server.ssrLoadModule("/src/ProxyPage.tsx");
  let status = {
    running: true, enabled: true, coreInstalled: true, activeProfileId: "p1", effectiveNode: "old",
    groups: [], profiles: [], activeEgress: { ok: true, nodeName: "old", city: "Old city" },
  };
  const { node, click } = await mount(t, ({ctx}) => React.createElement(ProxyPage, ctx), {
    proxyStatus: () => status,
  });
  assert.match(node.textContent, /Old city/);
  status = { ...status, effectiveNode: "new", activeEgress: null };
  await click("刷新");
  assert.ok(!node.textContent.includes("Old city"));
});

test("switching libraries drops selection and deletion confirmations even for identical slugs", async t => {
  const { node, ctx, click, render } = await mount(t, pages.Library, {
    remoteStatus: { root: "M:/one", reachable: true },
  }, { chatGroups: [] });
  await React.act(async () => node.querySelector('[aria-label="全选聊天"]').click());
  await click("删除");
  assert.ok(document.querySelector('[role="alertdialog"]'));
  ctx.boot = { libraryKey: "two", libraryRoot: "N:/two" };
  ctx.chats = [chat("first")];
  await render();
  assert.ok(!document.querySelector('[role="alertdialog"]'));
  assert.equal(node.querySelector('[aria-label="全选聊天"]').checked, false);
});

test("confirmed deletion sends the originating library key", async t => {
  const { node, click, calls } = await mount(t, pages.Library, {
    remoteStatus: { root: "M:/one", reachable: true }, deleteChat: null,
  }, { chatGroups: [] });
  await React.act(async () => node.querySelector('[aria-label="全选聊天"]').click());
  await click("删除");
  await click("删除归档");
  assert.deepEqual(calls.find(c => c.method === "deleteChat")?.params, { slug: "first", libraryKey: "one" });
});

const sharedIDChats = [
  { ...chat("user"), id: "7", type: "personal_chat" },
  { ...chat("group"), id: "7", type: "private_supergroup" },
];
const group = { peer: "channel:7", id: 7, name: "group", type: "group" };
test("batch archive chooses the compatible peer type among identical numeric IDs", async t => {
  const { AllOnlineUpdateDialog } = await server.ssrLoadModule("/src/OnlineUpdateDialog.tsx");
  const { calls } = await mount(t, ({ ctx }) => React.createElement(AllOnlineUpdateDialog, ctx), {
    onlineExportPreview: () => ({ upToDate: true }),
  }, { chats: sharedIDChats, selectedOnline: [group] });
  assert.equal(calls.find(c => c.method === "onlineExportPreview")?.params.slug, "group");
});

test("local batch does not match a same-name chat with a different known ID", async t => {
  const { AllOnlineUpdateDialog } = await server.ssrLoadModule("/src/OnlineUpdateDialog.tsx");
  const { calls } = await mount(t, ({ ctx }) => React.createElement(AllOnlineUpdateDialog, ctx), {
    onlineChats: { chats: [{ ...group, peer: "channel:8", id: 8 }] },
    onlineExportPreview: () => ({ upToDate: true }),
  }, { chats: [sharedIDChats[1]] });
  assert.ok(!calls.some(c => c.method === "onlineExportPreview"));
});

test("local chat avatars never cross Telegram peer families", async t => {
  const { useLocalChatAvatars } = await server.ssrLoadModule("/src/ChatAvatar.tsx");
  const { node } = await mount(t, ({ ctx }) => {
    const { avatars } = useLocalChatAvatars(ctx.chats, "one", true, 1);
    return React.createElement("span", null, avatars.user.peer + " " + avatars.group.peer);
  }, { onlineChatsCached: { chats: [group] } }, { chats: sharedIDChats });
  assert.equal(node.textContent, "local:7 channel:7");
});
