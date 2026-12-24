import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import { Window } from "happy-dom";
import { createServer } from "vite";
import reactPlugin from "@vitejs/plugin-react";

const dom = new Window({ url: "http://localhost/" });
Object.assign(globalThis, {
  window: dom, document: dom.document, HTMLElement: dom.HTMLElement, Element: dom.Element,
  Node: dom.Node, Event: dom.Event, MouseEvent: dom.MouseEvent,
  requestAnimationFrame: dom.requestAnimationFrame.bind(dom), IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.navigator });

let React, createRoot, server, WebPublication;
before(async () => {
  React = await import("react");
  ({ createRoot } = await import("react-dom/client"));
  server = await createServer({
    configFile: false, plugins: [reactPlugin()],
    server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent",
  });
  ({ WebPublication } = await server.ssrLoadModule("/src/WebPublication.tsx"));
});
after(async () => {
  await server?.close();
  await dom.happyDOM.close();
});

const chat = { slug: "sample", id: "111", name: "示例聊天", messages: 27, ready: true };
const original = {
  scope: { all: true, chats: null }, adapter: "auto", lanIPv6: true, tailscale: true,
  port: 8780, auto: false, keepOnExit: true, restartOnFailure: true, restartLimit: 4,
};
const endpoints = [
  { kind: "lan", url: "http://192.0.2.2:8780/" },
  { kind: "tailscale", url: "http://[2001:db8::2]:8780/" },
];
const reply = (result) => ({ ok: true, json: async () => ({ ok: true, result }) });

async function mount(t, { running = true, config = original, intercept } = {}) {
  const requests = [], notices = [], copied = [];
  const state = {
    config, library: "sample", requested: running, phase: running ? "running" : "stopped",
    catalogReady: true, networkReady: true, controlLocked: false, portLocked: running,
    adapters: [], chats: [chat], published: running ? 1 : 0, endpoints: running ? endpoints : [],
  };
  const ctx = { boot: { libraryKey: "sample", libraryRoot: "sample" }, chats: [chat], selected: chat.slug, toast: (text) => notices.push(text) };
  t.mock.timers.enable({ apis: ["setTimeout"] });
  t.mock.method(navigator.clipboard, "writeText", async (url) => { copied.push(url); });
  t.mock.method(globalThis, "fetch", async (_url, options) => {
    const request = JSON.parse(options.body);
    requests.push(request);
    const intercepted = intercept?.(request, options.signal);
    if (intercepted) return intercepted;
    const { method, params } = request;
    if (method === "webPublishQR") return reply("data:image/png;base64,AAAA");
    if (method === "webPublishOpen") return reply(null);
    if (method === "webPublishStart" || method === "webPublishSave") state.config = params;
    if (method === "webPublishStart" || method === "webPublishStop") {
      state.requested = method === "webPublishStart";
      state.phase = state.requested ? "running" : "stopped";
      state.endpoints = state.requested ? endpoints : [];
      state.published = state.requested ? 1 : 0;
    }
    return reply(structuredClone(state));
  });
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  t.after(async () => {
    await React.act(async () => root.unmount());
    container.remove();
  });
  await React.act(async () => root.render(React.createElement(WebPublication, { ctx })));
  return { state, requests, notices, copied, poll: () => React.act(async () => t.mock.timers.tick(1500)) };
}

function button(label) {
  const result = Array.from(document.querySelectorAll("button"))
    .find((el) => (el.getAttribute("aria-label") || el.textContent.trim()) === label);
  assert.ok(result, `missing button: ${label}`);
  return result;
}
const theme = (name) => document.querySelector(`input[aria-label="部署${name}"]`);
const click = (target) => React.act(async () => (typeof target === "string" ? button(target) : target).click());
const addresses = () => Array.from(document.querySelectorAll(".publish-address code"), (el) => el.textContent);

test("local edition choices work without publishing or changing the network draft", async (t) => {
  const { requests } = await mount(t, { running: false });
  await click("打开档案库网页");
  assert.deepEqual(requests.at(-1), { method: "openLibrary", params: { slug: chat.slug, theme: "classic" } });
  const toggle = document.querySelector('button[aria-label="选择本地网页样式"]');
  assert.ok(toggle, "missing theme dropdown toggle");
  for (const name of ["reader", "gallery"]) {
    await click(toggle);
    const option = document.querySelector(`.offline-viewer-menu button[data-theme-key="${name}"]`);
    assert.ok(option, `missing theme option: ${name}`);
    await click(option);
    assert.deepEqual(requests.at(-1), { method: "openLibrary", params: { slug: chat.slug, theme: name } });
  }
  assert.equal(requests.some(r => ["webPublishStart", "webPublishSave"].includes(r.method)), false);
  assert.equal(document.querySelector(".publish-footer"), null);
});

test("legacy configuration starts one new theme and keeps the existing network, scope and lifecycle", async (t) => {
  const { requests } = await mount(t, { running: false });
  assert.equal(theme("经典版").checked, true);
  assert.equal(theme("经典版").disabled, true);
  assert.equal(document.querySelector(".publish-footer"), null);
  await click(theme("映序"));
  await click(theme("经典版"));
  assert.equal(theme("映序").disabled, true);
  await click("启动部署");
  assert.deepEqual(requests.at(-1), { method: "webPublishStart", params: { ...original, themes: ["reader"] } });
  assert.equal(button("默认 · 映序").getAttribute("aria-pressed"), "true");
  assert.equal(document.querySelector(".publish-footer"), null);
});

test("root, fixed theme links, clipboard, browser and QR use the same IPv4 and IPv6 addresses", async (t) => {
  const { requests, copied, poll } = await mount(t, { config: { ...original, themes: ["reader", "classic", "gallery"] } });
  assert.deepEqual(addresses(), endpoints.map((entry) => entry.url));
  await click(document.querySelector(".publish-address"));
  assert.deepEqual(requests.at(-1), { method: "webPublishOpen", params: { url: endpoints[0].url } });
  for (const [name, file] of [["经典版", "index.html"], ["映序", "reader.html"], ["拾光", "gallery.html"]]) {
    await click(name);
    await poll();
    assert.deepEqual(addresses(), endpoints.map((entry) => entry.url + file));
    await click(`复制 局域网 IPv4 ${name} 地址`);
    assert.equal(copied.at(-1), endpoints[0].url + file);
    await click(`打开 Tailscale IPv6 ${name} 地址`);
    assert.deepEqual(requests.at(-1), { method: "webPublishOpen", params: { url: endpoints[1].url + file } });
    await click(`Tailscale IPv6 ${name} 二维码`);
    assert.deepEqual(requests.at(-1), { method: "webPublishQR", params: { url: endpoints[1].url + file } });
    assert.equal(document.querySelector("dialog[open] code").textContent, endpoints[1].url + file);
    await click("关闭二维码");
  }
  await click("默认 · 映序");
  assert.deepEqual(addresses(), endpoints.map((entry) => entry.url));
  assert.equal(document.querySelector(".publish-footer"), null);
});

test("choosing the original default again clears the draft and locked controls prevent new edits", async (t) => {
  const { state, poll } = await mount(t, { config: { ...original, themes: ["classic", "reader", "gallery"] } });
  const setDefault = button("将拾光设为默认入口");
  assert.notEqual(setDefault.dataset.tip, theme("拾光").parentElement.dataset.tip);
  setDefault.focus();
  await click(setDefault);
  assert.equal(document.activeElement, button("拾光是默认入口"));
  assert.equal(button("默认 · 经典版").getAttribute("aria-pressed"), "true");
  await click("将经典版设为默认入口");
  assert.equal(document.querySelector(".publish-footer"), null);
  state.controlLocked = true;
  await poll();
  assert.equal(theme("拾光").disabled, true);
  assert.equal(button("将拾光设为默认入口").disabled, true);
  assert.equal(button("停止部署").disabled, false);
});

test("overview drafts survive polling and saving network settings, then apply together without stale links", async (t) => {
  const config = { ...original, themes: ["reader", "classic"] };
  const { requests, poll } = await mount(t, { config });
  await click("映序");
  await click(theme("拾光"));
  await click("将拾光设为默认入口");
  await click(theme("映序"));
  await click(document.querySelectorAll('input[name="publish-scope"]')[1]);
  await click(chat.name);
  await poll();
  assert.equal(requests.filter((r) => r.method === "webPublishStatus").length, 2);
  assert.deepEqual(addresses(), endpoints.map((entry) => entry.url + "reader.html"));
  assert.match(document.querySelector(".publish-theme-count").textContent, /草稿/);
  assert.doesNotMatch(document.querySelector(".publish-address-themes").textContent, /拾光/);
  await click("部署设置");
  assert.equal(document.querySelector(".publish-footer"), null);
  await click(document.querySelector('input[aria-label="允许 Tailscale 访问"]'));
  await click("恢复设置");
  assert.equal(document.querySelector('input[aria-label="允许 Tailscale 访问"]').checked, true);
  await click(document.querySelector('input[aria-label="允许 IPv6 访问"]'));
  await click("应用设置");
  assert.deepEqual(requests.at(-1).params, { ...config, lanIPv6: false });
  await click("返回部署概览");
  assert.equal(theme("拾光").checked, true);
  assert.equal(button(chat.name).getAttribute("aria-pressed"), "true");
  await click("应用设置");
  assert.deepEqual(requests.at(-1).params, {
    ...config, lanIPv6: false, themes: ["gallery", "classic"],
    scope: { all: false, chats: [{ slug: chat.slug, id: chat.id }] },
  });
  assert.equal(button("默认 · 拾光").getAttribute("aria-pressed"), "true");
  assert.deepEqual(addresses(), endpoints.map((entry) => entry.url));
});

test("an apply error, stopping and restoring leave the saved configuration intact", async (t) => {
  const { notices, requests } = await mount(t, {
    intercept: ({ method }) => method === "webPublishSave" && { ok: true, json: async () => ({ ok: false, error: "保存失败" }) },
  });
  await click(theme("映序"));
  await click("应用设置");
  assert.equal(notices.at(-1), "保存失败");
  assert.equal(theme("映序").checked, true);
  assert.doesNotMatch(document.querySelector(".publish-address-themes").textContent, /映序/);
  await click("停止部署");
  assert.deepEqual(requests.at(-1), { method: "webPublishStop" });
  assert.equal(theme("映序").checked, true);
  await click("恢复设置");
  assert.equal(theme("映序").checked, false);
  assert.equal(document.querySelector(".publish-footer"), null);
});

test("removing a live endpoint cancels a pending QR and ignores a late response", async (t) => {
  let pending, signal;
  const { state, poll } = await mount(t, {
    intercept: ({ method }, controller) => {
      if (method !== "webPublishQR") return;
      signal = controller;
      return new Promise((resolve) => { pending = resolve; });
    },
  });
  await click("经典版");
  await click("局域网 IPv4 经典版 二维码");
  assert.ok(document.querySelector("dialog[open] [aria-busy=true]"));
  state.endpoints = [endpoints[1]];
  await poll();
  assert.equal(signal.aborted, true);
  await React.act(async () => pending(reply("late")));
  assert.equal(document.querySelector("dialog"), null);
});
