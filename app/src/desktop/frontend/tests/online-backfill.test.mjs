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
let OnlineUpdateDialog;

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
  ({ OnlineUpdateDialog } = await server.ssrLoadModule("/src/OnlineUpdateDialog.tsx"));
});

after(async () => {
  await server?.close();
  await dom.happyDOM.close();
});

const onlineTarget = (id) => ({ peer: `channel:${id}`, id, name: "todo", type: "group" });
const preview = (overrides = {}) => ({
  peer: "channel:2463959656", chat: "todo", existed: true, backfillOnly: true,
  messages: 0, service: 0, images: 1, videos: 0, audio: 0, files: 0, other: 0,
  media: 1, bytes: 100, localMessages: 1, localMedia: 0,
  ...overrides,
});
const localPreview = (slug) => ({
  slug, chat: "todo", messages: 1, media: 0, missing: 1, knownCount: 1, knownBytes: 100,
  images: 1, videos: 0, audio: 0, files: 0, other: 0, freeBytes: 0, spaceShort: false,
});

async function exerciseDialog(target, responses) {
  const requests = [];
  const notifications = [];
  const started = [];
  const oldFetch = globalThis.fetch;
  globalThis.fetch = async (_url, options) => {
    const request = JSON.parse(options.body);
    requests.push(request);
    const result = responses[request.method];
    if (result === undefined) throw new Error(`Unexpected RPC: ${request.method}`);
    return { ok: true, json: async () => ({ ok: true, result: typeof result === "function" ? result(request.params) : result }) };
  };
  const container = document.createElement("div");
  document.body.appendChild(container);
  const root = createRoot(container);
  try {
    await React.act(async () => {
      root.render(React.createElement(OnlineUpdateDialog, {
        target,
        onClose: () => {},
        onStarted: (task) => started.push(task),
        toast: (message) => notifications.push(message),
      }));
    });
    const button = Array.from(document.querySelectorAll("button"))
      .find((element) => element.textContent.includes("开始补全") || element.textContent.includes("开始同步") || element.textContent.includes("开始归档"));
    assert.ok(button, "preview should present its start button");
    await React.act(async () => button.click());
    return { requests, notifications, started, text: document.body.textContent };
  } finally {
    await React.act(async () => root.unmount());
    container.remove();
    globalThis.fetch = oldFetch;
  }
}

for (const [id, slug] of [[2463959656, "todo-2463959656"], [4203500547, "todo-4203500547"]]) {
  test(`online backfill starts the matching local archive for same-name chat ${id}`, async () => {
    const result = await exerciseDialog(onlineTarget(id), {
      onlineExportPreview: preview({ peer: `channel:${id}`, localSlug: slug }),
      onlineExportPreviewProgress: { active: false },
      startOneClick: "task-1",
    });
    assert.deepEqual(result.requests.find((r) => r.method === "startOneClick")?.params, { slug });
    assert.equal(result.requests.some((r) => r.method === "onlineExport"), false);
    assert.deepEqual(result.started, ["task-1"]);
  });
}

for (const mode of ["backfill", "sync"]) {
  test(`local ${mode} keeps its selected archive`, async () => {
    const slug = "existing-local-archive";
    const result = await exerciseDialog({ peer: `local:${slug}`, name: "todo", slug, mode }, {
      previewBackfill: localPreview(slug),
      startOneClick: "task-local",
    });
    assert.deepEqual(result.requests.find((r) => r.method === "previewBackfill")?.params, { slug });
    assert.deepEqual(result.requests.find((r) => r.method === "startOneClick")?.params, { slug });
    assert.deepEqual(result.started, ["task-local"]);
  });
}

test("a manually selected local archive is preserved through online backfill", async () => {
  const slug = "manually-selected-archive";
  const result = await exerciseDialog({ ...onlineTarget(2463959656), slug, mode: "online" }, {
    onlineExportPreview: preview({ localSlug: slug }),
    onlineExportPreviewProgress: { active: false },
    startOneClick: "task-manual",
  });
  assert.equal(result.requests.find((r) => r.method === "onlineExportPreview")?.params.slug, slug);
  assert.deepEqual(result.requests.find((r) => r.method === "startOneClick")?.params, { slug });
  assert.deepEqual(result.started, ["task-manual"]);
});

test("missing online preview archive identity fails without starting a download", async () => {
  const result = await exerciseDialog(onlineTarget(2463959656), {
    onlineExportPreview: preview(),
    onlineExportPreviewProgress: { active: false },
    startOneClick: "must-not-start",
  });
  assert.equal(result.requests.some((r) => r.method === "startOneClick"), false);
  assert.match(result.text, /重新统计/);
  assert.deepEqual(result.started, []);
});

test("online preview with new messages still starts an online export", async () => {
  const result = await exerciseDialog(onlineTarget(2463959656), {
    onlineExportPreview: preview({ backfillOnly: false, messages: 2, token: "prepared" }),
    onlineExportPreviewProgress: { active: false },
    onlineExport: { chat: "todo", messages: 2, taskId: "task-online" },
    onlineExportDiscard: null,
  });
  assert.deepEqual(result.requests.find((r) => r.method === "onlineExport")?.params, {
    peer: "channel:2463959656", timeout: 300, token: "prepared", slug: "",
  });
  assert.equal(result.requests.some((r) => r.method === "startOneClick"), false);
  assert.deepEqual(result.started, ["task-online"]);
});
