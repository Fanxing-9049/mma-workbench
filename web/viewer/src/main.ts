// @ts-nocheck
import "./styles.css";
import { api } from "../../shared/src/index";
import { openPlayer, openFolderDetail, openFolderPlayer, bindPlayer, initPlayer } from "./player";
import { initOverview } from "./overview";
import { initSeries } from "./series";
import { initPosterOrient } from "./posterorient";
import { initLibrary } from "./library";
import {
  currentPage, currentLib, currentMovieId, currentMovieRoute, currentSearchTerm,
  ensureLibs, startRail, getCap, setCap, setCfg, renderTopDisk, route, initRealtime,
} from "./shell";

initOverview({
  currentPage, ensureLibs, openFolderDetail, openFolderPlayer, openPlayer, startRail,
});
initLibrary({
  getCap, currentPage, currentLib, ensureLibs, openFolderDetail,
});
initSeries({
  currentPage, currentMovieId, currentMovieRoute, currentSearchTerm, openPlayer,
});
initPlayer({});
bindPlayer();
initPosterOrient();

/* ================= boot ================= */
(async () => {
  try {
    const me = await fetch("/api/me", { credentials: "same-origin" });
    if (!me.ok) {
      document.body.classList.remove("logged-in");
      return;
    }
    document.body.classList.add("logged-in");
  } catch(e) { return; }
  try {
    const cap = await api("/api/capabilities");
    setCap(Object.assign({ mdc:true, emby:true }, cap));
  } catch(e){}
  // 配置只用于顶部磁盘条，不阻塞首页渲染；/api/config 偶发慢查询时首页仍可立即出内容
  api("/api/config").then(d => { setCfg(d); renderTopDisk(); }).catch(() => {});
  route();
  initRealtime();
})();
