// @ts-nocheck
import { $, esc, api } from "../../shared/src/index";
import { initLibCard, libCardForLib } from "./libcard";
import { initLibLoad, libLoadNext, libRenderChrome, libCacheGet } from "./libload";

export { libCard } from "./libcard";

export interface LibraryDeps {
  getCap: () => any;
  currentPage: () => string;
  currentLib: () => string;
  ensureLibs: () => Promise<any>;
  openFolderDetail: (lib: any, rel: any) => any;
}

let deps: LibraryDeps;
let LIBSTATE = null;

export function initLibrary(d: LibraryDeps): void {
  deps = d;
  initLibCard({ getCap: () => deps.getCap(), getState: () => LIBSTATE });
  initLibLoad({ getDeps: () => deps, getState: () => LIBSTATE });
}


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
  const hit = libCacheGet(lib);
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
