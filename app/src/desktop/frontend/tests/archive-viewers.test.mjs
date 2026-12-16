import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { test } from "node:test";
import { runInNewContext } from "node:vm";
import { Window } from "happy-dom";

const asset = name => readFileSync(new URL("../../../assets/ui/" + name, import.meta.url), "utf8");

function runtime(t) {
  const window = new Window({ url: "http://localhost/reader.html", settings: { disableJavaScriptFileLoading: true, disableCSSFileLoading: true } });
  t.after(() => window.happyDOM.close());
  const context = { window, document: window.document, localStorage: window.localStorage,
    location: window.location, URL, URLSearchParams, setTimeout, clearTimeout };
  for (const file of ["theme-icons.js", "media-favorites.js", "media-source.js", "reader-chat.js", "reader-calendar.js"]) {
    runInNewContext(asset(file), context, { filename: file });
  }
  return window;
}

test("the two media-first viewers load independently from the classic viewer", () => {
  const classic = asset("index.html");
  assert.match(classic, /assets\/tak-lightbox\.js/);
  assert.match(classic, /assets\/media-light\.js/);
  assert.match(classic, /assets\/media-light\.css/);
  assert.doesNotMatch(classic, /cinema\.js/);
  for (const name of ["reader.html", "gallery.html"]) {
    const html = asset(name);
    for (const script of ["cinema.js", "media-light.js", "media-favorites.js", "media-source.js"]) {
      assert.ok(html.includes("assets/" + script));
    }
    assert.doesNotMatch(html, /assets\/(?:app|tak-bridge|tak-lightbox)\.(?:js|css)|<iframe/);
  }
});

test("date picker follows the visible message, skips empty months and locates the first message of a day", t => {
  const w = runtime(t), cal = w.TAKCalendar;
  const data = cal.calendarData([
    {id:"15", date:"2024-02-29T09:10:30", media:[{kind:"image"}]},
    {id:"16", date:"2024-02-29T10:25:44", media:[{kind:"video"}]},
    {id:"17", date:"2025-03-02T12:00:00"},
    {id:"18", date:"bad date"},
  ], "16");
  assert.equal(data.active,"2024-02-29");
  assert.equal(data.days.get(data.active).count,2);
  assert.equal(data.days.get(data.active).video,1);
  assert.equal(data.days.get(data.active).image,1);
  const panel=w.document.createElement("dialog");
  panel.innerHTML='<div class="cal"></div>';
  w.document.body.append(panel);
  let target;
  cal.mount(panel,data,()=>"",id=>target=id);
  assert.equal(panel.querySelector("input"), null);
  assert.equal(panel.querySelector("[aria-current=date]").dataset.day,"2024-02-29");
  assert.equal(panel.querySelector('[data-day="2024-02-28"]').disabled,true);
  panel.querySelector('[data-step="1"]').click();
  assert.ok(panel.querySelector('[data-day="2025-03-02"]'));
  assert.equal(panel.querySelector('[data-step="1"]').disabled,true);
  panel.querySelector('[data-step="-1"]').click();
  panel.querySelector('[data-day="2024-02-29"]').click();
  assert.equal(target,"15");
});

test("all merge modes preserve text, album targets, captions, repeats and reply navigation", t => {
  const w = runtime(t), chat = { slug: "one", id: "41", name: "群组" };
  const host = w.document.createElement("section");
  const rows = [
    { id: "1", text: "保留这行" },
    { id: "2", text: "保留这行" },
    { id: "3", text: "雨天的桥\n第二行", grouped_id: "a", media: [{ path: "media/image.jpg", kind: "image" }] },
    { id: "4", grouped_id: "a", media: [{ path: "media/clip.mp4", kind: "video", thumb: "thumbs/clip.jpg" }] },
    { id: "5", text: "后续文字", reply_to: "1" },
  ].map((m,i) => ({ from: "A", type: "message", ts: 1725600000 + i, ...m }));
  for (const mode of ["classic", "original", "reconstructed", "sender", "minute", "media"]) {
    let selected, jumped;
    w.TAKTimeline.render(host, rows, { mode, chat, onOpen: r => selected = r,
      onJump: id => jumped = id, onHeart: r => w.TAKFavorites.toggle(chat, r) });
    assert.deepEqual(Array.from(host.querySelectorAll("[data-msg]"), item => item.dataset.msg), ["1","2","3","4","5"]);
    assert.deepEqual(Array.from(host.querySelectorAll(".tl-text"), el => el.textContent),
      ["保留这行","保留这行","雨天的桥\n第二行","后续文字"]);
    host.querySelector(".tl-video .tl-open").click();
    assert.equal(selected.id, "4");
    assert.equal(selected.caption, rows[2].text);
    host.querySelector(".tl-reply").click();
    assert.equal(jumped, "1");
    w.TAKTimeline.dispose(host);
  }
});

test("shared favorites support batch changes without mixing same-name chats or same-name files", t => {
  const w = runtime(t), store = w.TAKFavorites;
  const a = {slug: "album_1", id: "111", name: "album"}, b = {slug:"album_2", id:"222", name:"album"};
  const rows = [{id:"1",path:"media/item.jpg"},{id:"2",path:"media/item.jpg"}];
  assert.equal(store.setMany(a,rows,true), true);
  assert.equal(store.count(a),2);
  assert.equal(store.count(b),0);
  assert.equal(store.toggle(a,rows[0]),false);
  assert.equal(store.has(a,rows[1]),true);
  assert.equal(store.has(b,rows[1]),false);
  assert.equal(w.TAKMediaSource.url(a,"../other/file.jpg"),"");
  assert.equal(w.TAKMediaSource.url(a,"https://external.example/photo.jpg"),"");
});
