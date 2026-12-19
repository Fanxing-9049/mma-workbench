// @ts-nocheck
import { renderOverview } from "./overview";
import { renderLib } from "./library";
import { renderMovie } from "./series";
import { currentPage, currentLib, currentMovieId } from "./router";

/* ================= 实时更新（SSE） ================= */
let _rtTimer = null;
export function initRealtime(){
  if (!window.EventSource) return;
  let es;
  try { es = new EventSource("/api/events"); } catch(e){ return; }
  es.addEventListener("item", ev => {
    let d = {};
    try { d = JSON.parse((ev && ev.data) || "{}"); } catch(e){}
    const pg = currentPage();
    clearTimeout(_rtTimer);
    _rtTimer = setTimeout(() => {
      const sy = window.scrollY;
      if (pg === "overview"){
        renderOverview().then(() => window.scrollTo(0, sy));
      } else if (pg === "lib"){
        if (!d.lib || d.lib === currentLib()) renderLib().then(() => window.scrollTo(0, sy));
      } else if (pg === "movie"){
        if (d.id === currentMovieId() || d.action === "removed") renderMovie();
      }
    }, 700);
  });
}
