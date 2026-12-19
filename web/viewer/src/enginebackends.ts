// @ts-nocheck
import { $ } from "../../shared/src/index";
import { trackMedia, stopMedia } from "./enginecore";

export function createPlayerBackend(eng, box, src, sub, deps){
  if (eng === "artplayer" && typeof Artplayer !== "undefined"){
    const artOpts = {
      container: box, url: src, autoplay: true, volume: 0.8, pip: true, fullscreen: true,
      fullscreenWeb: true, setting: true, playbackRate: true, aspectRatio: true, hotkey: true,
      fastForward: true, autoMini: true, backdrop: true, airplay: false, theme: "#4c8dff", lang: "zh-cn",
      moreVideoAttr: { preload: "auto", playsinline: true },
      customType: { mp4: function(video, url){ video.src = url; } },
    };
    if (sub) artOpts.subtitle = { url: sub.url, type: "vtt", encoding: "utf-8", name: sub.label || "外挂字幕", escape: false };
    // 不把播放器节点搬到 body：避免移动 <video> 后黑屏，也避免销毁时留下盖住页面的孤儿节点。
    // RECONNECT_TIME_MAX=0 关闭 ArtPlayer 自带的异步重连：我们自己的 error 处理会 remount，
    // 否则旧实例销毁后 1 秒仍会把 src 写回旧 <video>，出现“后面还有一个在播放/关掉还有声音”。
    try {
      Artplayer.FULLSCREEN_WEB_IN_BODY = false;
      Artplayer.REMOVE_SRC_WHEN_DESTROY = true;
      Artplayer.RECONNECT_TIME_MAX = 0;
    } catch(_){}
    const art = new Artplayer(artOpts);
    trackMedia(art.video);
    deps.setCUR({ kind: "artplayer", video: art.video, art,
      time: () => art.currentTime, seek: (t) => { try { art.currentTime = t; } catch(_){} },
      rate: (r) => { try { art.playbackRate = r; } catch(_){} },
      destroy: () => {
        const v = art.video;
        try { if (v) { v.pause(); v.autoplay = false; } } catch(_){}
        try { art.destroy(); } catch(_){}
        stopMedia(v);
      } });
    art.on("ready", () => { try { const c = deps.getCUR(); if (c) c.rate(deps.getRATE()); } catch(_){} });
  } else if (eng === "dplayer" && typeof DPlayer !== "undefined"){
    const dpOpts = { container: box, autoplay: true, theme: "#4c8dff", video: { url: src, pic: "" }, danmaku: false };
    if (sub) dpOpts.subtitle = { url: sub.url, type: "webvtt" };
    const dp = new DPlayer(dpOpts);
    trackMedia(dp.video);
    deps.setCUR({ kind: "dplayer", video: dp.video, dp,
      time: () => dp.video.currentTime, seek: (t) => { try { dp.seek(t); } catch(_){} },
      rate: (r) => { try { dp.video.playbackRate = r; } catch(_){} },
      destroy: () => {
        const v = dp.video;
        try { if (v) { v.pause(); v.autoplay = false; } } catch(_){}
        try { dp.destroy(); } catch(_){}
        stopMedia(v);
      } });
    if (sub && dp.subtitle && typeof dp.subtitle.show === "function"){ try { dp.subtitle.show(); } catch(_){} }
    try { const c = deps.getCUR(); if (c) c.rate(deps.getRATE()); } catch(_){}
  } else {
    box.innerHTML = '<video id="pnative" controls autoplay playsinline preload="auto" style="display:block;width:100%;height:min(68vh,calc(92vw*0.5625));background:#000"></video>';
    const v = $("pnative"); v.src = src;
    trackMedia(v);
    if (sub){ const tr = document.createElement("track"); tr.kind = "subtitles"; tr.src = sub.url; tr.srclang = sub.lang || "zh"; tr.label = sub.label || "外挂字幕"; tr.default = true; v.appendChild(tr); }
    deps.setCUR({ kind: "native", video: v,
      time: () => v.currentTime, seek: (t) => { try { v.currentTime = t; } catch(_){} },
      rate: (r) => { try { v.playbackRate = r; } catch(_){} }, destroy: () => stopMedia(v) });
    if (sub && v.textTracks && v.textTracks[0]){ try { v.textTracks[0].mode = "showing"; } catch(_){} }
    v.addEventListener("loadedmetadata", () => { if (sub && v.textTracks && v.textTracks[0]){ try { v.textTracks[0].mode = "showing"; } catch(_){} } });
  }
}
