// @ts-nocheck
import { $, toast } from "../../shared/src/index";
import { getDeps, destroyPlayer, curVideo, absTime, fmtClock, sendProgress, transcodeURL } from "./enginecore";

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
  if (eng === "artplayer" && typeof Artplayer !== "undefined"){
    const artOpts = {
      container: box, url: src, autoplay: true, volume: 0.8, pip: true, fullscreen: true,
      fullscreenWeb: true, setting: true, playbackRate: true, aspectRatio: true, hotkey: true,
      fastForward: true, autoMini: true, backdrop: true, airplay: false, theme: "#4c8dff", lang: "zh-cn",
      moreVideoAttr: { preload: "auto", playsinline: true },
      customType: { mp4: function(video, url){ video.src = url; } },
    };
    if (sub) artOpts.subtitle = { url: sub.url, type: "vtt", encoding: "utf-8", name: sub.label || "外挂字幕", escape: false };
    // 不把播放器节点搬到 body：避免移动 <video> 后黑屏，也避免销毁时留下盖住页面的孤儿节点
    try { if (typeof Artplayer !== "undefined") Artplayer.FULLSCREEN_WEB_IN_BODY = false; } catch(_){}
    const art = new Artplayer(artOpts);
    deps.setCUR({ kind: "artplayer", video: art.video, art,
      time: () => art.currentTime, seek: (t) => { try { art.currentTime = t; } catch(_){} },
      rate: (r) => { try { art.playbackRate = r; } catch(_){} }, destroy: () => art.destroy() });
    art.on("ready", () => { try { const c = deps.getCUR(); if (c) c.rate(deps.getRATE()); } catch(_){} });
  } else if (eng === "dplayer" && typeof DPlayer !== "undefined"){
    const dpOpts = { container: box, autoplay: true, theme: "#4c8dff", video: { url: src, pic: "" }, danmaku: false };
    if (sub) dpOpts.subtitle = { url: sub.url, type: "webvtt" };
    const dp = new DPlayer(dpOpts);
    deps.setCUR({ kind: "dplayer", video: dp.video, dp,
      time: () => dp.video.currentTime, seek: (t) => { try { dp.seek(t); } catch(_){} },
      rate: (r) => { try { dp.video.playbackRate = r; } catch(_){} }, destroy: () => dp.destroy() });
    if (sub && dp.subtitle && typeof dp.subtitle.show === "function"){ try { dp.subtitle.show(); } catch(_){} }
    try { const c = deps.getCUR(); if (c) c.rate(deps.getRATE()); } catch(_){}
  } else {
    box.innerHTML = '<video id="pnative" controls autoplay playsinline preload="auto" style="display:block;width:100%;height:min(68vh,calc(92vw*0.5625));background:#000"></video>';
    const v = $("pnative"); v.src = src;
    if (sub){ const tr = document.createElement("track"); tr.kind = "subtitles"; tr.src = sub.url; tr.srclang = sub.lang || "zh"; tr.label = sub.label || "外挂字幕"; tr.default = true; v.appendChild(tr); }
    deps.setCUR({ kind: "native", video: v,
      time: () => v.currentTime, seek: (t) => { try { v.currentTime = t; } catch(_){} },
      rate: (r) => { try { v.playbackRate = r; } catch(_){} },
      destroy: () => { try { v.pause(); v.removeAttribute("src"); v.load(); } catch(_){} } });
    if (sub && v.textTracks && v.textTracks[0]){ try { v.textTracks[0].mode = "showing"; } catch(_){} }
    v.addEventListener("loadedmetadata", () => { if (sub && v.textTracks && v.textTracks[0]){ try { v.textTracks[0].mode = "showing"; } catch(_){} } });
  }
  const v = curVideo();
  if (!v) return;
  // 只恢复一次：防止媒体重新加载/元数据再次触发时把进度拉回初始位置
  let resumed = false;
  const tryResume = () => {
    const c = deps.getCUR();
    if (resumed || !c || c.video !== v) return;
    const d = Number(v.duration);
    if (!isFinite(d) || d <= 0) return;
    resumed = true;
    if (enginePos > 1 && enginePos < d - 5){ try { c.seek(enginePos); } catch(_){} }
    try { c.rate(deps.getRATE()); } catch(_){}
  };
  v.addEventListener("loadedmetadata", tryResume);
  v.addEventListener("canplay", tryResume);
  if (v.readyState >= 1) tryResume();
  v.addEventListener("timeupdate", () => {
    const c = deps.getCUR();
    const p = deps.getPLAYER();
    if (!c || c.video !== v || !p) return;
    const a = absTime();
    if (isFinite(a) && a > 0){
      deps.setLAST_POS(a);
      if (p.__recover && a > (Number(p.__recoverFrom) || 0) + 10) p.__recover = 0;
    }
    const now = Date.now(); if (now - deps.getPROG_T() < 10000) return; deps.setPROG_T(now);
    sendProgress(false);
  });
  v.addEventListener("ended", () => {
    const c = deps.getCUR();
    if (!c || c.video !== v) return;
    sendProgress(true);
    if ($("pautonext") && $("pautonext").checked) deps.playNext();
  });
  v.addEventListener("error", () => {
    const c = deps.getCUR();
    if (!c || c.video !== v) return;
    const cur = absTime();
    const t = (isFinite(cur) && cur > 1) ? cur : deps.getLAST_POS();
    const p = deps.getPLAYER();
    if (!transcoded && p){
      const tries = Number(p.__recover || 0);
      if (tries < 1){
        p.__recover = tries + 1;
        p.__recoverFrom = t;
        toast("播放中断，已从 " + fmtClock(t) + " 继续");
        mountEngine(deps.getENG(), p.src, t, p);
        return;
      }
      p.__recover = tries + 1;
      p.__recoverFrom = t;
      toast("当前浏览器不支持该编码，切换 ffmpeg 转码");
      const m2 = Object.assign({}, meta || {}, { __transcoding: true });
      mountEngine(deps.getENG(), transcodeURL(meta, t), t, m2);
      return;
    }
    $("pfoot").textContent = "播放出错（编码 " + ((meta && meta.codec) || "未知") + "），可切换播放器或点外部播放";
  });
  const foot = [meta && meta.container,
    meta && meta.codec && meta.acodec ? meta.codec + "/" + meta.acodec : (meta && meta.codec),
    meta && meta.width ? meta.width + "×" + meta.height : ""].filter(Boolean).join(" · ");
  $("pfoot").textContent = foot + (transcoded ? (foot ? " · " : "") + "ffmpeg 转码" : "");
}
