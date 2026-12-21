// @ts-nocheck
import { $, toast } from "../../shared/src/index";
import { absTime, fmtClock, sendProgress, transcodeURL } from "./enginecore";

export function bindEngineEvents(v, meta, transcoded, enginePos, deps, remount){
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
  const errText = () => {
    const code = v && v.error ? v.error.code : 0;
    const map = { 1: "播放被中断", 2: "网络中断，无法继续加载", 3: "视频解码失败", 4: "浏览器不支持该视频格式或编码" };
    const msg = map[code] || "未知播放错误";
    return msg + (code ? "（错误码 " + code + "）" : "");
  };
  v.addEventListener("error", () => {
    const c = deps.getCUR();
    if (!c || c.video !== v) return;
    const cur = absTime();
    const t = (isFinite(cur) && cur > 1) ? cur : deps.getLAST_POS();
    const p = deps.getPLAYER();
    const reason = errText();
    if (!transcoded && p){
      const code = v && v.error ? v.error.code : 0;
      const decodeErr = code === 3 || code === 4;
      // 1) direct strm failed (network/UA) → try the server proxy path once
      if (!decodeErr && p.proxy_src && !p.__proxyTried && p.src !== p.proxy_src){
        p.__proxyTried = true;
        p.__recoverFrom = t;
        toast(reason + "，切换服务端代理");
        remount(deps.getENG(), p.proxy_src, t, p);
        return;
      }
      // 2) transient error → retry same source once
      const tries = Number(p.__recover || 0);
      if (!decodeErr && tries < 1){
        p.__recover = tries + 1;
        p.__recoverFrom = t;
        toast(reason + "，正在从 " + fmtClock(t) + " 重试");
        remount(deps.getENG(), p.src, t, p);
        return;
      }
      // 3) decode/unsupported → HLS transcode (or fragmented MP4 fallback)
      p.__recover = tries + 1;
      p.__recoverFrom = t;
      p.__transcoding = true;
      const url = transcodeURL(meta, t);
      const m2 = Object.assign({}, meta || {}, { __transcoding: true, __hls: url.includes("/api/hls/") });
      toast(reason + (m2.__hls ? "，切换 HLS 转码" : "，切换 ffmpeg 转码"));
      remount(deps.getENG(), url, t, m2);
      return;
    }
    $("pfoot").textContent = "播放出错：" + reason + "（编码 " + ((meta && meta.codec) || "未知") + "），可点「重试」、切换播放器或外部播放";
    toast("播放出错：" + reason);
  });
}
