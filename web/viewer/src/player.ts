// @ts-nocheck
import { $, esc, fmtBytes, api, toast } from "../../shared/src/index";

export interface PlayerDeps {}

let deps: PlayerDeps = {};

export function initPlayer(d: PlayerDeps): void {
  deps = d || {};
}

let CUR = null, PLAYER = null, PROG_T = 0, RATE = 1, SUB_IDX = 0;
let LAST_POS = 0;
let PL = { items: [], idx: 0, sid: "" };
const ENG_KEY = "mma_engine";
let ENG = localStorage.getItem(ENG_KEY) || "artplayer";
const ENGS = [["artplayer", "ArtPlayer"], ["dplayer", "DPlayer"], ["native", "原生 video"]];
function destroyPlayer(){
  const old = CUR; CUR = null;
  // ArtPlayer 的网页全屏会把播放器节点移动到 body；销毁前必须先退回容器，否则会留下盖住页面的孤儿节点
  if (old && old.art && old.art.fullscreenWeb){ try { old.art.fullscreenWeb = false; } catch(_){} }
  if (old){ try { old.destroy(); } catch(_){} }
  document.querySelectorAll("body > .art-video-player").forEach(e => { try { e.remove(); } catch(_){} });
  const box = $("pvideo"); if (box){ box.innerHTML = ""; box.className = ""; }
}
function curVideo(){ return CUR && CUR.video ? CUR.video : null; }
function absTime(){
  if (!CUR) return 0;
  const v = curVideo();
  const raw = (typeof CUR.time === "function") ? CUR.time() : (v ? v.currentTime : 0);
  const n = Number(raw);
  return (isFinite(n) ? n : 0) + ((PLAYER && PLAYER._t0) || 0);
}
function fmtClock(sec){
  sec = Math.max(0, Math.floor(Number(sec) || 0));
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), ss = sec % 60;
  return (h > 0 ? String(h).padStart(2, "0") + ":" : "") + String(m).padStart(2, "0") + ":" + String(ss).padStart(2, "0");
}
function sendProgress(stopped){
  if (!PLAYER || !CUR) return;
  if (PLAYER.kind === "folder") return;
  const v = curVideo() || {};
  const ticks = Math.round(absTime() * 1e7);
  let durTicks = 0;
  const pd = Number(PLAYER.duration_ticks);
  if (isFinite(pd) && pd > 0){
    durTicks = Math.round(pd);
  } else {
    const dur = Number(v.duration);
    durTicks = (isFinite(dur) && dur > 0) ? Math.round(dur * 1e7) : 0;
  }
  return fetch("/api/emby/progress", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id:PLAYER.id, ver:PLAYER.ver || "", msid:PLAYER.msid, session:PLAYER.session, ticks, duration_ticks: durTicks, stopped: !!stopped, paused: !!(v && v.paused) }) }).catch(() => {});
}
function transcodeURL(meta, start){
  const st = Math.max(0, start || 0).toFixed(3);
  if (meta && meta.kind === "folder"){
    return `/api/transcode?lib=${encodeURIComponent(meta.lib)}&rel=${encodeURIComponent(meta.rel)}&ver=${encodeURIComponent(meta.file || "")}&start=${st}`;
  }
  const id = (meta && (meta.baseId || meta.id)) || "";
  const ver = (meta && meta.ver) || "";
  return `/api/transcode?id=${encodeURIComponent(id)}&ver=${encodeURIComponent(ver)}&start=${st}`;
}
function mountEngine(eng, src, pos, meta){
  const box = $("pvideo");
  // 切换/恢复前退出全屏，避免旧播放器被销毁后浏览器停留在 fullscreen 状态
  if (document.fullscreenElement){ try { document.exitFullscreen().catch(()=>{}); } catch(_){} }
  const pm = $("pmodal"); if (pm) pm.classList.remove("landscape-fs");
  destroyPlayer();
  const transcoded = !!(meta && meta.__transcoding);
  const absPos = Number(pos) || 0;
  const enginePos = transcoded ? 0 : absPos;
  if (PLAYER) PLAYER._t0 = transcoded ? absPos : 0;
  LAST_POS = absPos;
  const subs = (meta && meta.subtitles) || [];
  const sub = (SUB_IDX >= 0 && subs[SUB_IDX]) ? subs[SUB_IDX] : null;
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
    CUR = { kind: "artplayer", video: art.video, art,
      time: () => art.currentTime, seek: (t) => { try { art.currentTime = t; } catch(_){} },
      rate: (r) => { try { art.playbackRate = r; } catch(_){} }, destroy: () => art.destroy() };
    art.on("ready", () => { try { if (CUR) CUR.rate(RATE); } catch(_){} });
  } else if (eng === "dplayer" && typeof DPlayer !== "undefined"){
    const dpOpts = { container: box, autoplay: true, theme: "#4c8dff", video: { url: src, pic: "" }, danmaku: false };
    if (sub) dpOpts.subtitle = { url: sub.url, type: "webvtt" };
    const dp = new DPlayer(dpOpts);
    CUR = { kind: "dplayer", video: dp.video, dp,
      time: () => dp.video.currentTime, seek: (t) => { try { dp.seek(t); } catch(_){} },
      rate: (r) => { try { dp.video.playbackRate = r; } catch(_){} }, destroy: () => dp.destroy() };
    if (sub && dp.subtitle && typeof dp.subtitle.show === "function"){ try { dp.subtitle.show(); } catch(_){} }
    try { CUR.rate(RATE); } catch(_){}
  } else {
    box.innerHTML = '<video id="pnative" controls autoplay playsinline preload="auto" style="display:block;width:100%;height:min(68vh,calc(92vw*0.5625));background:#000"></video>';
    const v = $("pnative"); v.src = src;
    if (sub){ const tr = document.createElement("track"); tr.kind = "subtitles"; tr.src = sub.url; tr.srclang = sub.lang || "zh"; tr.label = sub.label || "外挂字幕"; tr.default = true; v.appendChild(tr); }
    CUR = { kind: "native", video: v,
      time: () => v.currentTime, seek: (t) => { try { v.currentTime = t; } catch(_){} },
      rate: (r) => { try { v.playbackRate = r; } catch(_){} },
      destroy: () => { try { v.pause(); v.removeAttribute("src"); v.load(); } catch(_){} } };
    if (sub && v.textTracks && v.textTracks[0]){ try { v.textTracks[0].mode = "showing"; } catch(_){} }
    v.addEventListener("loadedmetadata", () => { if (sub && v.textTracks && v.textTracks[0]){ try { v.textTracks[0].mode = "showing"; } catch(_){} } });
  }
  const v = curVideo();
  if (!v) return;
  // 只恢复一次：防止媒体重新加载/元数据再次触发时把进度拉回初始位置
  let resumed = false;
  const tryResume = () => {
    if (resumed || !CUR || CUR.video !== v) return;
    const d = Number(v.duration);
    if (!isFinite(d) || d <= 0) return;
    resumed = true;
    if (enginePos > 1 && enginePos < d - 5){ try { CUR.seek(enginePos); } catch(_){} }
    try { CUR.rate(RATE); } catch(_){}
  };
  v.addEventListener("loadedmetadata", tryResume);
  v.addEventListener("canplay", tryResume);
  if (v.readyState >= 1) tryResume();
  v.addEventListener("timeupdate", () => {
    if (!CUR || CUR.video !== v || !PLAYER) return;
    const a = absTime();
    if (isFinite(a) && a > 0){
      LAST_POS = a;
      if (PLAYER.__recover && a > (Number(PLAYER.__recoverFrom) || 0) + 10) PLAYER.__recover = 0;
    }
    const now = Date.now(); if (now - PROG_T < 10000) return; PROG_T = now;
    sendProgress(false);
  });
  v.addEventListener("ended", () => {
    if (!CUR || CUR.video !== v) return;
    sendProgress(true);
    if ($("pautonext") && $("pautonext").checked) playNext();
  });
  v.addEventListener("error", () => {
    if (!CUR || CUR.video !== v) return;
    const cur = absTime();
    const t = (isFinite(cur) && cur > 1) ? cur : LAST_POS;
    if (!transcoded && PLAYER){
      const tries = Number(PLAYER.__recover || 0);
      if (tries < 1){
        PLAYER.__recover = tries + 1;
        PLAYER.__recoverFrom = t;
        toast("播放中断，已从 " + fmtClock(t) + " 继续");
        mountEngine(ENG, PLAYER.src, t, PLAYER);
        return;
      }
      PLAYER.__recover = tries + 1;
      PLAYER.__recoverFrom = t;
      toast("当前浏览器不支持该编码，切换 ffmpeg 转码");
      const m2 = Object.assign({}, meta || {}, { __transcoding: true });
      mountEngine(ENG, transcodeURL(meta, t), t, m2);
      return;
    }
    $("pfoot").textContent = "播放出错（编码 " + ((meta && meta.codec) || "未知") + "），可切换播放器或点外部播放";
  });
  const foot = [meta && meta.container,
    meta && meta.codec && meta.acodec ? meta.codec + "/" + meta.acodec : (meta && meta.codec),
    meta && meta.width ? meta.width + "×" + meta.height : ""].filter(Boolean).join(" · ");
  $("pfoot").textContent = foot + (transcoded ? (foot ? " · " : "") + "ffmpeg 转码" : "");
}

function renderEngines(){
  const box = $("pengines"); if (!box) return;
  box.innerHTML = `<span style="font-size:11.5px;color:var(--dim2);align-self:center;margin-right:2px">播放器</span>` +
    ENGS.map(([k, n]) => `<button class="al-eng ${ENG === k ? "active" : ""}" data-eng="${k}">${n}</button>`).join("");
  box.querySelectorAll("[data-eng]").forEach(b => b.onclick = () => {
    ENG = b.dataset.eng; localStorage.setItem(ENG_KEY, ENG);
    renderEngines();
    if (PLAYER) mountEngine(ENG, PLAYER.src, absTime(), PLAYER);
  });
}
async function playNext(){
  // 剧集模式：优先切到当前作品的下一集（不依赖 PL 列表）
  if (PLAYER && PLAYER.episode_mode && Array.isArray(PLAYER.versions) && PLAYER.versions.length > 1){
    const bn = f => String(f || "").split("/").pop();
    let ci = PLAYER.versions.findIndex(v => v.current || bn(v.file) === bn(PLAYER.file));
    if (ci < 0) ci = 0;
    if (ci + 1 < PLAYER.versions.length){
      const nv = PLAYER.versions[ci + 1];
      toast("自动播放下一集：" + (nv.label || ""));
      switchVersion(nv);
      return;
    }
  }
  if (!PL.items || !PL.items.length) return;
  const nx = PL.idx + 1;
  if (nx < PL.items.length){ playItem(nx); return; }
  // 当前窗口到头了：向后取下一页窗口，再打开下一页的第一条
  const total = Number(PL.total || 0);
  if (total > 0 && Number(PL.pos || 0) + 1 < total){
    try {
      const cur = PL.items[PL.idx];
      const nextOffset = Number(PL.start || 0) + PL.items.length;
      const pl = await api("/api/emby/playlist?id=" + encodeURIComponent(cur.id) + "&offset=" + nextOffset);
      const first = (pl && pl.items && pl.items[0]) || null;
      if (first && first.id){ await openPlayer(first.id); return; }
    } catch(e){}
  }
  toast("已是最后一个");
}
async function playItem(i){
  const it = PL.items[i]; if (!it) return;
  PL.idx = i;
  if ($("pfile")) $("pfile").value = String(i);
  if (PL.folder || it.rel !== undefined) await startFolderItem(it.lib, it.rel);
  else await startItem(it.id);
}
let PENDING = null;
function renderSubs(){
  const sel = $("psub"); if (!sel) return;
  const subs = (PLAYER && PLAYER.subtitles) || [];
  if (!subs.length){ sel.style.display = "none"; sel.innerHTML = ""; return; }
  sel.style.display = "inline-block";
  sel.innerHTML = `<option value="-1" ${SUB_IDX < 0 ? "selected" : ""}>字幕：关闭</option>` + subs.map((s, i) => `<option value="${i}" ${i === SUB_IDX ? "selected" : ""}>字幕：${esc(s.label || s.file || "外挂字幕")}</option>`).join("");
  sel.onchange = () => { SUB_IDX = +sel.value; if (PLAYER) mountEngine(ENG, PLAYER.src, absTime(), PLAYER); };
}
function playerVersionInfo(){
  const vs = (PLAYER && PLAYER.versions) || [];
  if (!PLAYER || !vs.length) return null;
  const bn = f => String(f || "").split("/").pop();
  let idx = vs.findIndex(v => v.current && (PLAYER.kind === "folder" || String(v.id) === String(PLAYER.id)));
  if (idx < 0) idx = vs.findIndex(v => bn(v.file) === bn(PLAYER.file));
  if (idx < 0 && PLAYER.ver) idx = vs.findIndex(v => bn(v.file) === bn(PLAYER.ver));
  if (idx < 0) idx = 0;
  return { vs, idx, v: vs[idx] };
}
function playerEpisodeInfo(){
  if (!PLAYER || !PLAYER.episode_mode) return null;
  return playerVersionInfo();
}
function renderEpisodeBadge(){
  const b = $("pepbadge"); if (!b) return;
  const info = playerVersionInfo();
  if (!info){ b.style.display = "none"; b.innerHTML = ""; return; }
  const ep = !!PLAYER.episode_mode;
  const v = info.v || {};
  const num = v.num || "";
  const tag = v.version_tag || "";
  if (!ep && !num && (!tag || tag === "默认") && info.vs.length < 2){ b.style.display = "none"; b.innerHTML = ""; return; }
  b.style.display = "flex";
  if (ep){
    const label = v.label || ("第" + (info.idx + 1) + "集");
    const code = v.episode_code ? " · " + v.episode_code : "";
    const extra = [num, tag && tag !== "默认" ? tag : ""].filter(Boolean).join(" · ");
    b.innerHTML = `<span class="epmain">${esc(label)}</span><span class="epsub">${esc((extra ? extra + " · " : "") + "共 " + info.vs.length + " 集" + code)}</span>`;
  } else {
    const main = "版本 · " + (tag || "默认");
    const sub = [num, "共 " + info.vs.length + " 个版本"].filter(Boolean).join(" · ");
    b.innerHTML = `<span class="epmain">${esc(main)}</span><span class="epsub">${esc(sub)}</span>`;
  }
}
function updatePlayerTitle(){
  if (!PLAYER) return;
  const info = playerEpisodeInfo();
  const base = PLAYER.name || PLAYER.id || "";
  $("ptitle").textContent = info ? base + " · " + ((info.v && info.v.label) || ("第" + (info.idx + 1) + "集")) : base;
}
function renderVersions(){
  const sel = $("pver");
  updatePlayerTitle();
  renderEpisodeBadge();
  if (!sel) return;
  const vs = (PLAYER && PLAYER.versions) || [];
  if (!vs.length || (vs.length < 2 && !PLAYER.episode_mode)){ sel.style.display = "none"; sel.innerHTML = ""; return; }
  sel.style.display = "inline-block";
  const bn = f => String(f || "").split("/").pop();
  let curIdx = vs.findIndex(v => v.current && (PLAYER.kind === "folder" || String(v.id) === String(PLAYER.id)));
  if (curIdx < 0) curIdx = vs.findIndex(v => bn(v.file) === bn(PLAYER.file));
  if (curIdx < 0 && PLAYER.ver) curIdx = vs.findIndex(v => bn(v.file) === bn(PLAYER.ver));
  if (curIdx < 0) curIdx = 0;
  const vprefix = PLAYER.episode_mode ? "剧集" : "版本";
  sel.innerHTML = vs.map((v, i) => {
    const lab = (v.label && v.label !== "默认") ? v.label : (v.version_tag && v.version_tag !== "默认" ? v.version_tag : (v.label === "默认" ? "默认" : bn(v.file)));
    const extra = v.version_tag && v.version_tag !== "默认" && v.version_tag !== lab ? " · " + v.version_tag : "";
    return `<option value="${i}" ${i === curIdx ? "selected" : ""}>${vprefix}：${esc(lab + extra)}</option>`;
  }).join("");
  sel.onchange = () => { const v = vs[+sel.value]; if (v) switchVersion(v); };
}
async function switchVersion(v){
  if (!PLAYER) return;
  const t = absTime();
  const wasEpisode = !!PLAYER.episode_mode;
  const startAt = wasEpisode ? 0 : t;
  if (PLAYER.kind === "folder"){
    try {
      const d = await api(`/api/lib/play?lib=${encodeURIComponent(PLAYER.lib)}&rel=${encodeURIComponent(PLAYER.rel)}&ver=${encodeURIComponent(v.file || "")}`);
      PLAYER = d; PLAYER.baseId = d.id; PLAYER.ver = v.file || "";
      SUB_IDX = 0; renderVersions(); renderSubs();
      mountEngine(ENG, d.src, startAt > 1 ? startAt : d.position_ticks / 1e7, d);
      toast((d.episode_mode ? "已切换剧集：" : "已切换版本：") + v.label);
    } catch(e){ toast("切换版本失败：" + e.message, true); }
    return;
  }
  const baseId = PLAYER.baseId || PLAYER.id;
  const useBase = String(v.id) === String(baseId);
  const id = useBase ? baseId : v.id;
  const vf = (useBase && !v.current) ? v.file : "";
  try {
    const d = await api("/api/emby/play?id=" + encodeURIComponent(id) + (vf ? "&ver=" + encodeURIComponent(vf) : ""));
    PLAYER = d; PLAYER.baseId = baseId; PLAYER.ver = vf;
    SUB_IDX = 0; renderVersions(); renderSubs();
    mountEngine(ENG, d.src, startAt > 1 ? startAt : d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
    toast((d.episode_mode ? "已切换剧集：" : "已切换版本：") + v.label);
  } catch(e){ toast("切换版本失败：" + e.message, true); }
}
async function startItem(id, verFile){
  let vf = verFile || "";
  if (!vf && PENDING && PENDING.id === String(id)) vf = PENDING.file;
  if (PENDING && PENDING.id === String(id)) PENDING = null;
  $("ptitle").textContent = "加载中…";
  $("pfoot").textContent = "";
  SUB_IDX = 0;
  destroyPlayer();
  try {
    const d = await api("/api/emby/play?id=" + encodeURIComponent(id) + (vf ? "&ver=" + encodeURIComponent(vf) : ""));
    PLAYER = d; PLAYER.baseId = String(id); PLAYER.ver = vf;
    $("ptitle").textContent = d.name || id;
    const url = `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(id)}${PL.sid ? "&serverId=" + encodeURIComponent(PL.sid) : ""}`;
    $("pdetail").href = url; $("pdetail").style.display = "";
    renderVersions();
    renderSubs();
    mountEngine(ENG, d.src, d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
  } catch(e){ $("ptitle").textContent = "打开失败"; $("pfoot").textContent = e.message; }
}
export async function openPlayer(id, detailUrl, verFile){
  const m = $("pmodal"); if (!m) return;
  m.classList.add("show");
  PENDING = verFile ? { id: String(id), file: verFile } : null;
  $("ptitle").textContent = "加载中…"; $("pfoot").textContent = "";
  $("pdetail").style.display = "none";
  if ($("pver")){ $("pver").style.display = "none"; $("pver").innerHTML = ""; }
  if ($("psub")){ $("psub").style.display = "none"; $("psub").innerHTML = ""; }
  if ($("pepbadge")){ $("pepbadge").style.display = "none"; $("pepbadge").innerHTML = ""; }
  if ($("pfile")) $("pfile").innerHTML = "";
  PL = { items: [], idx: 0, sid: "", total: 0, pos: 0, start: 0 };
  renderEngines();
  try {
    const pl = await api("/api/emby/playlist?id=" + encodeURIComponent(id));
    PL = { items: pl.items || [], idx: pl.index || 0, sid: pl.sid || "", total: pl.total || 0, pos: pl.pos || 0, start: pl.start || 0 };
  } catch(e){ PL = { items: [{ id, name: "" }], idx: 0, sid: "", total: 1, pos: 0, start: 0 }; }
  if (!PL.items.length) PL.items = [{ id, name: "" }];
  // 保证当前播放索引一定指向请求的条目，避免列表索引漂移时播到别的资源
  const want = String(id);
  let hit = -1;
  for (let i = 0; i < PL.items.length; i++){ if (String(PL.items[i] && PL.items[i].id) === want){ hit = i; break; } }
  if (hit >= 0){ PL.idx = hit; }
  else { PL.items = [{ id, name: "" }]; PL.idx = 0; }
  const sel = $("pfile");
  if (sel){
    sel.innerHTML = PL.items.map((x, i) => `<option value="${i}">${esc(x.name || x.id)}</option>`).join("");
    sel.value = String(PL.idx);
    sel.onchange = () => playItem(+sel.value);
  }
  if (detailUrl && !PL.sid){ $("pdetail").href = detailUrl; }
  await startItem(PL.items[PL.idx].id || id);
}
export function closePlayer(){
  const m = $("pmodal"); if (!m || !m.classList.contains("show")) return;
  let pr = null;
  if (PLAYER && CUR) pr = sendProgress(false);
  if (document.fullscreenElement){ try { document.exitFullscreen().catch(()=>{}); } catch(_){} }
  if (CUR && CUR.art && CUR.art.fullscreenWeb){ try { CUR.art.fullscreenWeb = false; } catch(_){} }
  destroyPlayer();
  exitPlayerLandscape();
  m.classList.remove("show"); PLAYER = null; PL = { items: [], idx: 0, sid: "" }; PENDING = null; LAST_POS = 0;
  const refresh = () => { if (window.__mmaRefreshContinue) window.__mmaRefreshContinue(); };
  if (pr && pr.finally) pr.finally(() => setTimeout(refresh, 200)); else setTimeout(refresh, 300);
}

/* ---------- 详情页（Emby 风格，多版本） ---------- */
let DETAIL = null;
export function closeDetail(){
  const m = $("dmodal"); if (!m || !m.classList.contains("show")) return;
  m.classList.remove("show"); DETAIL = null;
}
function playDetailVersion(v){
  if (!DETAIL) return;
  const d = DETAIL; closeDetail();
  if (d.kind === "folder"){
    openFolderPlayer(d.lib, d.rel, (v && !v.current) ? v.file : "");
    return;
  }
  if (v && String(v.id) !== String(d.id)) openPlayer(v.id);
  else if (v && !v.current) openPlayer(d.id, "", v.file);
  else openPlayer(d.id);
}
export async function openDetail(id){
  const m = $("dmodal"); if (!m) return;
  m.classList.add("show");
  DETAIL = null;
  $("dtitle").textContent = "加载中…"; $("dsub").textContent = "";
  $("dmeta").innerHTML = ""; $("dtags").innerHTML = ""; $("dplot").textContent = "";
  $("dvers").innerHTML = ""; $("dpath").textContent = "";
  $("dposter").removeAttribute("src"); $("dback").style.display = "none"; $("dback").removeAttribute("src");
  $("dplay").disabled = true;
  $("demby").style.display = "";
  try {
    const d = await api("/api/emby/detail?id=" + encodeURIComponent(id));
    if (!m.classList.contains("show")) return;
    DETAIL = d;
    $("dtitle").textContent = d.name || id;
    $("dsub").textContent = [d.lib, d.year, d.premiere].filter(Boolean).join(" · ");
    if (d.backdrop){ $("dback").src = d.backdrop; $("dback").style.display = ""; }
    $("dposter").src = d.poster;
    const meta = [];
    if (d.num) meta.push(["番号", d.num]);
    if (d.studio) meta.push(["片商", d.studio]);
    if (d.year) meta.push(["年份", d.year]);
    if (d.premiere) meta.push(["发行", d.premiere]);
    if (d.runtime) meta.push(["时长", d.runtime + " 分钟"]);
    if (d.width) meta.push(["分辨率", d.width + "×" + d.height]);
    if (d.size) meta.push(["大小", fmtBytes(d.size)]);
    if (d.actors && d.actors.length) meta.push(["演员", d.actors.join(" / ")]);
    $("dmeta").innerHTML = meta.map(([k, v]) => `<div class="drow"><span class="dk">${esc(k)}</span><span class="dv">${esc(String(v))}</span></div>`).join("");
    const tags = [...(d.genres || []), ...(d.tags || [])].filter((x, i, a) => x && a.indexOf(x) === i).slice(0, 14);
    $("dtags").innerHTML = tags.map(t => `<span class="tag">${esc(t)}</span>`).join("");
    $("dplot").textContent = d.plot || "（无简介）";
    const vs = d.versions || [];
    $("dvers").innerHTML = vs.length ? vs.map((v, i) => `<div class="dver ${v.current ? "cur" : ""}">
        <span class="dvlab">${esc(v.label)}</span>
        <span class="dvfile" title="${esc(v.file)}">${esc(v.file)}</span>${v.extZh ? '<span class="kb-ext">外挂字幕</span>' : ''}
        <span class="dvsize">${v.size ? fmtBytes(v.size) : (v.kind === "strm" ? "strm" : "")}${v.width ? " · " + v.width + "×" + v.height : ""}</span>
        <button class="btn" data-v="${i}">播放</button></div>`).join("") : '<div class="empty">没有找到文件</div>';
    $("dvers").querySelectorAll("button[data-v]").forEach(b => b.onclick = () => playDetailVersion(vs[+b.dataset.v]));
    $("dpath").textContent = d.folder || d.path || "";
    $("demby").href = `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(d.id)}${PL.sid ? "&serverId=" + encodeURIComponent(PL.sid) : ""}`;
    $("dplay").disabled = false;
    $("dplay").onclick = () => { const dd = d; closeDetail(); openPlayer(dd.id); };
  } catch(e){
    $("dtitle").textContent = "加载失败"; $("dplot").textContent = e.message;
  }
}

/* ---------- 文件夹库：详情 + 播放（不依赖 Emby） ---------- */
function fillDetailCommon(d){
  $("dtitle").textContent = d.name || "";
  $("dsub").textContent = [d.lib, d.year, d.premiere].filter(Boolean).join(" · ");
  if (d.backdrop){ $("dback").src = d.backdrop; $("dback").style.display = ""; }
  if (d.poster) $("dposter").src = d.poster; else $("dposter").removeAttribute("src");
  const meta = [];
  if (d.num) meta.push(["番号", d.num]);
  if (d.studio) meta.push(["片商", d.studio]);
  if (d.year) meta.push(["年份", d.year]);
  if (d.premiere) meta.push(["发行", d.premiere]);
  if (d.runtime) meta.push(["时长", d.runtime + " 分钟"]);
  if (d.width) meta.push(["分辨率", d.width + "×" + d.height]);
  if (d.size) meta.push(["大小", fmtBytes(d.size)]);
  if (d.actors && d.actors.length) meta.push(["演员", d.actors.join(" / ")]);
  $("dmeta").innerHTML = meta.map(([k, v]) => `<div class="drow"><span class="dk">${esc(k)}</span><span class="dv">${esc(String(v))}</span></div>`).join("");
  const tags = [...(d.genres || []), ...(d.tags || [])].filter((x, i, a) => x && a.indexOf(x) === i).slice(0, 14);
  $("dtags").innerHTML = tags.map(t => `<span class="tag">${esc(t)}</span>`).join("");
  $("dplot").textContent = d.plot || "（无简介）";
  const vs = d.versions || [];
  $("dvers").innerHTML = vs.length ? vs.map((v, i) => `<div class="dver ${v.current ? "cur" : ""}">
      <span class="dvlab">${esc(v.label)}</span>
      <span class="dvfile" title="${esc(v.file)}">${esc(v.file)}</span>
      <span class="dvsize">${v.size ? fmtBytes(v.size) : (v.kind === "strm" ? "strm" : "")}${v.width ? " · " + v.width + "×" + v.height : ""}</span>
      <button class="btn" data-v="${i}">播放</button></div>`).join("") : '<div class="empty">没有找到文件</div>';
  $("dvers").querySelectorAll("button[data-v]").forEach(b => b.onclick = () => playDetailVersion(vs[+b.dataset.v]));
  $("dpath").textContent = d.folder || d.path || "";
}
export async function openFolderDetail(lib, rel){
  const m = $("dmodal"); if (!m) return;
  m.classList.add("show");
  DETAIL = null;
  $("dtitle").textContent = "加载中…"; $("dsub").textContent = "";
  $("dmeta").innerHTML = ""; $("dtags").innerHTML = ""; $("dplot").textContent = "";
  $("dvers").innerHTML = ""; $("dpath").textContent = "";
  $("dposter").removeAttribute("src"); $("dback").style.display = "none"; $("dback").removeAttribute("src");
  $("dplay").disabled = true;
  $("demby").style.display = "none";
  try {
    const d = await api(`/api/lib/detail?lib=${encodeURIComponent(lib)}&rel=${encodeURIComponent(rel)}`);
    if (!m.classList.contains("show")) return;
    DETAIL = d;
    fillDetailCommon(d);
    $("dplay").disabled = false;
    $("dplay").onclick = () => { const dd = d; closeDetail(); openFolderPlayer(dd.lib, dd.rel, ""); };
  } catch(e){
    $("dtitle").textContent = "加载失败"; $("dplot").textContent = e.message;
  }
}
async function startFolderItem(lib, rel, verFile){
  $("ptitle").textContent = "加载中…";
  $("pfoot").textContent = "";
  SUB_IDX = 0;
  destroyPlayer();
  try {
    const d = await api(`/api/lib/play?lib=${encodeURIComponent(lib)}&rel=${encodeURIComponent(rel)}` + (verFile ? "&ver=" + encodeURIComponent(verFile) : ""));
    PLAYER = d; PLAYER.baseId = d.id; PLAYER.ver = verFile || ""; PLAYER.kind = "folder";
    $("ptitle").textContent = d.name || rel;
    $("pdetail").style.display = "none";
    if ($("aEmby")) $("aEmby").style.display = "none";
    renderVersions();
    renderSubs();
    mountEngine(ENG, d.src, d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
  } catch(e){ $("ptitle").textContent = "打开失败"; $("pfoot").textContent = e.message; }
}
export async function openFolderPlayer(lib, rel, verFile){
  const m = $("pmodal"); if (!m) return;
  m.classList.add("show");
  $("ptitle").textContent = "加载中…"; $("pfoot").textContent = "";
  $("pdetail").style.display = "none";
  if ($("aEmby")) $("aEmby").style.display = "";
  if ($("pver")){ $("pver").style.display = "none"; $("pver").innerHTML = ""; }
  if ($("psub")){ $("psub").style.display = "none"; $("psub").innerHTML = ""; }
  if ($("pepbadge")){ $("pepbadge").style.display = "none"; $("pepbadge").innerHTML = ""; }
  if ($("pfile")) $("pfile").innerHTML = "";
  PL = { items: [], idx: 0, sid: "", folder: true };
  renderEngines();
  try {
    const d = await api(`/api/lib/play?lib=${encodeURIComponent(lib)}&rel=${encodeURIComponent(rel)}` + (verFile ? "&ver=" + encodeURIComponent(verFile) : ""));
    PL = { items: d.playlist || [], idx: d.index || 0, sid: "", folder: true };
    const sel = $("pfile");
    if (sel){
      sel.innerHTML = PL.items.map((x, i) => `<option value="${i}">${esc(x.name || x.rel)}</option>`).join("");
      sel.value = String(PL.idx);
      sel.onchange = () => playItem(+sel.value);
    }
    PLAYER = d; PLAYER.baseId = d.id; PLAYER.ver = verFile || ""; PLAYER.kind = "folder";
    $("ptitle").textContent = d.name || rel;
    SUB_IDX = 0;
    renderVersions();
    renderSubs();
    mountEngine(ENG, d.src, d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
  } catch(e){ $("ptitle").textContent = "打开失败"; $("pfoot").textContent = e.message; }
}


function isMobileUI(){
  return /Android|iPhone|iPad|iPod|Mobile/i.test(navigator.userAgent) || (navigator.maxTouchPoints > 1 && window.innerWidth < 900);
}
function lockPlayerLandscape(){
  try { if (screen.orientation && screen.orientation.lock) screen.orientation.lock("landscape").catch(()=>{}); } catch(_){}
}
function enterPlayerFullscreen(){
  const m = $("pmodal"); if (!m) return;
  if (document.fullscreenElement){
    try { if (document.exitFullscreen) document.exitFullscreen().catch(()=>{}); } catch(_){}
    return;
  }
  const target = $("pvideo") || m;
  try {
    const p = target.requestFullscreen ? target.requestFullscreen({ navigationUI: "hide" }) : null;
    if (p && p.then){
      p.then(() => { if (isMobileUI()) lockPlayerLandscape(); })
       .catch(() => { if (isMobileUI()) lockPlayerLandscape(); });
    } else if (target.webkitRequestFullscreen){
      target.webkitRequestFullscreen();
      if (isMobileUI()) lockPlayerLandscape();
    } else if (isMobileUI()){
      lockPlayerLandscape();
    }
  } catch(_){}
}
function exitPlayerLandscape(){
  const m = $("pmodal"); if (!m) return;
  m.classList.remove("landscape-fs");
  try { if (screen.orientation && screen.orientation.unlock) screen.orientation.unlock(); } catch(_){}
  try { if (document.fullscreenElement && document.exitFullscreen) document.exitFullscreen().catch(()=>{}); } catch(_){}
}
document.addEventListener("fullscreenchange", () => {
  const m = $("pmodal");
  if (document.fullscreenElement){
    if (m && m.classList.contains("show") && isMobileUI()){
      m.classList.add("landscape-fs");
      lockPlayerLandscape();
    }
  } else if (m){
    m.classList.remove("landscape-fs");
    try { if (screen.orientation && screen.orientation.unlock) screen.orientation.unlock(); } catch(_){}
  }
});

function playerStreamURL(){
  if (!PLAYER || !PLAYER.src) return "";
  return location.origin + PLAYER.src;
}
function extScheme(kind, url){
  const enc = encodeURIComponent(url);
  const ios = /iPhone|iPad|iPod/i.test(navigator.userAgent);
  if (kind === "vlc") return ios ? "vlc-x-callback://x-callback-url/stream?url=" + enc : "vlc://" + url;
  if (kind === "potplayer") return "potplayer://" + url;
  if (kind === "iina") return "iina://weblink?url=" + enc;
  if (kind === "infuse") return "infuse://x-callback-url/play?url=" + enc;
  return url;
}
function closeExt(){ const m = $("extModal"); if (m) m.classList.remove("show"); }
function openExt(){
  const url = playerStreamURL();
  if (!url){ toast("当前没有可播放的链接", true); return; }
  const u = $("extUrl"); if (u) u.textContent = url;
  const m = $("extModal"); if (m) m.classList.add("show");
}
export function bindPlayer(){
  const m = $("pmodal");
  // 播放器不响应点击背景关闭：避免播放中误触直接退出，关闭走返回按钮或 Esc
  if ($("pclose")) $("pclose").onclick = closePlayer;
  const dm = $("dmodal");
  if (dm) dm.addEventListener("click", e => { if (e.target === dm) closeDetail(); });
  if ($("dclose")) $("dclose").onclick = closeDetail;
  if ($("aExt")) $("aExt").onclick = openExt;
  if ($("extClose")) $("extClose").onclick = closeExt;
  const em = $("extModal");
  if (em) em.addEventListener("click", e => { if (e.target === em) closeExt(); });
  document.querySelectorAll("#extModal [data-ext]").forEach(b => b.onclick = () => {
    const url = playerStreamURL(); if (!url) return;
    const kind = b.dataset.ext;
    if (kind === "copy"){
      if (navigator.clipboard) navigator.clipboard.writeText(url).catch(()=>{});
      toast("已复制播放链接"); closeExt(); return;
    }
    if (kind === "open"){ window.open(url, "_blank"); closeExt(); return; }
    toast("正在唤起外部播放器…");
    try { location.href = extScheme(kind, url); } catch(_){}
    setTimeout(closeExt, 600);
  });
  document.addEventListener("keydown", e => {
    if (e.key !== "Escape") return;
    // 全屏/网页全屏时 Esc 只退出全屏回到小窗口，不关闭播放器
    if (document.fullscreenElement){
      try { document.exitFullscreen().catch(()=>{}); } catch(_){}
      return;
    }
    if (CUR && CUR.art && CUR.art.fullscreenWeb){
      try { CUR.art.fullscreenWeb = false; } catch(_){}
      return;
    }
    closeDetail(); closePlayer(); closeExt();
  }, true);
  if ($("pdetailBtn")) $("pdetailBtn").onclick = () => {
    if (!PLAYER) return;
    if (PLAYER.kind === "folder") openFolderDetail(PLAYER.lib, PLAYER.rel);
    else openDetail(PLAYER.baseId || PLAYER.id);
  };
  const an = $("pautonext");
  if (an){ an.checked = localStorage.getItem("mma_autonext") !== "0"; an.onchange = () => localStorage.setItem("mma_autonext", an.checked ? "1" : "0"); }
  if ($("aCopy")) $("aCopy").onclick = () => { if (PLAYER && PLAYER.src){ const u = location.origin + PLAYER.src; if (navigator.clipboard) navigator.clipboard.writeText(u).catch(()=>{}); toast("已复制播放链接"); } };
  if ($("aOpen")) $("aOpen").onclick = () => { if (PLAYER && PLAYER.src) window.open(location.origin + PLAYER.src, "_blank"); };
  if ($("aFull")) $("aFull").onclick = () => {
    enterPlayerFullscreen();
  };
  if ($("aRate")) $("aRate").onclick = () => { RATE = RATE === 1 ? 1.5 : (RATE === 1.5 ? 2 : (RATE === 2 ? 0.5 : 1)); $("aRateV").textContent = RATE + "×"; if (CUR) CUR.rate(RATE); toast("倍速 " + RATE + "×"); };
  if ($("aEmby")) $("aEmby").onclick = () => { const a = $("pdetail"); if (a && a.href) window.open(a.href, "_blank"); };
}
