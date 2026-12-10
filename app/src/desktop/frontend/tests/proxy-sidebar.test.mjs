import assert from "node:assert/strict";
import { after, before, test } from "node:test";
import { Window } from "happy-dom";
import { createServer } from "vite";
import reactPlugin from "@vitejs/plugin-react";

const dom = new Window({ url: "http://localhost/" });
Object.assign(globalThis, {
  window: dom, document: dom.document, HTMLElement: dom.HTMLElement, Element: dom.Element,
  Node: dom.Node, Event: dom.Event, MouseEvent: dom.MouseEvent,
  MutationObserver: dom.MutationObserver, ResizeObserver: dom.ResizeObserver, IS_REACT_ACT_ENVIRONMENT: true,
});
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.navigator });

let React;
let createRoot;
let server;
let ProxySidebarStatus;
let ProxyPage;
let AppTooltip;

before(async () => {
  React = await import("react");
  ({ createRoot } = await import("react-dom/client"));
  server = await createServer({
    configFile: false, plugins: [reactPlugin()],
    server: { middlewareMode: true, hmr: false }, appType: "custom", logLevel: "silent",
  });
  ({ ProxySidebarStatus } = await server.ssrLoadModule("/src/ProxySidebarStatus.tsx"));
  ({ ProxyPage } = await server.ssrLoadModule("/src/ProxyPage.tsx"));
  ({ AppTooltip } = await server.ssrLoadModule("/src/AppTooltip.tsx"));
});

after(async () => {
  await server?.close();
  await dom.happyDOM.close();
});

const initialSummary = {
  enabled: true, running: true, coreInstalled: true,
  nodeName: "selected-group", effectiveNode: "🇺🇸 美国03", delay: 344,
  downBps: 1024 * 1024, upBps: 868,
};

async function withSidebar(run, { summary = initialSummary, collapsed = false } = {}) {
  const navigation = [];
  const measured = [];
  const notifications = [];
  let setSummary;
  function Harness() {
    const [value, setValue] = React.useState(summary);
    setSummary = setValue;
    return React.createElement(React.Fragment, null, React.createElement(ProxySidebarStatus, {
      summary: value, collapsed,
      onOpenTab: (tab) => navigation.push(tab),
      onDelayMeasured: (node, delay) => {
        measured.push({ node, delay });
        setValue((current) => ({ ...current, delay }));
      },
      onRefresh: () => {},
      toast: (text, error) => notifications.push({ text, error }),
    }), React.createElement(AppTooltip));
  }
  const oldFetch = globalThis.fetch;
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  try {
    await React.act(async () => root.render(React.createElement(Harness)));
    await run({ navigation, measured, notifications, setSummary });
  } finally {
    await React.act(async () => root.unmount());
    container.remove();
    globalThis.fetch = oldFetch;
  }
}

function button(label) {
  const found = Array.from(document.querySelectorAll("button"))
    .find((element) => element.getAttribute("aria-label")?.includes(label));
  assert.ok(found, `button not found: ${label}`);
  return found;
}

test("node, background and throughput open their own tabs without overlapping clicks", async () => {
  await withSidebar(async ({ navigation }) => {
    assert.equal(button("打开节点选择").getAttribute("data-tip"), "点击查看并切换代理节点");
    assert.equal(button("打开流量监控").getAttribute("data-tip"), "点击打开流量监控，查看实时流量和历史统计");
    assert.equal(button("重新测量当前节点延迟").getAttribute("data-tip"), "点击重新测量当前节点延迟");
    assert.match(document.querySelector(".side-proxy-pill").getAttribute("data-tip"), /点击打开节点选择/);
    await React.act(async () => button("打开节点选择").click());
    await React.act(async () => document.querySelector(".side-proxy-pill").click());
    await React.act(async () => button("打开流量监控").click());
    assert.deepEqual(navigation, ["nodes", "nodes", "monitor"]);
  });
});

test("mouse hover displays a distinct tooltip for each sidebar region", async () => {
  await withSidebar(async () => {
    const cases = [
      [button("打开节点选择"), "点击查看并切换代理节点"],
      [button("打开流量监控"), "点击打开流量监控，查看实时流量和历史统计"],
      [button("重新测量当前节点延迟"), "点击重新测量当前节点延迟"],
      [document.querySelector(".side-proxy-dot"), "点击打开节点选择"],
    ];
    for (const [element, expected] of cases) {
      await React.act(async () => element.dispatchEvent(new dom.PointerEvent("pointerover", { bubbles: true, pointerType: "mouse" })));
      assert.match(document.querySelector('[role="tooltip"]')?.textContent || "", new RegExp(expected));
    }
  });
});

test("latency measures the effective node in place and prevents repeat requests", async () => {
  await withSidebar(async ({ navigation, measured }) => {
    let resolveFetch;
    const requests = [];
    globalThis.fetch = (_url, options) => {
      requests.push(JSON.parse(options.body));
      return new Promise((resolve) => { resolveFetch = resolve; });
    };
    await React.act(async () => button("重新测量当前节点延迟").click());
    const busy = button("正在测量当前节点延迟");
    assert.equal(busy.disabled, true);
    assert.equal(busy.getAttribute("aria-busy"), "true");
    assert.ok(busy.querySelector(".spin"));
    busy.click();
    assert.deepEqual(requests, [{ method: "proxyTestDelay", params: { node: "🇺🇸 美国03" } }]);
    assert.deepEqual(navigation, []);
    await React.act(async () => resolveFetch({ ok: true, json: async () => ({ ok: true, result: { node: "🇺🇸 美国03", delay: 120 } }) }));
    assert.deepEqual(measured, [{ node: "🇺🇸 美国03", delay: 120 }]);
    assert.match(button("重新测量当前节点延迟").textContent, /120 ms/);
    assert.deepEqual(navigation, []);
  });
});

test("node change cancels the pending measurement and never applies its result to the new node", async () => {
  await withSidebar(async ({ measured, notifications, setSummary }) => {
    let signal;
    globalThis.fetch = (_url, options) => new Promise((_resolve, reject) => {
      signal = options.signal;
      signal.addEventListener("abort", () => reject(new Error("aborted")), { once: true });
    });
    await React.act(async () => button("重新测量当前节点延迟").click());
    await React.act(async () => setSummary({ ...initialSummary, effectiveNode: "新节点", delay: 81 }));
    assert.equal(signal.aborted, true);
    assert.match(button("重新测量当前节点延迟").textContent, /81 ms/);
    assert.deepEqual(measured, []);
    assert.deepEqual(notifications, []);
  });
});

test("failed latency shows a retryable timeout without navigating", async () => {
  await withSidebar(async ({ navigation, measured }) => {
    globalThis.fetch = async () => ({ ok: true, json: async () => ({ ok: true, result: { node: "🇺🇸 美国03", delay: -1 } }) });
    await React.act(async () => button("重新测量当前节点延迟").click());
    assert.deepEqual(measured, [{ node: "🇺🇸 美国03", delay: -1 }]);
    assert.match(button("重新测量当前节点延迟").textContent, /超时/);
    assert.equal(button("重新测量当前节点延迟").disabled, false);
    assert.deepEqual(navigation, []);
  });
});

test("collapsed and stopped sidebar states retain node navigation", async () => {
  await withSidebar(async ({ navigation }) => {
    assert.equal(document.querySelectorAll("button").length, 1);
    await React.act(async () => button("打开节点选择").click());
    assert.deepEqual(navigation, ["nodes"]);
  }, { collapsed: true });
  await withSidebar(async ({ navigation }) => {
    assert.equal(document.querySelector(".side-proxy-rates"), null);
    await React.act(async () => button("打开节点选择").click());
    assert.deepEqual(navigation, ["nodes"]);
  }, { summary: { enabled: false, running: false, coreInstalled: true } });
});

test("proxy page honors each requested tab even after a previous tab was cached", async () => {
  const oldFetch = globalThis.fetch;
  globalThis.fetch = async (_url, options) => {
    const { method } = JSON.parse(options.body);
    const result = method === "proxyStatus"
      ? { running: false, enabled: false, coreInstalled: false, profiles: [], groups: [], interfaces: [] }
      : null;
    return { ok: true, json: async () => ({ ok: true, result }) };
  };
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  let handled = 0;
  const props = { toast: () => {}, pickYAML: async () => "", pickExe: async () => "", onTabRequestHandled: () => { handled++; } };
  const selectedTab = () => document.querySelector('[role="tab"][aria-selected="true"]')?.textContent;
  try {
    await React.act(async () => root.render(React.createElement(ProxyPage, { ...props, tabRequest: { tab: "monitor" } })));
    assert.match(selectedTab(), /流量监控/);
    await React.act(async () => root.render(React.createElement(ProxyPage, { ...props, tabRequest: { tab: "nodes" } })));
    assert.match(selectedTab(), /节点选择/);
    await React.act(async () => root.render(React.createElement(ProxyPage, { ...props, tabRequest: { tab: "monitor" } })));
    assert.match(selectedTab(), /流量监控/);
    assert.equal(handled, 3);
  } finally {
    await React.act(async () => root.unmount());
    container.remove();
    globalThis.fetch = oldFetch;
  }
});
