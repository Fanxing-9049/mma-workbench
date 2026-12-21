// @ts-nocheck
import Hls from "hls.js";
import { $ } from "../../shared/src/index";
import { trackMedia, stopMedia } from "./enginecore";

// Attach an hls.js instance for the web HLS transcode route. Resumes from the
// ?start= query so the server's 1s/2s segments line up with the saved position.
function attachHls(video, url, owner){
  let startPos = -1;
  const m = /[?&]start=([0-9.]+)/.exec(url || "");
  if (m){ const s = Number(m[1]); if (isFinite(s) && s > 0) startPos = s; }
  if (Hls.isSupported()){
    const hls = new Hls({ enableWorker: true, lowLatencyMode: false, backBufferLength: 90, maxBufferLength: 30, startPosition: startPos });
    hls.loadSource(url);
    hls.attachMedia(video);
    if (owner) owner.hls = hls;
    let fatalN = 0;
    hls.on(Hls.Events.ERROR, (_e, data) => {
      if (!data || !data.fatal) return;
      fatalN++;
      if (fatalN <= 2){
        if (data.type === Hls.ErrorTypes.NETWORK_ERROR){ try { hls.startLoad(); } catch(_){} }
        else if (data.type === Hls.ErrorTypes.MEDIA_ERROR){ try { hls.recoverMediaError(); } catch(_){} }
        else { try { hls.destroy(); } catch(_){} }
        return;
      }
      try { hls.destroy(); } catch(_){}
      try { video.dispatchEvent(new Event("error")); } catch(_){}
    });
    return hls;
  }
  if (video.canPlayType("application/vnd.apple.mpegurl")) video.src = url;
  return null;
}

export function createPlayerBackend(eng, box, src, sub, deps){
  const isHls = /\.m3u8(\?|$)/.test(src || "");
  if (eng === "artplayer" && typeof Artplayer !== "undefined"){
    const artOpts = {
      container: box, url: src, autoplay: true, volume: 0.8, pip: true, fullscreen: true,
      fullscreenWeb: true, setting: true, playbackRate: true, aspectRatio: true, hotkey: true,
      fastForward: true, autoMini: true, backdrop: true, airplay: false, theme: "#4c8dff", lang: "zh-cn",
      moreVideoAttr: { preload: "auto", playsinline: true },
      customType: {
        m3u8: function(video, url, art){ attachHls(video, url, art); },
        mp4: function(video, url){ video.src = url; },
      },
    };
    if (isHls) artOpts.type = "m3u8";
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
    art.on("destroy", () => { try { if (art.hls) art.hls.destroy(); } catch(_){} });
  } else if (eng === "dplayer" && typeof DPlayer !== "undefined"){
    const dpOpts = { container: box, autoplay: true, theme: "#4c8dff", video: { url: src, pic: "" }, danmaku: false };
    if (isHls){
      dpOpts.video.type = "customHls";
      dpOpts.customType = { customHls: function(video, player){ attachHls(video, src, player); } };
    }
    if (sub) dpOpts.subtitle = { url: sub.url, type: "webvtt" };
    const dp = new DPlayer(dpOpts);
    trackMedia(dp.video);
    deps.setCUR({ kind: "dplayer", video: dp.video, dp,
      time: () => dp.video.currentTime, seek: (t) => { try { dp.seek(t); } catch(_){} },
      rate: (r) => { try { dp.video.playbackRate = r; } catch(_){} },
      destroy: () => {
        const v = dp.video;
        try { if (dp.hls) dp.hls.destroy(); } catch(_){}
        try { if (v) { v.pause(); v.autoplay = false; } } catch(_){}
        try { dp.destroy(); } catch(_){}
        stopMedia(v);
      } });
    if (sub && dp.subtitle && typeof dp.subtitle.show === "function"){ try { dp.subtitle.show(); } catch(_){} }
    try { const c = deps.getCUR(); if (c) c.rate(deps.getRATE()); } catch(_){}
  } else {
    box.innerHTML = '<video id="pnative" controls autoplay playsinline preload="auto" style="display:block;width:100%;height:min(68vh,calc(92vw*0.5625));background:#000"></video>';
    const v = $("pnative");
    let nhls = null;
    if (isHls) nhls = attachHls(v, src, {}); else v.src = src;
    trackMedia(v);
    if (sub){ const tr = document.createElement("track"); tr.kind = "subtitles"; tr.src = sub.url; tr.srclang = sub.lang || "zh"; tr.label = sub.label || "外挂字幕"; tr.default = true; v.appendChild(tr); }
    deps.setCUR({ kind: "native", video: v,
      time: () => v.currentTime, seek: (t) => { try { v.currentTime = t; } catch(_){} },
      rate: (r) => { try { v.playbackRate = r; } catch(_){} }, destroy: () => { try { if (nhls) nhls.destroy(); } catch(_){} stopMedia(v); } });
    if (sub && v.textTracks && v.textTracks[0]){ try { v.textTracks[0].mode = "showing"; } catch(_){} }
    v.addEventListener("loadedmetadata", () => { if (sub && v.textTracks && v.textTracks[0]){ try { v.textTracks[0].mode = "showing"; } catch(_){} } });
  }
}
