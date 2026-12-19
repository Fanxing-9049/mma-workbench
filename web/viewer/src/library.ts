// @ts-nocheck
import { $, esc, fmtNum, api } from "../../shared/src/index";

export interface LibraryDeps {
  getCap: () => any;
  currentPage: () => string;
  currentLib: () => string;
  ensureLibs: () => Promise<any>;
  openFolderDetail: (lib: any, rel: any) => any;
}

let deps: LibraryDeps;

export function initLibrary(d: LibraryDeps): void {
  deps = d;
}

let LIBSTATE = null;
const LIBCACHE = new Map();
let LIBCARD_STYLE = "emby";
function libCardTitle(it){
  const raw = String(it.name || "(无名称)");
  const num = String(it.num || "");
  if (num && raw.toUpperCase().startsWith(num.toUpperCase())){
    const rest = raw.slice(num.length).replace(/^[\s\-_:：·]+/, "");
    if (rest) return rest;
  }
  return raw;
}
function libCardAttrs(it, st){
  if (!it.id && it.rel !== undefined){
    return `href="#" data-rel="${esc(it.rel)}" data-lib="${esc(st.lib)}"`;
  }
  if (it.id){
    return `href="#/movie/${encodeURIComponent(it.id)}" data-id="${esc(it.id)}"`;
  }
  return `href="${esc(it.poster || "#")}" target="_blank" rel="noopener"`;
}
function libCardFields(){
  const cap = deps.getCap();
  const raw = cap && cap.lib_card_fields != null ? String(cap.lib_card_fields) : "num,title,date";
  return new Set(raw.split(",").map(x => x.trim()).filter(Boolean));
}
function libCardDate(it){
  const p = String(it.premiere || "").trim();
  if (p && p !== "0000-00-00") return p;
  const y = Number(it.year || 0);
  return y > 0 ? String(y) : "";
}
function libCardHome(it, st){
  const p = it.poster || "";
  const img = p ? `<img src="${esc(p)}" loading="lazy" alt="" draggable="false">` : '<div class="libnoimg">无海报</div>';
  const num = String(it.num || "");
  const title = libCardTitle(it);
  return `<a class="lcard lcard-home" ${libCardAttrs(it, st)} title="${esc(it.name || "(无名称)")}"><div class="rimg">${img}<span class="rcap">${num ? `<span class="rnum">${esc(num)}</span>` : ""}<span class="rtitle">${esc(title)}</span></span></div></a>`;
}
function libCardEmby(it, st){
  const p = it.poster || "";
  const img = p ? `<img src="${esc(p)}" loading="lazy" alt="" draggable="false">` : '<div class="libnoimg">无海报</div>';
  const f = libCardFields();
  const num = String(it.num || "").trim();
  const title = libCardTitle(it);
  const parts = [];
  if (f.has("num") && num) parts.push(`<span class="rnum">${esc(num)}</span>`);
  if (f.has("title")) parts.push(`<span class="rtitle">${esc(title)}</span>`);
  const line1 = parts.length ? `<div class="rline1">${parts.join("")}</div>` : "";
  const line2 = f.has("date") ? `<div class="rdate">${esc(libCardDate(it) || "—")}</div>` : "";
  return `<a class="lcard lcard-emby" ${libCardAttrs(it, st)} title="${esc(it.name || "(无名称)")}"><div class="rimg">${img}</div><div class="rbody">${line1}${line2}</div></a>`;
}
function libCardForLib(it, st){
  return libCardEmby(it, st);
}
function libStyleSync(){
  const bar = $("libStyleBar"); if (!bar) return;
  bar.querySelectorAll("[data-cardstyle]").forEach(b => {
    const on = b.dataset.cardstyle === LIBCARD_STYLE;
    b.classList.toggle("on", on);
    b.setAttribute("aria-pressed", on ? "true" : "false");
  });
  const grid = $("libGrid");
  if (grid){
    grid.classList.toggle("style-home", LIBCARD_STYLE === "home");
    grid.classList.toggle("style-emby", LIBCARD_STYLE === "emby");
  }
}
function libStyleSet(style){
  LIBCARD_STYLE = style === "emby" ? "emby" : "home";
  try { localStorage.setItem("mma_libcard_style", LIBCARD_STYLE); } catch(e){}
  libStyleSync();
  const grid = $("libGrid");
  if (grid && LIBSTATE && LIBSTATE.items){
    grid.innerHTML = LIBSTATE.items.map(it => libCardForLib(it, LIBSTATE)).join("");
  }
}
export function libCard(it, st){
  if (!it.id && it.rel !== undefined){
    const p = it.poster || "";
    return `<a class="lcard" href="#" data-rel="${esc(it.rel)}" data-lib="${esc(st.lib)}" title="${esc(it.name)}"><div class="rimg">${p ? `<img src="${esc(p)}" loading="lazy" alt="" draggable="false">` : ""}${it.num ? `<span class="rnumtag">${esc(it.num)}</span>` : `<span class="rlib">${esc(it.lib || st.lib)}</span>`}</div><div class="rtitle">${esc(it.name || "(无名称)")}</div></a>`;
  }
  const url = it.id ? `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(it.id)}${st.sid ? "&serverId=" + encodeURIComponent(st.sid) : ""}` : (it.poster || "#");
  const pa = it.id ? `data-id="${esc(it.id)}" data-url="${esc(url)}"` : `target="_blank" rel="noopener"`;
  return `<a class="lcard" href="${esc(url)}" ${pa} title="${esc(it.name)}"><div class="rimg">${it.poster ? `<img src="${esc(it.poster)}" loading="lazy" alt="" draggable="false">` : ""}${it.num ? `<span class="rnumtag">${esc(it.num)}</span>` : `<span class="rlib">${esc(it.lib || st.lib)}</span>`}</div><div class="rtitle">${esc(it.name || "(无名称)")}</div></a>`;
}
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
  const st = LIBSTATE; if (!st || st.loading || (!reset && st.done)) return;
  st.loading = true;
  const page = reset ? 1 : st.page + 1;
  const more = $("libMore");
  if (more) more.innerHTML = '<span style="color:var(--dim2);font-size:12px">加载中…</span>';
  try {
    const d = st.folder
      ? await api(`/api/lib/items?lib=${encodeURIComponent(st.lib)}&page=${page}&size=${st.size}`)
      : await api(`/api/emby/items?lib=${encodeURIComponent(st.lib)}&filter=all&q=&page=${page}&size=${st.size}`);
    if (!LIBSTATE || LIBSTATE !== st) return;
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
          if (LIBSTATE === st && deps.currentPage() === "lib" && deps.currentLib() === st.lib) libLoadNext(true);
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
  if (deps.currentPage() !== "lib" || !LIBSTATE || LIBSTATE.done || LIBSTATE.loading) return;
  const el = document.scrollingElement || document.documentElement;
  if (el.scrollTop + window.innerHeight >= el.scrollHeight - 300) libLoadNext(false);
}
window.addEventListener("scroll", libScroll, { passive: true });

/* ================= 媒体库页 ================= */
export async function renderLib(){
  const lib = deps.currentLib();
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">MEDIA LIBRARY</div><div class="h1">${esc(lib)}</div><div class="sub" id="libSub">加载中…</div></div><div class="panel" style="padding:14px"><div class="lgrid style-emby" id="libGrid"><div class="loading" style="grid-column:1/-1">加载中…</div></div></div><div id="libMore" style="text-align:center;padding:14px 0 24px"></div>`;
  const st = await deps.ensureLibs();
  try { const cap = await api("/api/capabilities"); if (cap && cap.lib_card_fields !== undefined) deps.getCap().lib_card_fields = cap.lib_card_fields; } catch(e){}
  const l = ((st && st.libraries) || []).find(x => x.name === lib);
  if (!l){ c.innerHTML = `<div class="empty">没有找到这个库：${esc(lib)}</div>`; return; }
  const grid = $("libGrid");
  if (grid) grid.addEventListener("click", e => {
    const a = e.target.closest(".lcard");
    if (!a) return;
    if (e.ctrlKey || e.metaKey || e.shiftKey) return;
    if (a.dataset.rel !== undefined){
      e.preventDefault();
      deps.openFolderDetail(a.dataset.lib || lib, a.dataset.rel);
      return;
    }
    if (!a.dataset.id) return;
    e.preventDefault();
    location.hash = "#/movie/" + encodeURIComponent(a.dataset.id);
  });
  const hit = LIBCACHE.get(lib);
  if (hit && Date.now() - hit.t < 300000 && hit.items && hit.items.length){
    LIBSTATE = { lib, page: hit.page, size: 60, total: hit.total, loaded: hit.items.length, loading: false, done: hit.done, sid: hit.sid, folder: hit.folder, items: hit.items.slice() };
    if (grid) grid.innerHTML = LIBSTATE.items.map(it => libCardForLib(it, LIBSTATE)).join("");
    libRenderChrome(LIBSTATE);
  } else {
    LIBSTATE = { lib, page: 0, size: 60, total: 0, loaded: 0, loading: false, done: false, sid: "", folder: (l.source === "folder"), items: [] };
    await libLoadNext(true);
  }
  if (LIBSTATE && LIBSTATE.lib === lib) window.scrollTo(0, 0);
}
