// @ts-nocheck
import { $ } from "../../shared/src/index";
import { getDeps, destroyPlayer, curVideo } from "./enginecore";
import { createPlayerBackend } from "./enginebackends";
import { bindEngineEvents } from "./engineevents";

export function mountEngine(eng, src, pos, meta){
  const deps = getDeps();
  const box = $("pvideo");
  // 切换/恢复前退出全屏，避免旧播放器被销毁后浏览器停留在 fullscreen 状态
  if (document.fullscreenElement){ try { document.exitFullscreen().catch(()=>{}); } catch(_){} }
  const pm = $("pmodal"); if (pm) pm.classList.remove("landscape-fs");
  destroyPlayer();
  const transcoded = !!(meta && meta.__transcoding);
  const absPos = Number(pos) || 0;
  const enginePos = transcoded ? 0 : absPos;
  const p0 = deps.getPLAYER();
  if (p0) p0._t0 = transcoded ? absPos : 0;
  deps.setLAST_POS(absPos);
  const subs = (meta && meta.subtitles) || [];
  const subIdx = deps.getSUB_IDX();
  const sub = (subIdx >= 0 && subs[subIdx]) ? subs[subIdx] : null;
  createPlayerBackend(eng, box, src, sub, deps);
  const v = curVideo();
  if (!v) return;
  bindEngineEvents(v, meta, transcoded, enginePos, deps, (e, s, p, m) => mountEngine(e, s, p, m));
  const foot = [meta && meta.container,
    meta && meta.codec && meta.acodec ? meta.codec + "/" + meta.acodec : (meta && meta.codec),
    meta && meta.width ? meta.width + "×" + meta.height : ""].filter(Boolean).join(" · ");
  $("pfoot").textContent = foot + (transcoded ? (foot ? " · " : "") + "ffmpeg 转码" : "");
}
