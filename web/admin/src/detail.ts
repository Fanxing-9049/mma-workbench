// @ts-nocheck
import { $, esc, api, toast } from "../../shared/src/index";
import { ELIB_CACHE, loadEmby } from "./emby";

export interface DetailDeps {
  getCap: () => any;
  getMdcSt: () => any;
  openMdcDetail: (tid: any) => void;
  closeMdcDetail: () => void;
}

let deps: DetailDeps;

export function initDetail(d: DetailDeps): void {
  deps = d;
}

/* ================= in-dashboard Emby player (ArtPlayer) ================= */
let ART = null, PLAYER = null, PROG_T = 0;
function exitAdminFs(art){
  try { if (document.fullscreenElement && document.exitFullscreen) document.exitFullscreen().catch(()=>{}); } catch(_){}
  try { if (art && art.fullscreenWeb) art.fullscreenWeb = false; } catch(_){}
}
function stopMediaEl(v){
  if (!v) return;
  try { v.pause(); } catch(_){}
  try { v.autoplay = false; v.removeAttribute("autoplay"); } catch(_){}
  try { v.removeAttribute("src"); v.load(); } catch(_){}
}
function destroyArt(){
  exitAdminFs(ART);
  const v = ART && ART.video;
  if (v){ try { v.pause(); v.autoplay = false; } catch(_){} }
  if (ART){ try { ART.destroy(); } catch(_){} ART = null; }
  stopMediaEl(v);
}
function sendProgress(stopped){
  if (!PLAYER || !ART) return;
  const v = ART.video || {};
  const ticks = Math.round((ART.currentTime || 0) * 1e7);
  fetch("/api/emby/progress", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id:PLAYER.id, msid:PLAYER.msid, session:PLAYER.session, ticks, stopped: !!stopped, paused: !!(v && v.paused) }) }).catch(() => {});
}
export async function openPlayer(id, detailUrl){
  const m = $("pmodal"); if (!m) return;
  $("ptitle").textContent = "加载中…"; $("pfoot").textContent = "";
  $("pdetail").style.display = "none";
  destroyArt();
  m.classList.add("show");
  try {
    const d = await api("/api/emby/play?id=" + encodeURIComponent(id));
    PLAYER = d;
    $("ptitle").textContent = `${d.name || id}${d.lib ? " · " + d.lib : ""}`;
    if (detailUrl){ $("pdetail").href = detailUrl; $("pdetail").style.display = ""; }
    $("pfoot").textContent = [d.container, d.codec && d.acodec ? d.codec + "/" + d.acodec : d.codec, d.width ? d.width + "×" + d.height : ""].filter(Boolean).join(" · ");
    if (typeof Artplayer === "undefined"){ $("pfoot").textContent += " · 播放器脚本未加载"; return; }
    try { Artplayer.FULLSCREEN_WEB_IN_BODY = false; Artplayer.REMOVE_SRC_WHEN_DESTROY = true; Artplayer.RECONNECT_TIME_MAX = 0; } catch(_){}
    ART = new Artplayer({
      container: $("pvideo"),
      url: d.src,
      autoplay: true,
      volume: 0.8,
      pip: true,
      fullscreen: true,
      fullscreenWeb: true,
      setting: true,
      playbackRate: true,
      aspectRatio: true,
      hotkey: true,
      fastForward: true,
      autoMini: false,
      backdrop: false,
      airplay: false,
      theme: "#4c8dff",
      lang: "zh-cn",
      moreVideoAttr: { preload: "auto", playsinline: true },
      customType: {
        mp4: function(video, url){ video.src = url; },
      },
    });
    ART.on("ready", () => {
      const pos = d.position_ticks / 1e7;
      if (pos > 1 && (!ART.duration || pos < ART.duration - 5)){
        try { ART.currentTime = pos; } catch(_){}
      }
    });
    ART.on("error", () => {
      $("pfoot").textContent = "浏览器无法直接播放（编码 " + (d.codec || "未知") + "），请点右上角「Emby 详情」用 Emby 网页或客户端播放";
    });
    ART.on("video:timeupdate", () => {
      if (!PLAYER) return;
      const now = Date.now(); if (now - PROG_T < 10000) return; PROG_T = now;
      sendProgress(false);
    });
    ART.on("video:ended", () => sendProgress(true));
  } catch(e){ $("ptitle").textContent = "打开失败"; $("pfoot").textContent = e.message; }
}
/* ================= MMA 媒体库内嵌详情 + 播放 ================= */
let ADETAIL = null, AD_ART = null, AD_PLAY = null, AD_VER = null;
let AD_DETAIL_SEQ = 0, AD_PLAY_SEQ = 0;
function adBase(f){ return String(f || "").split("/").pop(); }
function adFmtSize(n){
  n = Number(n) || 0;
  if (n < 1024) return n + " B";
  if (n < 1048576) return (n / 1024).toFixed(1) + " KB";
  if (n < 1073741824) return (n / 1048576).toFixed(1) + " MB";
  return (n / 1073741824).toFixed(2) + " GB";
}
function destroyAdArt(){
  exitAdminFs(AD_ART);
  const v = AD_ART && AD_ART.video;
  if (v){ try { v.pause(); v.autoplay = false; } catch(_){} }
  if (AD_ART){ try { AD_ART.destroy(); } catch(_){} AD_ART = null; }
  stopMediaEl(v);
  const c = $("adPlayer"); if (c) c.innerHTML = "";
}
function adVersions(){
  if (AD_PLAY && Array.isArray(AD_PLAY.versions) && AD_PLAY.versions.length) return AD_PLAY.versions;
  return (ADETAIL && ADETAIL.versions) || [];
}
function adCurIdx(){
  const vs = adVersions(); if (!vs.length) return -1;
  const p = AD_PLAY || {};
  if (AD_VER){
    const vi = vs.findIndex(v => adBase(v.file) === adBase(AD_VER.file));
    if (vi >= 0) return vi;
  }
  let i = vs.findIndex(v => v.current && (!p.id || String(v.id) === String(p.id)));
  if (i < 0) i = vs.findIndex(v => adBase(v.file) === adBase(p.file));
  return i >= 0 ? i : 0;
}
function adPosterSet(src){
  const img = $("adPoster"); if (!img) return;
  const fallback = (ADETAIL && ADETAIL.poster) || "";
  img.onerror = () => {
    if (fallback && img.getAttribute("src") !== fallback) {
      img.onerror = () => { img.removeAttribute("src"); img.alt = "无海报"; };
      img.src = fallback;
      return;
    }
    img.removeAttribute("src"); img.alt = "无海报";
  };
  if (src) { img.alt = "海报"; img.src = src; }
  else { img.removeAttribute("src"); img.alt = "无海报"; }
}
function adUpdateVersionPanel(v){
  const d = ADETAIL; if (!d) return;
  const vs = adVersions();
  const cur = v || (vs.length ? vs[Math.max(0, adCurIdx())] : null);
  const ep = !!(d.episode_mode || (AD_PLAY && AD_PLAY.episode_mode));
  const num = (cur && cur.num) || d.num || "";
  const tag = cur ? (cur.version_tag || cur.label || "默认") : "默认";
  adPosterSet((cur && cur.poster) || d.poster || "");
  const hasPoster = cur && cur.has_poster != null ? !!cur.has_poster : !!d.has_poster;
  const badges = [
    num ? "番号 · " + num : "番号未识别",
    "版本 · " + tag,
    d.lib,
    ep ? "剧集 · " + vs.length + " 集" : "影片",
    hasPoster ? "有海报" : "无海报",
    d.has_overview ? "有简介" : "无简介",
  ];
  if (cur && cur.poster_scope === "version") badges.push("版本海报");
  $("adBadges").innerHTML = badges.filter(Boolean).map(x => `<span class="tag">${esc(x)}</span>`).join("");
  const meta = [];
  if (num) meta.push(["番号", num]);
  if (tag) meta.push(["版本", tag]);
  if (d.year) meta.push(["年份", d.year]);
  if (d.studio) meta.push(["片商", d.studio]);
  if (d.runtime) meta.push(["时长", d.runtime + " 分钟"]);
  const sz = cur && cur.size ? cur.size : d.size;
  if (sz) meta.push(["大小", adFmtSize(sz)]);
  const w = cur && cur.width ? cur.width : d.width;
  const h = cur && cur.height ? cur.height : d.height;
  if (w && h) meta.push(["分辨率", w + "×" + h]);
  if (d.actors && d.actors.length) meta.push(["演员", d.actors.join(" / ")]);
  $("adMeta").innerHTML = meta.map(([k, val]) => `<div><b>${esc(k)}：</b>${esc(String(val))}</div>`).join("");
  if (cur && (cur.path || cur.file)){
    const full = cur.path || ((cur.folder || d.folder || "") + "/" + cur.file);
    $("adPath").innerHTML = `<span class="pl">文件：</span><span>${esc(full)}</span>`;
  } else {
    $("adPath").innerHTML = `<span class="pl">目录：</span><span>${esc(d.folder || d.path || "")}</span>`;
  }
}
function adUpdateHeader(){
  const d = ADETAIL; if (!d) return;
  const vs = adVersions(), idx = adCurIdx(), v = idx >= 0 ? vs[idx] : null;
  const ep = !!(d.episode_mode || (AD_PLAY && AD_PLAY.episode_mode));
  const label = v ? (v.label || "") : "";
  $("adTitle").textContent = (d.name || d.id || "") + (ep && label ? " · " + label : "");
  const now = $("adNow");
  if (ep && vs.length){
    now.style.display = ""; now.textContent = (label || "剧集") + " / 共" + vs.length + "集";
  } else if (vs.length > 1){
    now.style.display = ""; now.textContent = "版本 " + (idx + 1) + "/" + vs.length;
  } else { now.style.display = "none"; now.textContent = ""; }
  const head = $("adVersHead"); if (head) head.textContent = ep ? "剧集 · " + vs.length + " 集" : "版本 · " + vs.length + " 个";
  const box = $("adVers");
  if (box){
    box.innerHTML = vs.map((x, i) => {
      const small = ep ? [x.episode_code, x.version_tag && x.version_tag !== "默认" ? x.version_tag : ""].filter(Boolean).join(" · ") : [x.num, x.version_tag || x.kind].filter(Boolean).join(" · ");
      return `<button class="adver ${i === idx ? "on" : ""}" data-i="${i}"><span>${esc(x.label || (ep ? "第" + (i + 1) + "集" : "版本"))}</span><small>${esc(small || adBase(x.file))}</small></button>`;
    }).join("");
    box.querySelectorAll(".adver").forEach(b => b.onclick = () => { const nv = vs[+b.dataset.i]; if (nv) adPlayVersion(nv); });
  }
  adUpdateVersionPanel(v);
  adRenderMdc();
}
function adOnEnded(){
  const p = AD_PLAY; if (!p) return;
  const ep = p.episode_mode || (ADETAIL && ADETAIL.episode_mode);
  if (!ep) return;
  const vs = p.versions || [];
  if (vs.length < 2) return;
  let i = vs.findIndex(v => v.current || adBase(v.file) === adBase(p.file));
  if (i < 0) i = 0;
  if (i + 1 < vs.length){
    const nv = vs[i + 1];
    toast("自动播放下一集：" + (nv.label || ""));
    adPlayVersion(nv);
  } else {
    toast("已是最后一集");
  }
}
function adMount(p){
  destroyAdArt();
  const box = $("adPlayer"); if (!box) return;
  if (typeof Artplayer === "undefined"){
    box.innerHTML = `<video controls autoplay playsinline src="${esc(p.src)}" style="width:100%;height:100%;background:#000"></video>`;
    const v = box.querySelector("video");
    if (v) v.addEventListener("ended", adOnEnded);
    return;
  }
  try { Artplayer.FULLSCREEN_WEB_IN_BODY = false; Artplayer.REMOVE_SRC_WHEN_DESTROY = true; Artplayer.RECONNECT_TIME_MAX = 0; } catch(_){}
  AD_ART = new Artplayer({
    container: box,
    url: p.src,
    autoplay: true,
    volume: 0.7,
    pip: true,
    fullscreen: true,
    fullscreenWeb: true,
    setting: true,
    playbackRate: true,
    aspectRatio: true,
    hotkey: true,
    fastForward: true,
    autoMini: false,
    backdrop: false,
    airplay: false,
    theme: "#4c8dff",
    lang: "zh-cn",
    moreVideoAttr: { preload: "auto", playsinline: true },
    customType: { mp4: function(video, url){ video.src = url; } },
  });
  AD_ART.on("ready", () => {
    const pos = (p.position_ticks || 0) / 1e7;
    if (pos > 1 && (!AD_ART.duration || pos < AD_ART.duration - 5)){
      try { AD_ART.currentTime = pos; } catch(_){}
    }
  });
  AD_ART.on("error", () => {
    $("adFoot").textContent = "浏览器无法直接播放（编码 " + (p.codec || "未知") + "）";
  });
  AD_ART.on("video:ended", adOnEnded);
}
async function adPlayVersion(v){
  const d = ADETAIL; if (!d) return;
  if (!v){
    const vs = d.versions || [];
    v = vs[adCurIdx() >= 0 ? adCurIdx() : 0];
  }
  if (!v) return;
  const seq = ++AD_PLAY_SEQ;
  AD_VER = v;
  adUpdateHeader();
  $("adFoot").textContent = "加载中…";
  try {
    const baseId = d.id;
    const useBase = String(v.id) === String(baseId);
    const id = useBase ? baseId : v.id;
    const vf = (useBase && !v.current) ? v.file : "";
    const p = await api("/api/emby/play?id=" + encodeURIComponent(id) + (vf ? "&ver=" + encodeURIComponent(vf) : ""));
    if (seq !== AD_PLAY_SEQ || !ADETAIL || ADETAIL.id !== d.id) return;
    AD_PLAY = p;
    adUpdateHeader();
    $("adFoot").textContent = ([p.container, p.codec && p.acodec ? p.codec + "/" + p.acodec : p.codec, p.width ? p.width + "×" + p.height : ""].filter(Boolean).join(" · ") || "后台预览") + " · 后台预览不写入播放记录";
    adMount(p);
  } catch(e){ if (seq === AD_PLAY_SEQ) $("adFoot").textContent = "播放失败：" + e.message; }
}
let AD_MDC_TIMER = null;
let AD_MDC_JOB = null;
function adMdcLabel(st){
  st = Number(st);
  if (st === 2) return "已刮削";
  if (st === 0 || st === 1 || st === 3 || st === 4) return "进行中";
  if (st === -1 || st === -2) return "失败";
  return deps.getMdcSt()[st] || ("状态 " + st);
}
export function adMdcClass(st){
  st = Number(st);
  if (st === 2) return "vt mdc-ok";
  if (st === -1 || st === -2) return "vt mdc-bad";
  if (st === 0 || st === 1 || st === 3 || st === 4) return "vt mdc-run";
  return "vt mdc-none";
}
function adRenderTmdb(){
  const d = ADETAIL, box = $("adTmdb"); if (!box) return;
  if (!d || d.mdc_lib !== false){ box.style.display = "none"; return; }
  box.style.display = "flex";
  const stEl = $("adTmdbState"), metaEl = $("adTmdbMeta"), errEl = $("adTmdbErr"), btn = $("adTmdbBtn"), epBtn = $("adTmdbEpBtn");
  const missing = [];
  if (!d.has_overview) missing.push("简介");
  if (!d.has_poster) missing.push("海报");
  if (!d.backdrop) missing.push("背景图");
  if (d.tmdb_scraped){
    stEl.className = "vt mdc-ok"; stEl.textContent = "已刮削" + (d.tmdb_id ? " #" + d.tmdb_id : "");
  } else if (missing.length){
    stEl.className = "vt mdc-none"; stEl.textContent = "缺 " + missing.join(" / ");
  } else {
    stEl.className = "vt mdc-ok"; stEl.textContent = "元数据完整";
  }
  metaEl.textContent = "只补缺失字段，不覆盖现有内容，不写媒体目录";
  errEl.textContent = "";
  if (btn){ btn.disabled = false; btn.textContent = d.tmdb_scraped ? "重新获取并补缺" : "补全缺失元数据"; }
  if (epBtn){ epBtn.style.display = d.episode_mode ? "" : "none"; epBtn.disabled = false; epBtn.textContent = "补分集简介"; }
}
function adRenderMdc(){
  const d = ADETAIL, box = $("adMdc"); if (!box) return;
  adRenderTmdb();
  if (!deps.getCap().mdc || !d || d.mdc_lib !== true){ box.style.display = "none"; return; }
  box.style.display = "flex";
  const stEl = $("adMdcState"), metaEl = $("adMdcMeta"), errEl = $("adMdcErr");
  const addBtn = $("adMdcAdd"), openBtn = $("adMdcOpen"), restartBtn = $("adMdcRestart");
  const hideAll = () => { [addBtn, openBtn, restartBtn].forEach(b => { if (b) b.style.display = "none"; }); };
  const state = d.mdc_lib === false ? "non_mdc" : (d.mdc_state || (d.mdc_id ? "linked" : "unlinked"));
  if (AD_MDC_JOB && AD_MDC_JOB.itemId === d.id){
    stEl.className = "vt mdc-run"; stEl.textContent = "MDC 进行中";
    const meta = ["刮削任务 #" + (AD_MDC_JOB.jobId || "…")];
    if (AD_MDC_JOB.total) meta.push("完成 " + (AD_MDC_JOB.finish || 0) + "/" + AD_MDC_JOB.total);
    meta.push("原地整理，不移动源文件");
    metaEl.textContent = meta.join(" · "); errEl.textContent = AD_MDC_JOB.error_message || "";
    hideAll(); return;
  }
  if (state === "non_mdc"){
    stEl.className = "vt mdc-none"; stEl.textContent = "非 MDC 库";
    metaEl.textContent = ""; errEl.textContent = "";
    hideAll(); return;
  }
  if (state !== "linked" || !d.mdc_id){
    stEl.className = "vt mdc-none"; stEl.textContent = "未关联 MDC";
    metaEl.textContent = "可原地加入 MDC 刮削，不移动文件"; errEl.textContent = "";
    hideAll();
    if (addBtn){ addBtn.style.display = ""; addBtn.disabled = false; addBtn.textContent = "加入 MDCNG 刮削"; }
    return;
  }
  const st = d.mdc_status == null ? null : Number(d.mdc_status);
  stEl.className = adMdcClass(st); stEl.textContent = "MDC " + adMdcLabel(st);
  const meta = ["任务 #" + d.mdc_id];
  if (d.mdc_number) meta.push("番号 " + d.mdc_number);
  if (st != null) meta.push("状态 " + (deps.getMdcSt()[st] || st));
  if (d.mdc_stage != null) meta.push("阶段 " + d.mdc_stage);
  metaEl.textContent = meta.join(" · ");
  errEl.textContent = d.mdc_error ? ("错误：" + d.mdc_error) : "";
  hideAll();
  if (openBtn) openBtn.style.display = "";
  if (restartBtn){
    restartBtn.style.display = "";
    const busy = st === 0 || st === 1 || st === 3 || st === 4;
    restartBtn.disabled = !!busy;
    restartBtn.textContent = busy ? "处理中…" : (st === -1 || st === -2 ? "重试刮削" : "重新刮削");
  }
}
function adStopMdcPoll(){
  if (AD_MDC_TIMER){ clearInterval(AD_MDC_TIMER); AD_MDC_TIMER = null; }
}
function adStartMdcPoll(){
  adStopMdcPoll();
  const d = ADETAIL;
  if (!d || !d.mdc_lib || d.mdc_state !== "linked" || !d.mdc_id) return;
  let st = d.mdc_status == null ? null : Number(d.mdc_status);
  if (!(st === 0 || st === 1 || st === 3 || st === 4)) return;
  const id = d.id, tid = d.mdc_id;
  let prev = st;
  const tick = async () => {
    if (!ADETAIL || ADETAIL.id !== id || !$("admodal") || !$("admodal").classList.contains("show")){ adStopMdcPoll(); return; }
    try {
      const t = await api("/api/mdc/task?id=" + encodeURIComponent(tid));
      if (!ADETAIL || ADETAIL.id !== id) return;
      ADETAIL.mdc_status = t.status;
      ADETAIL.mdc_stage = t.stage;
      ADETAIL.mdc_error = t.error_message || "";
      if (t.number) ADETAIL.mdc_number = t.number;
      ADETAIL.mdc_state = "linked";
      adRenderMdc();
      const ns = Number(t.status);
      if (ns === 2 && prev !== 2){ adStopMdcPoll(); await adAfterMdcDone(id); return; }
      if (ns === -1 || ns === -2 || ns === 5){ adStopMdcPoll(); return; }
      prev = ns;
    } catch(e){ /* 轮询失败等下一次 */ }
  };
  AD_MDC_TIMER = setInterval(tick, 2000);
}
async function adAfterMdcDone(id){
  try {
    await api("/api/catalog/rescan?item=" + encodeURIComponent(id), { method: "POST" });
    ELIB_CACHE.clear();
    loadEmby();
    const d = await api("/api/emby/detail?id=" + encodeURIComponent(id));
    if (!ADETAIL || ADETAIL.id !== id) return;
    ADETAIL = d;
    if (AD_PLAY){
      AD_PLAY.versions = d.versions || AD_PLAY.versions;
      AD_PLAY.poster = d.poster;
    }
    $("adPlot").textContent = d.plot || "（无简介）";
    adUpdateHeader();
    adRenderMdc();
    toast("MDCNG 刮削完成，已刷新当前条目");
  } catch(e){ toast("MDC 完成但刷新失败：" + e.message, true); }
}
function adStartJobPoll(jobId, id){
  adStopMdcPoll();
  if (!jobId){
    // 极端情况下没拿到 job_id：轮询当前条目，等 MDC 任务出现后刷新
    const tick = async () => {
      if (!ADETAIL || ADETAIL.id !== id || !$("admodal") || !$("admodal").classList.contains("show")){ adStopMdcPoll(); AD_MDC_JOB = null; return; }
      try {
        const d = await api("/api/emby/detail?id=" + encodeURIComponent(id));
        if (!ADETAIL || ADETAIL.id !== id) return;
        if (d.mdc_state === "linked" && d.mdc_id){
          adStopMdcPoll(); AD_MDC_JOB = null;
          await adAfterMdcDone(id);
        }
      } catch(e){}
    };
    AD_MDC_TIMER = setInterval(tick, 2000);
    return;
  }
  const tick = async () => {
    if (!ADETAIL || ADETAIL.id !== id || !$("admodal") || !$("admodal").classList.contains("show")){ adStopMdcPoll(); AD_MDC_JOB = null; return; }
    try {
      const j = await api("/api/mdc/job?id=" + encodeURIComponent(jobId));
      if (!ADETAIL || ADETAIL.id !== id) return;
      if (AD_MDC_JOB && AD_MDC_JOB.jobId === jobId){
        AD_MDC_JOB.status = Number(j.status || 0);
        AD_MDC_JOB.finish = Number(j.finish_count || 0);
        AD_MDC_JOB.total = Number(j.total_count || 0);
        AD_MDC_JOB.error = Number(j.error_count || 0);
        AD_MDC_JOB.error_message = j.error_message || "";
        adRenderMdc();
      }
      const st = Number(j.status);
      if (st === 2){
        adStopMdcPoll();
        const failed = Number(j.error_count || 0) > 0 || !!j.error_message;
        const skipped = Number(j.skip_count || 0) > 0 && Number(j.finish_count || 0) === 0;
        AD_MDC_JOB = null;
        await adAfterMdcDone(id);
        if (failed) toast("MDCNG 刮削有失败项，请查看任务", true);
        else if (skipped) toast("MDCNG 已跳过（可能已有 NFO）");
      } else if (st < 0){
        adStopMdcPoll();
        if (ADETAIL && ADETAIL.id === id){
          ADETAIL.mdc_error = j.error_message || "MDC 刮削失败";
        }
        AD_MDC_JOB = null;
        if (ADETAIL && ADETAIL.id === id) adRenderMdc();
        toast("MDCNG 刮削失败：" + (j.error_message || ("状态 " + st)), true);
      }
    } catch(e){ /* 轮询失败等下一次 */ }
  };
  AD_MDC_TIMER = setInterval(tick, 2000);
  tick();
}
async function adTmdbScrape(){
  const d = ADETAIL; if (!d || d.mdc_lib !== false) return;
  const btn = $("adTmdbBtn"); if (btn){ btn.disabled = true; btn.textContent = "刮削中…"; }
  try {
    const r = await api("/api/item/scrape", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id: d.id }) });
    const labels = { overview:"简介", year:"年份", premiere_date:"首播日期", studio:"出品", runtime:"时长", original:"原名", genres:"类型", actors:"演员", poster:"海报", backdrop:"背景图" };
    const filled = (r.filled || []).map(k => labels[k] || k).join("、") || "无新增字段";
    toast(`TMDB 已匹配 ${r.matched && r.matched.title ? r.matched.title : ""}，补全：${filled}`);
    await openAdminDetail(d.id);
  } catch(e){
    toast("TMDB 刮削失败：" + e.message, true);
    if (btn){ btn.disabled = false; btn.textContent = "补全缺失元数据"; }
  }
}
async function adTmdbEpScrape(){
  const d = ADETAIL; if (!d || d.mdc_lib !== false) return;
  const btn = $("adTmdbEpBtn"); if (btn){ btn.disabled = true; btn.textContent = "补全中…"; }
  try {
    const r = await api("/api/item/scrape/episodes", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id: d.id }) });
    toast(`TMDB 分集已补全 ${r.filled || 0} 集（剧照 ${r.stills || 0}，已有 ${r.existing || 0}，无匹配 ${r.missing || 0}）`);
    await openAdminDetail(d.id);
  } catch(e){
    toast("TMDB 分集刮削失败：" + e.message, true);
    if (btn){ btn.disabled = false; btn.textContent = "补分集简介"; }
  }
}
async function adMdcAdd(){
  const d = ADETAIL; if (!d || d.mdc_lib === false) return;
  const btn = $("adMdcAdd"); if (btn){ btn.disabled = true; btn.textContent = "提交中…"; }
  try {
    const r = await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id: d.id, action: "mdc_add" }) });
    AD_MDC_JOB = { jobId: r.job_id || 0, itemId: d.id, status: 0, finish: 0, total: 0, error: 0, error_message: "" };
    adRenderMdc();
    toast(r.job_id ? `已加入 MDCNG 刮削 #${r.job_id}` : "已提交 MDCNG 刮削");
    adStartJobPoll(r.job_id || 0, d.id);
  } catch(e){
    toast("加入 MDCNG 失败：" + e.message, true);
    if (btn){ btn.disabled = false; btn.textContent = "加入 MDCNG 刮削"; }
  }
}
async function adMdcRestart(){
  const d = ADETAIL; if (!d || !d.mdc_id) return;
  const btn = $("adMdcRestart"); const old = btn.textContent;
  if (btn){ btn.disabled = true; btn.textContent = "提交中…"; }
  try {
    const r = await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id: d.id, action: "mdc_restart" }) });
    d.mdc_state = "linked"; d.mdc_status = 1; if (r.mdc_id) d.mdc_id = r.mdc_id;
    adRenderMdc(); adStartMdcPoll();
    toast(`已提交 MDC 重刮 #${d.mdc_id}`);
  } catch(e){
    toast("重刮失败：" + e.message, true);
    if (btn){ btn.disabled = false; btn.textContent = old; }
  }
}
export async function openAdminDetail(id){
  const m = $("admodal"); if (!m) return;
  const seq = ++AD_DETAIL_SEQ;
  AD_PLAY_SEQ++;
  m.classList.add("show");
  ADETAIL = null; AD_PLAY = null; AD_VER = null; AD_MDC_JOB = null; destroyAdArt(); adStopMdcPoll();
  $("adTitle").textContent = "加载中…"; $("adNow").style.display = "none"; $("adNow").textContent = "";
  $("adBadges").innerHTML = ""; $("adMeta").innerHTML = ""; $("adPlot").textContent = "";
  $("adVersHead").textContent = ""; $("adVers").innerHTML = ""; $("adPath").textContent = "";
  if ($("adMdc")) $("adMdc").style.display = "none";
  if ($("adTmdb")) $("adTmdb").style.display = "none";
  $("adFoot").textContent = "加载中…";
  $("adPoster").removeAttribute("src");
  try {
    const d = await api("/api/emby/detail?id=" + encodeURIComponent(id));
    if (seq !== AD_DETAIL_SEQ || !m.classList.contains("show")) return;
    ADETAIL = d;
    const vs = d.versions || [];
    $("adPlot").textContent = d.plot || "（无简介）";
    adUpdateHeader();
    adStartMdcPoll();
    const cur = vs.findIndex(v => v.current);
    const first = vs[cur >= 0 ? cur : 0];
    if (first) adPlayVersion(first);
    else $("adFoot").textContent = "没有可播放的文件";
  } catch(e){
    if (seq !== AD_DETAIL_SEQ) return;
    $("adTitle").textContent = "加载失败";
    $("adFoot").textContent = e.message;
  }
}
export function closeAdminDetail(){
  const m = $("admodal"); if (!m || !m.classList.contains("show")) return;
  AD_DETAIL_SEQ++; AD_PLAY_SEQ++;
  AD_MDC_JOB = null; destroyAdArt(); adStopMdcPoll();
  m.classList.remove("show");
  ADETAIL = null; AD_PLAY = null; AD_VER = null;
}
export function closePlayer(){
  const m = $("pmodal"); if (!m || !m.classList.contains("show")) return;
  if (PLAYER) sendProgress(true);
  destroyArt();
  m.classList.remove("show"); PLAYER = null;
}
export function bindPlayer(){
  const m = $("pmodal");
  if (m) m.addEventListener("click", e => { if (e.target === m) closePlayer(); });
  if ($("pclose")) $("pclose").onclick = closePlayer;
  const adm = $("admodal");
  if (adm) adm.addEventListener("click", e => { if (e.target === adm) closeAdminDetail(); });
  if ($("adClose")) $("adClose").onclick = closeAdminDetail;
  if ($("adMdcOpen")) $("adMdcOpen").onclick = () => { if (ADETAIL && ADETAIL.mdc_id) deps.openMdcDetail(ADETAIL.mdc_id); };
  if ($("adMdcRestart")) $("adMdcRestart").onclick = adMdcRestart;
  if ($("adMdcAdd")) $("adMdcAdd").onclick = adMdcAdd;
  if ($("adTmdbBtn")) $("adTmdbBtn").onclick = adTmdbScrape;
  if ($("adTmdbEpBtn")) $("adTmdbEpBtn").onclick = adTmdbEpScrape;
  document.addEventListener("keydown", e => {
    if (e.key !== "Escape") return;
    const adm = $("admodal"), pm = $("pmodal");
    const activeArt = (adm && adm.classList.contains("show")) ? AD_ART : ART;
    // 全屏/网页全屏时 Esc 只退出全屏回到小窗口，不关闭弹层
    if (document.fullscreenElement){
      e.preventDefault();
      try { document.exitFullscreen().catch(()=>{}); } catch(_){}
      return;
    }
    if (activeArt && activeArt.fullscreenWeb){
      e.preventDefault();
      try { activeArt.fullscreenWeb = false; } catch(_){}
      return;
    }
    closePlayer(); deps.closeMdcDetail(); closeAdminDetail();
  }, true);
}
