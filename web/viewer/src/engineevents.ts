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
        remount(deps.getENG(), p.src, t, p);
        return;
      }
      p.__recover = tries + 1;
      p.__recoverFrom = t;
      toast("当前浏览器不支持该编码，切换 ffmpeg 转码");
      const m2 = Object.assign({}, meta || {}, { __transcoding: true });
      remount(deps.getENG(), transcodeURL(meta, t), t, m2);
      return;
    }
    $("pfoot").textContent = "播放出错（编码 " + ((meta && meta.codec) || "未知") + "），可切换播放器或点外部播放";
  });
}
