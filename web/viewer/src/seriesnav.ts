import { seriesSeasonRoute } from "./serieshelpers";
import { seriesBindFileActions } from "./seriesactions";

export interface SeriesNavDeps {
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
  getState: () => any;
  currentPage: () => string;
  currentMovieRoute: () => any;
}

let deps: SeriesNavDeps;

export function initSeriesNav(d: SeriesNavDeps): void {
  deps = d;
}

function seriesPlayVersion(d, v){
  if (!v){ deps.openPlayer(d.id); return; }
  if (String(v.id) !== String(d.id)) deps.openPlayer(v.id);
  else if (v.file) deps.openPlayer(d.id, "", v.file);
  else deps.openPlayer(d.id);
}
function seriesGoBack(d, r){
  if (d && d.part_mode){
    location.hash = "#/movie/" + encodeURIComponent(d.id);
    return;
  }
  if (r.view === "episode"){
    location.hash = seriesSeasonRoute(d.id, r.season || 0);
    return;
  }
  if (r.view === "season"){
    location.hash = "#/movie/" + encodeURIComponent(d.id);
    return;
  }
  location.hash = "#/overview";
}
export function seriesBindNav(d, root, r, rerender){
  root.querySelectorAll("[data-se-route]").forEach(el => {
    el.onclick = (e) => {
      if (e.target.closest("button[data-se-play],button[data-se-file-act]")) return;
      location.hash = el.dataset.seRoute;
    };
  });
  root.querySelectorAll("[data-se-play]").forEach(btn => {
    btn.onclick = (e) => {
      e.stopPropagation();
      const file = btn.dataset.sePlay || "";
      const v = (d.versions || []).find(x => x.file === file) || null;
      seriesPlayVersion(d, v);
    };
  });
  root.querySelectorAll("[data-se-back]").forEach(btn => {
    btn.onclick = () => seriesGoBack(d, r);
  });
  root.querySelectorAll("[data-se-back-season]").forEach(btn => {
    btn.onclick = () => { location.hash = seriesSeasonRoute(d.id, btn.dataset.seBackSeason || 0); };
  });
  seriesBindFileActions(d, root, rerender);
}
/* 键盘回退键（Backspace）逐层返回：单集 → 季 → 剧集 → 首页 */
document.addEventListener("keydown", e => {
  if (e.key !== "Backspace" && e.key !== "BrowserBack") return;
  if (e.ctrlKey || e.metaKey || e.altKey) return;
  const t = e.target as HTMLElement;
  if (t && (t.tagName === "INPUT" || t.tagName === "TEXTAREA" || t.tagName === "SELECT" || t.isContentEditable)) return;
  if (deps.currentPage() !== "movie") return;
  const r = deps.currentMovieRoute();
  const state = deps.getState();
  if (state && state.d && state.d.id === r.id){
    e.preventDefault();
    seriesGoBack(state.d, r);
    return;
  }
  e.preventDefault();
  location.hash = "#/overview";
});
