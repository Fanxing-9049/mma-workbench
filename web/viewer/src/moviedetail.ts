// @ts-nocheck
import { $, esc, api } from "../../shared/src/index";
import { clearSeriesState } from "./seriesdetail";
import { renderSeriesRoute } from "./episodedetail";
import { renderMovieView } from "./moviedetailview";
import { initMovieDetailBind, bindMovieDetail } from "./moviedetailbind";
import { mountHero, adaptPoster } from "./detailmedia";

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
  let d, shots = [];
  try { d = await api("/api/emby/detail?id=" + encodeURIComponent(id)); }
  catch(e){ c.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; return; }
  if (deps.currentMovieId() !== id) return;
  try { const sh = await api("/api/emby/shots?id=" + encodeURIComponent(id)); shots = (sh && sh.items) || []; } catch(e){}
  if (deps.currentMovieId() !== id) return;
  if (d.episode_mode){
    MV_STATE = null;
    renderSeriesRoute(d, shots, deps.currentMovieRoute());
    return;
  }
  clearSeriesState();
  const vs = d.versions || [];
  const selIdx = Math.max(0, vs.findIndex(v => v.current));
  MV_STATE = { d, sel: selIdx };
  c.innerHTML = renderMovieView(d, id, shots, selIdx);
  bindMovieDetail(d, id);
  mountHero($("kbArt"), d, shots);
  adaptPoster($("kbPoster"));
}
