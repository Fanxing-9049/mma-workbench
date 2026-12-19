// @ts-nocheck
import { $, esc, fmtNum, api } from "../../shared/src/index";
import { libCardForLib } from "./libcard";

const LIBCACHE = new Map();
let deps;
let getState;
export function initLibLoad(d){
  deps = d.getDeps;
  getState = d.getState;
}
export function libCacheGet(lib){ return LIBCACHE.get(lib); }
export function libRenderChrome(st){
  const sub = $("libSub");
  if (sub) sub.textContent = `${fmtNum(st.total)} 部 · 已加载 ${fmtNum(st.loaded)} 部` + (st.folder ? " · 文件夹库" : " · Emby 库");
  const more = $("libMore");
  if (more){
    more.innerHTML = st.done ? (st.total ? '<span style="color:var(--dim2);font-size:12px">已全部加载</span>' : "")
      : `<button class="btn" id="libMoreBtn">加载更多（剩余 ${fmtNum(Math.max(0, st.total - st.loaded))}）</button>`;
    const mb = $("libMoreBtn"); if (mb) mb.onclick = () => libLoadNext(false);
  }
}
export async function libLoadNext(reset){
  const st = getState(); if (!st || st.loading || (!reset && st.done)) return;
  st.loading = true;
  const page = reset ? 1 : st.page + 1;
  const more = $("libMore");
  if (more) more.innerHTML = '<span style="color:var(--dim2);font-size:12px">加载中…</span>';
  try {
    const d = st.folder
      ? await api(`/api/lib/items?lib=${encodeURIComponent(st.lib)}&page=${page}&size=${st.size}`)
      : await api(`/api/emby/items?lib=${encodeURIComponent(st.lib)}&filter=all&q=&page=${page}&size=${st.size}`);
    if (!getState() || getState() !== st) return;
    const items = d.items || [];
    if (reset){ st.sid = d.sid || ""; st.items = []; }
    const wrap = $("libGrid"); if (!wrap) return;
    if (reset) wrap.innerHTML = "";
    if (!items.length && reset) wrap.innerHTML = '<div class="empty" style="grid-column:1/-1">这个库没有内容</div>';
    else if (items.length) wrap.insertAdjacentHTML("beforeend", items.map(it => libCardForLib(it, st)).join(""));
    st.items = (st.items || []).concat(items);
    st.page = page;
    st.total = d.total || 0;
    st.loaded = st.items.length;
    st.done = st.loaded >= st.total || items.length < st.size;
    LIBCACHE.set(st.lib, { t: Date.now(), items: st.items, total: st.total, sid: st.sid, folder: st.folder, page: st.page, done: st.done });
    libRenderChrome(st);
    if (reset && !st.folder && st.total === 0){
      st.emptyRetries = (st.emptyRetries || 0) + 1;
      if (st.emptyRetries <= 10){
        setTimeout(() => {
          if (getState() === st && deps.currentPage() === "lib" && deps.currentLib() === st.lib) libLoadNext(true);
        }, 2000);
      }
    }
  } catch(e){
    if (more) more.innerHTML = `<span style="color:var(--bad);font-size:12px">加载失败：${esc(e.message)}</span>`;
  } finally {
    st.loading = false;
  }
}
export function libScroll(){
  if (deps.currentPage() !== "lib" || !getState() || getState().done || getState().loading) return;
  const el = document.scrollingElement || document.documentElement;
  if (el.scrollTop + window.innerHeight >= el.scrollHeight - 300) libLoadNext(false);
}
window.addEventListener("scroll", libScroll, { passive: true });
