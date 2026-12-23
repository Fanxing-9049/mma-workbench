import { $, esc } from "../../shared/src/index";
import { renderMovie, renderSearch } from "./series";
import { renderLib } from "./library";
import { renderOverview, renderFavorites, renderContinue } from "./overview";

let CAP = {mdc:true, emby:true, version:""};
export function getCap(){ return CAP; }
export function setCap(v){ CAP = v; }

const PAGES = {
  overview: ["", "首页", renderOverview],
  favorites:["", "收藏", renderFavorites],
  continue: ["", "继续播放", renderContinue],
  lib:      ["首页", "媒体库", renderLib],
  movie:    ["", "详情", renderMovie],
  search:   ["", "搜索", renderSearch],
};
/* ================= router ================= */
export function currentPage(){ const h = (location.hash || "#/overview").replace(/^#\/?/, ""); if (h.startsWith("lib/")) return "lib"; if (h.startsWith("movie/")) return "movie"; if (h.startsWith("search/")) return "search"; return PAGES[h] ? h : "overview"; }
export function currentMovieRoute(){
  const h = (location.hash || "").replace(/^#\/?/, "");
  if (!h.startsWith("movie/")) return { id:"", view:"home", season:null, episode:null };
  const parts = h.slice(6).split("/");
  let id = parts[0] || "";
  try { id = decodeURIComponent(id); } catch(e){}
  if (parts[1] === "season" && parts[2] !== undefined && parts[2] !== ""){
    const s = parseInt(parts[2], 10);
    if (!isNaN(s)) return { id, view:"season", season:s, episode:null };
  }
  if (parts[1] === "episode" && parts[2] !== undefined && parts[3] !== undefined){
    const s = parseInt(parts[2], 10), e = parseInt(parts[3], 10);
    if (!isNaN(s) && !isNaN(e)) return { id, view:"episode", season:s, episode:e };
  }
  return { id, view:"home", season:null, episode:null };
}
export function currentMovieId(){ return currentMovieRoute().id; }
export function currentLib(){ const h = (location.hash || "").replace(/^#\/?/, ""); if (!h.startsWith("lib/")) return ""; try { return decodeURIComponent(h.slice(4)); } catch(e){ return ""; } }
export function currentSearchTerm(){ const h = (location.hash || "").replace(/^#\/?/, ""); if (!h.startsWith("search/")) return ""; try { return decodeURIComponent(h.slice(7)); } catch(e){ return ""; } }
const ADMIN_REDIRECT = { emby: "emby", mdc: "mdc", tasks: "tasks", actresses: "actresses", data: "data", settings: "settings", logs: "logs", gaps: "gaps", history: "history" };
function applyCapabilities(){
  if ($("ver") && CAP.version) $("ver").textContent = "v" + CAP.version;
}
export function route(){
  const raw = (location.hash || "#/overview").replace(/^#\/?/, "").split("/")[0];
  if (ADMIN_REDIRECT[raw]){ location.replace("/admin#/" + ADMIN_REDIRECT[raw]); return; }
  const pg = currentPage();
  document.body.classList.toggle("pg-overview", pg === "overview");
  document.body.classList.toggle("pg-movie", pg === "movie");
  document.querySelectorAll<HTMLElement>(".sitem").forEach(s => s.classList.toggle("active", s.dataset.page === pg));
  const meta = PAGES[pg];
  const mlabel = pg === "lib" ? (currentLib() || "媒体库") : meta[1];
  $("crumb").innerHTML = meta[0] ? `${meta[0]} / <b>${esc(mlabel)}</b>` : `<b>${esc(mlabel)}</b>`;
  window.scrollTo(0, 0);
  meta[2]();
}
document.querySelectorAll<HTMLElement>(".sitem").forEach(s => s.onclick = () => {
  const h = "#/" + s.dataset.page;
  if ((location.hash || "#/overview") === h) route();
  else location.hash = h;
});
window.addEventListener("hashchange", route);
