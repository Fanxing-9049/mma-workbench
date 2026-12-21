// @ts-nocheck
import { renderOverview } from "./overview";
import { renderLib } from "./library";
import { renderMovie } from "./series";
import { currentPage, currentLib, currentMovieId } from "./router";

/* ================= 实时更新（SSE） ================= */
let _rtTimer = null;
let _rtLast = 0;
const RT_MIN_GAP = 15000;
export function initRealtime(){
  if (!window.EventSource) return;
  let es;
  try { es = new EventSource("/api/events"); } catch(e){ return; }
  es.addEventListener("item", ev => {
    let d = {};
    try { d = JSON.parse((ev && ev.data) || "{}"); } catch(e){}
    const pg = currentPage();
    clearTimeout(_rtTimer);
    // 限流：最多每 15 秒刷新一次，事件风暴时不会反复重建页面
    const wait = Math.max(0, _rtLast + RT_MIN_GAP - Date.now()) + 700;
    _rtTimer = setTimeout(() => {
      _rtLast = Date.now();
      const sy = window.scrollY;
      if (pg === "overview"){
        if (typeof window.__mmaRefreshHome === "function") window.__mmaRefreshHome();
        else renderOverview().then(() => window.scrollTo(0, sy));
      } else if (pg === "lib"){
        if (!d.lib || d.lib === currentLib()) renderLib().then(() => window.scrollTo(0, sy));
      } else if (pg === "movie"){
        if (d.id === currentMovieId() || d.action === "removed") renderMovie();
      }
    }, wait);
  });
}
