import { $, esc, api } from "../../shared/src/index";
import { clearSeriesState } from "./seriesdetail";
import { renderSeriesRoute } from "./episodedetail";
import { renderMovieView } from "./moviedetailview";
import { initMovieDetailBind, bindMovieDetail } from "./moviedetailbind";
import { mountHero, adaptPoster, bindShotLightbox, shotGalleryHtml } from "./detailmedia";

export interface MovieDetailDeps {
  currentMovieId: () => string;
  currentMovieRoute: () => any;
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
}

let deps: MovieDetailDeps;
let MV_STATE = null;

export function initMovieDetail(d: MovieDetailDeps): void {
  deps = d;
  initMovieDetailBind({ getState: () => MV_STATE, openPlayer: d.openPlayer });
}

export async function renderMovie(){
  const id = deps.currentMovieId();
  const c = $("content");
  if (!id){ c.innerHTML = '<div class="empty">无效的影片 ID</div>'; return; }
  c.innerHTML = '<div class="loading">加载中…</div>';
  let d;
  const shotsPromise = api("/api/emby/shots?id=" + encodeURIComponent(id))
    .then(sh => (sh && sh.items) || [])
    .catch(() => []);
  try { d = await api("/api/emby/detail?id=" + encodeURIComponent(id)); }
  catch(e){ c.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; return; }
  if (deps.currentMovieId() !== id) return;
  if (d.episode_mode || d.part_mode){
    const shots = await shotsPromise;
    if (deps.currentMovieId() !== id) return;
    MV_STATE = null;
    renderSeriesRoute(d, shots, deps.currentMovieRoute());
    return;
  }
  clearSeriesState();
  const vs = d.versions || [];
  const selIdx = Math.max(0, vs.findIndex(v => v.current));
  MV_STATE = { d, sel: selIdx };
  // Render the detail immediately; shots can arrive a bit later (first load
  // may generate thumbnails) and fill the gallery slot when ready.
  c.innerHTML = renderMovieView(d, id, [], selIdx);
  bindMovieDetail(d, id);
  mountHero($("kbArt"), d, []);
  adaptPoster($("kbPoster"));
  shotsPromise.then(shots => {
    if (deps.currentMovieId() !== id) return;
    const slot = $("kbShots");
    if (slot) slot.innerHTML = shots.length ? `<h3>剧照 · ${shots.length}</h3>${shotGalleryHtml(shots)}` : "";
    bindShotLightbox(document);
    if (shots.length) mountHero($("kbArt"), d, shots);
  });
}
