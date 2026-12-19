// @ts-nocheck
import { $, esc, fmtNum, api } from "../../shared/src/index";
import { libCard } from "./library";
import { initSeriesDetail } from "./seriesdetail";
import { initMovieDetail, renderMovie } from "./moviedetail";

export interface SeriesDeps {
  currentPage: () => string;
  currentMovieId: () => string;
  currentMovieRoute: () => any;
  currentSearchTerm: () => string;
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
}

let deps: SeriesDeps;

export function initSeries(d: SeriesDeps): void {
  deps = d;
  initSeriesDetail(d);
  initMovieDetail(d);
}

export { renderMovie };

export async function renderSearch(){
  const term = deps.currentSearchTerm();
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SEARCH</div><div class="h1">搜索：${esc(term)}</div><div class="sub" id="searchSub">搜索中…</div></div><div class="panel" style="padding:14px"><div class="lgrid" id="searchGrid"><div class="loading" style="grid-column:1/-1">加载中…</div></div></div>`;
  const grid = $("searchGrid");
  if (!term){ if (grid) grid.innerHTML = '<div class="empty" style="grid-column:1/-1">输入番号或标题开始搜索</div>'; return; }
  try {
    const r = await api(`/api/emby/items?q=${encodeURIComponent(term)}&filter=all&size=60`);
    const items = r.items || [];
    const sub = $("searchSub"); if (sub) sub.textContent = `${fmtNum(r.total || items.length)} 部结果`;
    if (!grid) return;
    if (!items.length){ grid.innerHTML = '<div class="empty" style="grid-column:1/-1">没有找到匹配的内容</div>'; return; }
    grid.innerHTML = items.map(it => libCard(it, {lib:"", sid:r.sid || ""})).join("");
    grid.addEventListener("click", e => {
      const a = e.target.closest(".lcard"); if (!a || !a.dataset.id) return;
      if (e.ctrlKey || e.metaKey || e.shiftKey) return;
      e.preventDefault(); location.hash = "#/movie/" + encodeURIComponent(a.dataset.id);
    });
  } catch(err) {
    if (grid) grid.innerHTML = `<div class="empty" style="grid-column:1/-1">搜索失败：${esc(err.message || err)}</div>`;
  }
}
