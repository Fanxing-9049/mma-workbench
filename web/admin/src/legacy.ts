// @ts-nocheck
// Migrated from the v1 inline script; split into modules incrementally.

/* ================= base helpers ================= */
const $ = id => document.getElementById(id);
const esc = s => String(s == null ? "" : s).replace(/[&<>"]/g, c => ({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;"}[c]));
const fmtDur = d => d == null ? "" : (d >= 60 ? (d/60).toFixed(1) + "m" : d.toFixed(1) + "s");
const fmtBytes = b => { if (b == null) return "—"; const u = ["B","KB","MB","GB","TB"]; let i = 0, v = b; while (v >= 1024 && i < u.length - 1){ v /= 1024; i++; } return (i === 0 ? v : v.toFixed(1)) + " " + u[i]; };
const fmtNum = n => n == null ? "—" : Number(n).toLocaleString("en-US");
const fmtTime = s => s ? String(s).replace("T", " ").slice(5, 19) : "";
async function api(url, opt){
  opt = opt || {};
  let timer = null;
  if (!opt.signal && opt.timeout){
    const ctl = new AbortController();
    opt = Object.assign({}, opt, {signal: ctl.signal});
    timer = setTimeout(() => ctl.abort(), opt.timeout);
  }
  try {
    const r = await fetch(url, opt);
    const d = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(d.message || d.error || ("HTTP " + r.status));
    return d;
  } finally {
    if (timer) clearTimeout(timer);
  }
}

let toastTimer;
function toast(msg, bad){
  const t = $("toast"); t.textContent = msg; t.className = "toast show" + (bad ? " bad" : "");
  clearTimeout(toastTimer); toastTimer = setTimeout(() => t.className = "toast", 3000);
}

/* ================= state ================= */
let STATS = {total:0, status:{}, missing:{}, today:{}};
let CFG = null;
let CAP = {mdc:true, emby:true, version:""};
let LIBS = null;
const T = { status:"all", filter:"all", q:"", page:1, size:30, view:"card", selected:new Set(), items:[], total:0 };
const A = { q:"", page:1, size:48 };
const L = { level:"all", tid:"", page:1, size:50 };
const G = { filter:"any", lib:"", q:"", page:1, size:30, stats:null, items:[], total:0 };
let GAP_REQ = 0;
let GAP_STATS_TIMER = null;
let GAP_BATCH_TIMER = null, GAP_BATCH_ID = null;

const PAGES = {
  emby:     ["工作空间", "MMA 媒体库", renderEmby],
  history:  ["工作空间", "浏览记录", renderHistory],
  gaps:     ["工作空间", "查缺补漏", renderGaps],
  mdc:      ["MDCNG", "总览", renderMdc],
  tasks:    ["MDCNG", "刮削记录", renderTasks],
  actresses:["MDCNG", "演员管理", renderActresses],
  data:     ["系统管理", "数据源", renderData],
  settings: ["系统管理", "设置", renderSettings],
  logs:     ["系统管理", "日志", renderLogs],
};

/* ================= theme ================= */
const THM_KEY = "mma_theme";
let THM = localStorage.getItem(THM_KEY) || "system";
const _mq = window.matchMedia("(prefers-color-scheme: dark)");
function applyTheme(){
  const dark = THM === "dark" || (THM === "system" && _mq.matches);
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  const s = $("thm"); if (s) s.value = THM;
}
if (_mq.addEventListener) _mq.addEventListener("change", () => { if (THM === "system") applyTheme(); });
applyTheme();

/* ================= router ================= */
function currentPage(){ const h = (location.hash || "#/emby").replace(/^#\/?/, ""); return PAGES[h] ? h : "emby"; }
const MDC_PAGES = ["mdc", "tasks", "actresses", "logs"];
function applyCapabilities(){
  const on = !!(CAP && CAP.mdc);
  document.querySelectorAll(".mdcgrp").forEach(x => { x.style.display = on ? "" : "none"; });
  if ($("ver") && CAP.version) $("ver").textContent = "v" + CAP.version;
}
function route(){
  const pg = currentPage();
  if (CAP && CAP.mdc === false && MDC_PAGES.includes(pg)){ location.hash = "#/emby"; return; }
  document.querySelectorAll(".sitem").forEach(s => s.classList.toggle("active", s.dataset.page === pg));
  if (pg !== "emby") stopWatchPoll();
  const meta = PAGES[pg];
  $("crumb").innerHTML = meta[0] ? `${meta[0]} / <b>${meta[1]}</b>` : `<b>${meta[1]}</b>`;
  window.scrollTo(0, 0);
  meta[2]();
}
document.querySelectorAll(".sitem").forEach(s => s.onclick = () => { location.hash = "#/" + s.dataset.page; });
if ($("thm")) $("thm").onchange = e => { THM = e.target.value; localStorage.setItem(THM_KEY, THM); applyTheme(); };
window.addEventListener("hashchange", route);

/* ================= topbar disk ================= */
function renderTopDisk(){
  const disks = (CFG && CFG.disks) || [];
  if (!disks.length) { $("topdisk").textContent = ""; return; }
  const d = disks[0];
  const pct = d.total ? Math.round(d.used / d.total * 100) : 0;
  $("topdisk").innerHTML = `<span>存储空间管理</span><span class="pill">已用 ${pct}% · 剩余 ${fmtBytes(d.free)}</span>`;
}

/* ================= actions ================= */
function statusClass(st){ return st === 2 ? "" : st === -1 || st === -2 ? "bad" : (st === 1 || st === 4) ? "blue" : "warn"; }

async function doAction(ids, act, btn, label){
  if (!ids.length) return;
  if (act === "restart" && ids.length > 1 && !confirm(`确定对 ${ids.length} 条记录重新刮削？`)) return;
  if (act === "delete" && !confirm(`确定删除 ${ids.length} 条 MDC 记录？\n只删 MDC 数据库里的记录（不删文件、不删媒体库）。`)) return;
  const old = btn ? btn.textContent : "";
  if (btn){ btn.disabled = true; btn.textContent = "…"; }
  try {
    const d = await api("/api/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ action: act, ids }) });
    let fail = "";
    if (d.failed && d.failed.length) fail = d.failed[0].error || d.failed[0].message || d.failed[0].body || "失败";
    if (d.details && d.details.length && d.details[0].status === "failed") fail = d.details[0].reason || "失败";
    if (fail) throw new Error(fail);
    if (act === "delete") toast(`已删除 ${d.deleted != null ? d.deleted : ids.length} 条 MDC 记录`);
    else toast(`${label || act} 已提交（${ids.length} 条）`);
    STATS = await api("/api/stats");
    setTimeout(() => route(), 800);
  } catch (e) {
    if (btn){ btn.disabled = false; btn.textContent = old; }
    toast(`${label || act} 失败：${e.message}`, true);
  }
}

/* ================= 概览 ================= */
async function ensureLibs(){
  if (LIBS) return LIBS;
  try { LIBS = await api("/api/libs"); } catch(e){ LIBS = { libraries: [] }; }
  return LIBS;
}
async function saveLibraries(libs, msg){
  try {
    const r = await api("/api/libs", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ libraries: libs }) });
    LIBS = r;
    toast(msg || "媒体库已保存");
    return true;
  } catch(e){ toast("保存失败：" + e.message, true); return false; }
}
function libManagerHtml(){
  const libs = (LIBS && LIBS.libraries) || [];
  const rows = libs.map((l, i) => `<tr data-librow="${i}" data-libname="${esc(l.name)}">
    <td style="width:34px"><span class="libdrag" data-libdrag="${i}" title="拖动排序" aria-label="拖动排序">⋮⋮</span></td>
    <td><b>${esc(l.name)}</b></td>
    <td>${l.source === "emby" ? '<span class="tag">Emby</span>' : (String(l.path || "").toLowerCase().startsWith("smb://") || String(l.path || "").startsWith("\\\\") ? '<span class="tag">SMB</span>' : '<span class="tag">文件夹</span>')}</td>
    <td style="word-break:break-all">${esc(l.path)}</td>
    <td><input type="checkbox" data-libedit="home_rail" data-i="${i}" ${l.home_rail ? "checked" : ""}></td>
    <td><input type="checkbox" data-libedit="emby_page" data-i="${i}" ${l.emby_page ? "checked" : ""} ${l.source !== "emby" ? "disabled title=\"仅 Emby 库可用\"" : ""}></td>
    <td style="white-space:nowrap"><button class="btn" data-libpath="${i}">改路径</button> <button class="btn" data-libdel="${i}" style="color:var(--bad)">删除</button></td></tr>`).join("");
  return `<div class="panel" id="mediaLibPanel">
    <h3>媒体库管理 <span style="color:var(--dim2);font-weight:400">· 共 ${libs.length} 个 · 拖动左侧 ⋮⋮ 调整库顺序</span></h3>
    <div class="tblwrap"><table class="tbl"><thead><tr><th style="width:34px"></th><th>名称</th><th>类型</th><th>访问路径</th><th>首页轮播</th><th>Emby 页</th><th></th></tr></thead>
      <tbody>${rows || '<tr><td colspan="7" class="sub">还没有媒体库</td></tr>'}</tbody></table></div>
    <h3 style="margin-top:16px">添加媒体库</h3>
    <div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center">
      <input id="libNewName" class="search" placeholder="名称，如 我的收藏" style="width:150px">
      <select id="libNewSrc" class="sel"><option value="local">本地库</option><option value="smb">SMB 共享</option></select>
      <input id="libNewPath" class="search" placeholder="文件夹路径，或 smb://user:pass@host/share/sub" style="width:380px">
      <button class="btn" id="libNewBrowse">浏览…</button>
      <label style="font-size:12.5px;display:inline-flex;align-items:center;gap:4px"><input type="checkbox" id="libNewHome" checked>首页轮播</label>
      <label style="font-size:12.5px;display:inline-flex;align-items:center;gap:4px"><input type="checkbox" id="libNewEmby" checked>Emby 页</label>
      <button class="btn primary" id="libNewAdd">添加</button>
    </div>
    <div class="sub" style="margin-top:8px">本地库直接输入路径，或点「浏览…」选择目录；保存后会自动同步索引库并扫描新增/改路径的库。SMB 共享填 smb://用户:pass@主机/共享名/子目录（也支持 \\主机\共享名\子目录）；账号也可写到 mma_system.json 的 smb_user / smb_pass / smb_domain。扫到 .strm/.mp4/.mkv 等视频的目录即算一部，读同目录 .nfo 的 title/plot 和 poster/folder/cover 图。</div>
  </div>`;
}
let FM = { path: "", parent: "", roots: [], onPick: null };
async function fmLoad(root){
  try {
    const d = await api("/api/fs/list?root=" + encodeURIComponent(root || "/"));
    if (d.error){ toast(d.error, true); return; }
    FM.path = d.path; FM.parent = d.parent || ""; FM.roots = d.roots || [];
    $("fmPath").textContent = d.path;
    $("fmRoots").innerHTML = FM.roots.map(r => `<button class="btn" data-froot="${esc(r.path)}" style="${r.path === d.path ? "border-color:var(--accent);color:var(--accent)" : ""}">${esc(r.name)} <span style="opacity:.6">${esc(r.path)}</span></button>`).join("");
    $("fmRoots").querySelectorAll("[data-froot]").forEach(b => b.onclick = () => fmLoad(b.dataset.froot));
    const es = d.entries || [];
    $("fmList").innerHTML = es.length ? es.map(e => `<div class="fmrow" data-fpath="${esc(e.path)}" style="display:flex;align-items:center;gap:8px;padding:7px 10px;cursor:pointer;border-bottom:1px solid var(--line2)"><span>📁</span><span style="flex:1;overflow:hidden;text-overflow:ellipsis;white-space:nowrap">${esc(e.name)}</span><span style="color:var(--dim2);font-size:11.5px">进入 ›</span></div>`).join("") : '<div class="empty">没有子文件夹</div>';
    $("fmList").querySelectorAll(".fmrow").forEach(r => r.onclick = () => fmLoad(r.dataset.fpath));
    $("fmup").disabled = !FM.parent;
  } catch(e){ toast("读取目录失败：" + e.message, true); }
}
function openFolderPicker(opts){
  FM.onPick = opts.onPick;
  $("fmodal").classList.add("show");
  let start = opts.path || "/";
  fmLoad(start);
}
function wireFolderPicker(){
  if ($("fmclose")) $("fmclose").onclick = () => $("fmodal").classList.remove("show");
  if ($("fmcancel")) $("fmcancel").onclick = () => $("fmodal").classList.remove("show");
  if ($("fmup")) $("fmup").onclick = () => { if (FM.parent) fmLoad(FM.parent); };
  if ($("fmok")) $("fmok").onclick = () => {
    const cb = FM.onPick; $("fmodal").classList.remove("show");
    if (cb) cb(FM.path);
  };
}

function wireLibDrag(panel){
  if (!panel) return;
  const tbody = panel.querySelector("tbody");
  if (!tbody) return;
  let drag = null;
  function cleanup(){
    if (!drag) return;
    document.removeEventListener("pointermove", onMove, true);
    document.removeEventListener("pointerup", onUp, true);
    document.removeEventListener("pointercancel", onCancel, true);
    try { drag.handle.releasePointerCapture(drag.pointerId); } catch(_){}
    drag.tr.classList.remove("libdragging");
    drag = null;
  }
  async function finish(commit){
    if (!drag) return;
    const names = [...tbody.querySelectorAll("tr[data-libname]")].map(r => r.dataset.libname);
    cleanup();
    if (!commit){ renderSettings(); return; }
    const oldLibs = (LIBS && LIBS.libraries) || [];
    const oldNames = oldLibs.map(x => x.name);
    if (names.join("\u0001") === oldNames.join("\u0001")) return;
    const byName = {};
    oldLibs.forEach(l => { byName[l.name] = l; });
    const nextLibs = names.map(n => byName[n]).filter(Boolean);
    if (nextLibs.length !== oldLibs.length){ renderSettings(); return; }
    LIBS = Object.assign({}, LIBS, { libraries: nextLibs });
    try {
      const r = await api("/api/libs/reorder", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ names }) });
      LIBS = r;
      toast("已保存媒体库顺序");
      renderSettings();
    } catch(e){
      LIBS = Object.assign({}, LIBS, { libraries: oldLibs });
      toast("保存库顺序失败：" + (e.message || e), true);
      renderSettings();
    }
  }
  function onMove(e){
    if (!drag) return;
    if (drag.pointerId != null && e.pointerId != null && e.pointerId !== drag.pointerId) return;
    e.preventDefault();
    const el = document.elementFromPoint(e.clientX, e.clientY);
    const over = el && el.closest && el.closest("tr[data-libname]");
    if (!over || over === drag.tr || over.parentNode !== tbody) return;
    const rect = over.getBoundingClientRect();
    if (e.clientY < rect.top + rect.height / 2) tbody.insertBefore(drag.tr, over);
    else tbody.insertBefore(drag.tr, over.nextSibling);
  }
  function onUp(e){
    if (!drag) return;
    if (drag.pointerId != null && e.pointerId != null && e.pointerId !== drag.pointerId) return;
    finish(true);
  }
  function onCancel(e){
    if (!drag) return;
    if (drag.pointerId != null && e.pointerId != null && e.pointerId !== drag.pointerId) return;
    finish(false);
  }
  panel.querySelectorAll("[data-libdrag]").forEach(handle => {
    handle.addEventListener("pointerdown", e => {
      if (e.button !== undefined && e.button !== 0) return;
      const tr = handle.closest("tr[data-libname]");
      if (!tr) return;
      if (drag) cleanup();
      e.preventDefault();
      e.stopPropagation();
      drag = { handle, tr, pointerId: e.pointerId };
      tr.classList.add("libdragging");
      document.addEventListener("pointermove", onMove, true);
      document.addEventListener("pointerup", onUp, true);
      document.addEventListener("pointercancel", onCancel, true);
      try { handle.setPointerCapture(e.pointerId); } catch(_){}
    });
  });
}

function wireLibManager(){
  const libs = () => ((LIBS && LIBS.libraries) || []).map(x => Object.assign({}, x));
  const panel = $("mediaLibPanel");
  if (!panel) return;
  panel.querySelectorAll('[data-libedit]').forEach(cb => cb.onchange = async () => {
    const arr = libs(); const i = +cb.dataset.i;
    arr[i][cb.dataset.libedit] = cb.checked;
    await saveLibraries(arr, "已更新 " + arr[i].name);
  });
  panel.querySelectorAll('[data-libpath]').forEach(b => b.onclick = () => {
    const arr = libs(); const i = +b.dataset.libpath;
    const cur = arr[i].path || "";
    if (String(cur).toLowerCase().startsWith("smb://") || String(cur).startsWith("\\\\")) {
      const p = prompt("SMB 路径（如 smb://user:pass@192.168.1.10/share/目录）", cur);
      if (p === null) return;
      (async () => {
        const a2 = libs(); a2[i].path = p.trim();
        if (await saveLibraries(a2, "已更新路径 " + a2[i].name)) renderSettings();
      })();
      return;
    }
    openFolderPicker({ mode: arr[i].source, path: cur, onPick: async (p) => {
      const a2 = libs(); a2[i].path = p;
      if (await saveLibraries(a2, "已更新路径 " + a2[i].name)) renderSettings();
    }});
  });
  panel.querySelectorAll('[data-libdel]').forEach(b => b.onclick = async () => {
    const arr = libs(); const i = +b.dataset.libdel;
    const nm = arr[i] ? arr[i].name : "";
    if (!confirm(`删除媒体库「${nm}」？（只删配置，不动文件）`)) return;
    arr.splice(i, 1);
    if (await saveLibraries(arr, "已删除 " + nm)) renderSettings();
  });
  if ($("libNewBrowse")) $("libNewBrowse").onclick = () => {
    openFolderPicker({ mode: $("libNewSrc").value, path: $("libNewPath").value, onPick: (p) => { $("libNewPath").value = p; } });
  };

  if ($("libNewAdd")) $("libNewAdd").onclick = async () => {
    const arr = libs();
    const name = $("libNewName").value.trim();
    const src = $("libNewSrc").value;
    const path = $("libNewPath").value.trim();
    if (!name || !path){ toast("名称和路径都要填", true); return; }
    if (arr.some(x => x.name === name)){ toast("名称已存在", true); return; }
    arr.push({ name, source: src === "smb" ? "folder" : src, path, home_rail: $("libNewHome").checked, emby_page: src === "emby" && $("libNewEmby").checked });
    if (await saveLibraries(arr, "已添加 " + name)) renderSettings();
  };
  wireLibDrag(panel);
}

/* ================= 查缺补漏工作台 ================= */
function gapTag(text, color){
  return `<span class="tag"${color ? ` style="color:var(--${color});border-color:var(--${color})"` : ""}>${esc(text)}</span>`;
}
function gapTabsHtml(){
  return [["all","全部"],["poster","缺海报"],["overview","缺简介"],["any","缺任一"],["mdc_unlinked","未关联 MDC"],["mdc_linked","已关联 MDC"],["mdc_failed","任务失败"]]
    .map(([k,n]) => `<div class="stab ${G.filter===k?"active":""}" data-gapk="${k}">${n}</div>`).join("");
}
function syncGapTabs(){
  const el = $("gapTabs"); if (!el) return;
  el.innerHTML = gapTabsHtml();
  el.querySelectorAll(".stab").forEach(t => t.onclick = () => setGapFilter(t.dataset.gapk));
}
function gapBatchVisible(){
  return ["poster","overview","any","mdc_failed","mdc_linked"].includes(G.filter);
}
function gapSyncBatchBtn(){
  const b = $("gapBatch");
  if (b) b.style.display = gapBatchVisible() ? "" : "none";
}
function setGapFilter(f){
  G.filter = f; G.page = 1; G.items = []; G.total = 0;
  syncGapTabs();
  gapSyncBatchBtn();
  loadGapItems();
}
function stopGapBatchPoll(){
  if (GAP_BATCH_TIMER){ clearInterval(GAP_BATCH_TIMER); GAP_BATCH_TIMER = null; }
}
function renderGapBatch(j){
  const p = $("gapBatchPanel");
  if (!p) return;
  if (!j){ p.style.display = "none"; return; }
  p.style.display = "";
  const pct = j.total ? Math.round((j.done || 0) * 100 / j.total) : 100;
  const head = $("gapBatchHead"), fill = $("gapBatchFill"), list = $("gapBatchItems");
  if (head){
    head.innerHTML = `批量重刮 <b>${j.status === "running" ? "进行中" : "已完成"}</b> · 完成 ${fmtNum(j.done)}/${fmtNum(j.total)} · 提交 ${fmtNum(j.submitted)} · 重扫 ${fmtNum(j.rescanned)} · 跳过 ${fmtNum(j.skipped)} · 失败 ${fmtNum(j.failed)}` +
      (j.matched > j.total ? ` <span style="color:var(--dim)">（当前筛选共 ${fmtNum(j.matched)} 条，本轮处理前 ${fmtNum(j.limit)} 条）</span>` : "");
  }
  if (fill) fill.style.width = Math.max(0, Math.min(100, pct)) + "%";
  if (list){
    const label = { queued:"排队中", waiting:"等待 MDC", rescanned:"已重扫", skipped:"跳过", failed:"失败", planned:"计划处理" };
    list.innerHTML = (j.items || []).map(it => {
      const act = label[it.action] || it.action;
      const color = it.action === "failed" ? "bad" : (it.action === "skipped" ? "dim" : (it.action === "rescanned" ? "ok" : ""));
      const tag = `<span class="tag"${color ? ` style="color:var(--${color});border-color:var(--${color})"` : ""}>${esc(act)}</span>`;
      return `<div style="padding:2px 0"><b>${esc(it.num || "")}</b> ${esc(it.name || "")} ${tag}${it.reason ? ` <span style="color:var(--dim)">${esc(it.reason)}</span>` : ""}</div>`;
    }).join("");
  }
}
async function startGapBatchPoll(id){
  stopGapBatchPoll();
  const tick = async () => {
    if (currentPage() !== "gaps"){ stopGapBatchPoll(); return; }
    try {
      const j = await api("/api/gaps/batch/status?id=" + encodeURIComponent(id));
      renderGapBatch(j);
      if (j.status !== "running"){
        stopGapBatchPoll();
        if (GAP_BATCH_ID === j.id) GAP_BATCH_ID = null;
        await loadGapStats(true);
        await loadGapItems();
        toast(`批量重刮完成：重扫 ${j.rescanned || 0} · 跳过 ${j.skipped || 0} · 失败 ${j.failed || 0}`);
      }
    } catch(e){ /* 轮询失败等下一次 */ }
  };
  GAP_BATCH_TIMER = setInterval(tick, 2000);
  tick();
}
async function gapBatchStart(){
  if (!confirm("将批量重刮当前筛选的已关联 MDC 条目（最多 50 条，最多 2 个并发；未关联 MDC / 源文件不存在会跳过）。\n只重刮 MDC 任务，不移动或删除媒体文件。确定开始吗？")) return;
  const btn = $("gapBatch"); if (btn){ btn.disabled = true; btn.textContent = "提交中…"; }
  try {
    const r = await api("/api/gaps/batch/restart", {
      method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({ lib:G.lib, filter:G.filter, q:G.q, limit:50 })
    });
    GAP_BATCH_ID = r.id;
    renderGapBatch(r);
    toast("批量重刮已开始");
    startGapBatchPoll(r.id);
  } catch(e){
    toast("批量重刮失败：" + e.message, true);
  } finally {
    if (btn){ btn.disabled = false; btn.textContent = "批量重刮"; }
  }
}
async function gapPollTask(id, tid){
  const tick = async () => {
    if (currentPage() !== "gaps") return;
    try {
      const t = await api("/api/mdc/task?id=" + encodeURIComponent(tid));
      const st = Number(t.status);
      if (st === 2){
        await api("/api/catalog/rescan?item=" + encodeURIComponent(id));
        await loadGapStats(true); await loadGapItems();
        toast("MDC 完成，已重扫并刷新");
        return;
      }
      if (st < 0 || st === 5){ await loadGapStats(true); await loadGapItems(); return; }
    } catch(e){}
    setTimeout(tick, 2500);
  };
  setTimeout(tick, 1500);
}
async function gapPollJob(id, jobId){
  const tick = async () => {
    if (currentPage() !== "gaps") return;
    try {
      const j = await api("/api/mdc/job?id=" + encodeURIComponent(jobId));
      const st = Number(j.status);
      if (st === 2){
        await api("/api/catalog/rescan?item=" + encodeURIComponent(id));
        await loadGapStats(true); await loadGapItems();
        toast("MDCNG 刮削完成，已重扫并刷新");
        return;
      }
      if (st < 0){ await loadGapStats(true); await loadGapItems(); return; }
    } catch(e){}
    setTimeout(tick, 2500);
  };
  setTimeout(tick, 1500);
}
function renderGapStats(){
  const el = $("gapTiles"); if (!el || !G.stats) return;
  const s = G.stats;
  const tile = (k, v, l, cls, title) => `<div class="tile click ${cls || ""}" data-gapfilter="${k}"${title ? ` title="${esc(title)}"` : ""}><div class="tv">${fmtNum(v)}</div><div class="tl">${l}</div></div>`;
  el.innerHTML =
    tile("all", s.total, "总条目", "blue") +
    tile("poster", s.no_poster, "缺海报", "warn") +
    tile("overview", s.no_overview, "缺简介", "warn") +
    tile("mdc_linked", s.mdc_linked, "MDC 已关联", "ok") +
    tile("mdc_unlinked", s.mdc_unlinked, "未关联 MDC", "") +
    tile("mdc_failed", s.mdc_failed, "任务失败", "bad", `MDC 任务失败 ${s.mdc_task_failed || 0} 条`);
  el.querySelectorAll("[data-gapfilter]").forEach(x => x.onclick = () => setGapFilter(x.dataset.gapfilter));
  syncGapTabs();
  gapSetRefreshBtn(!!(G.stats && G.stats.refreshing));
}
function gapSetRefreshBtn(refreshing){
  const b = $("gapRefresh"); if (!b) return;
  b.disabled = !!refreshing;
  b.textContent = refreshing ? "后台刷新中…" : "刷新统计";
}
function scheduleGapStatsPoll(){
  if (GAP_STATS_TIMER) return;
  GAP_STATS_TIMER = setTimeout(async () => {
    GAP_STATS_TIMER = null;
    if (currentPage() !== "gaps") return;
    await loadGapStats();
    if (G.stats && G.stats.refreshing) scheduleGapStatsPoll();
    else loadGapItems();
  }, 2500);
}
async function loadGapStats(force){
  try {
    const d = await api("/api/gaps/stats" + (force ? "?refresh=1" : ""));
    G.stats = d;
    renderGapStats();
    gapSetRefreshBtn(!!d.refreshing);
    if (d.refreshing) scheduleGapStatsPoll();
  } catch(e){
    gapSetRefreshBtn(false);
    const el = $("gapTiles");
    if (el) el.innerHTML = `<div class="empty" style="grid-column:1/-1">统计加载失败：${esc(e.message)}</div>`;
  }
}
function gapRowHtml(it){
  const tags = [];
  if (!it.has_poster) tags.push(gapTag("缺海报", "warn"));
  if (!it.has_overview) tags.push(gapTag("缺简介", "warn"));
  if (it.mdc_state === "linked"){
    const st = it.mdc_status;
    const failed = st === -1 || st === -2;
    const running = st === 0 || st === 1 || st === 3 || st === 4;
    tags.push(gapTag(failed ? "MDC 失败" : (running ? "MDC 处理中" : "MDC 已刮削"), failed ? "bad" : (running ? "warn" : "ok")));
    if (it.mdc_id) tags.push(gapTag("#" + it.mdc_id));
  } else if (it.mdc_state === "unlinked"){
    tags.push(gapTag("未关联 MDC", "dim"));
  } else {
    tags.push(gapTag("非 MDC 库", "dim"));
  }
  let acts = `<button class="btn" data-gapact="detail" data-id="${esc(it.id)}">详情</button>`;
  if (it.mdc_state === "linked"){
    acts += ` <button class="btn" data-gapact="rescan" data-id="${esc(it.id)}">重扫</button>`;
    if (it.mdc_id) acts += ` <button class="btn${(it.mdc_status === -1 || it.mdc_status === -2) ? " primary" : ""}" data-gapact="restart" data-id="${esc(it.id)}">重刮</button>`;
  } else if (it.mdc_state === "unlinked"){
    acts += ` <button class="btn primary" data-gapact="add" data-id="${esc(it.id)}">加入刮削</button>`;
  } else {
    acts += ` <button class="btn" data-gapact="rescan" data-id="${esc(it.id)}">重扫</button>`;
  }
  const err = it.mdc_error ? `<div class="sub" style="color:var(--bad);margin-top:3px" title="${esc(it.mdc_error)}">${esc(String(it.mdc_error).slice(0, 80))}</div>` : "";
  return `<tr data-gaprow="${esc(it.id)}">
    <td><img src="${esc(it.poster)}" alt="" loading="lazy" style="width:44px;height:62px;object-fit:cover;border-radius:5px;background:var(--fill)"></td>
    <td style="min-width:240px"><div><b>${esc(it.num || "")}</b> ${esc(it.name || "")}</div><div class="sub" style="word-break:break-all">${esc(it.path || "")}</div>${err}</td>
    <td>${esc(it.lib || "")}</td>
    <td><div style="display:flex;gap:5px;flex-wrap:wrap">${tags.join("")}</div></td>
    <td style="white-space:nowrap">${acts}</td>
  </tr>`;
}
function renderGapPager(){
  const el = $("gapPager"); if (!el) return;
  const totalPages = Math.max(1, Math.ceil((G.total || 0) / G.size));
  el.innerHTML = `<button class="btn" id="gapPrev" ${G.page <= 1 ? "disabled" : ""}>上一页</button>
    <span style="color:var(--dim);font-size:12.5px;margin:0 8px">第 ${G.page} / ${totalPages} 页 · 共 ${fmtNum(G.total)} 条</span>
    <button class="btn" id="gapNext" ${G.page >= totalPages ? "disabled" : ""}>下一页</button>`;
  if ($("gapPrev")) $("gapPrev").onclick = () => { if (G.page > 1){ G.page--; loadGapItems(); } };
  if ($("gapNext")) $("gapNext").onclick = () => { if (G.page < totalPages){ G.page++; loadGapItems(); } };
}
function renderGapItems(){
  const wrap = $("gapListWrap"); if (!wrap) return;
  if (!G.items.length){
    wrap.innerHTML = '<div class="panel"><div class="empty">没有符合条件的条目</div></div>';
    renderGapPager();
    return;
  }
  wrap.innerHTML = `<div class="panel" style="padding:0;overflow:hidden"><div class="tblwrap"><table class="tbl">
    <thead><tr><th style="width:58px">封面</th><th>影片</th><th>媒体库</th><th>状态</th><th style="width:220px">处理</th></tr></thead>
    <tbody>${G.items.map(gapRowHtml).join("")}</tbody>
  </table></div></div>`;
  wrap.querySelectorAll("[data-gapact]").forEach(b => b.onclick = () => gapAction(b.dataset.gapact, b.dataset.id, b));
  renderGapPager();
}
async function loadGapItems(){
  const wrap = $("gapListWrap"); if (!wrap) return;
  const seq = ++GAP_REQ;
  if (!G.items.length) wrap.innerHTML = '<div class="loading">加载中…</div>';
  const qs = new URLSearchParams({ filter:G.filter, page:String(G.page), size:String(G.size) });
  if (G.lib) qs.set("lib", G.lib);
  if (G.q) qs.set("q", G.q);
  try {
    const d = await api("/api/gaps/items?" + qs.toString());
    if (seq !== GAP_REQ) return;
    G.items = d.items || []; G.total = d.total || 0;
    renderGapItems();
  } catch(e){
    if (seq !== GAP_REQ) return;
    wrap.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`;
  }
}
async function gapAction(act, id, btn){
  if (act === "detail"){ openAdminDetail(id); return; }
  const old = btn.textContent;
  btn.disabled = true; btn.textContent = "处理中…";
  try {
    if (act === "rescan"){
      await api("/api/catalog/rescan?item=" + encodeURIComponent(id));
      toast("已重扫当前条目");
    } else if (act === "add"){
      const r = await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id, action:"mdc_add" }) });
      toast("已提交 MDCNG 刮削" + (r.job_id ? ` #${r.job_id}` : ""));
      if (r.job_id) gapPollJob(id, r.job_id);
    } else if (act === "restart"){
      const r = await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id, action:"mdc_restart" }) });
      toast("已提交 MDC 重刮" + (r.mdc_id ? ` #${r.mdc_id}` : ""));
      if (r.mdc_id) gapPollTask(id, r.mdc_id);
    }
    await loadGapStats(true);
    await loadGapItems();
    if (act === "add" || act === "restart"){
      setTimeout(() => { if (currentPage() === "gaps"){ loadGapStats(true).then(loadGapItems); } }, 2500);
    }
  } catch(e){
    toast("操作失败：" + e.message, true);
    btn.disabled = false; btn.textContent = old;
  }
}
async function renderGaps(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">GAP WORKBENCH</div><div class="h1">查缺补漏工作台</div><div class="sub">索引库 + MDC 任务只读统计 · 未关联 MDC 的 JAV 只有手动点击才会加入刮削 · 非 MDC 库走 MMA 重扫</div></div>
    <div class="tiles" id="gapTiles"><div class="loading" style="grid-column:1/-1">加载中…</div></div>
    <div class="panel filterbar">
      <div class="statusTabs" id="gapTabs">${gapTabsHtml()}</div>
      <div class="fright">
        <select class="sel" id="gapLib"></select>
        <input id="gapQ" class="search" placeholder="搜索番号 / 名称…" value="${esc(G.q)}">
        <button class="btn" id="gapBatch" style="display:none" title="批量重刮当前筛选：最多 2 个并发，未关联 MDC / 源文件不存在会跳过">批量重刮</button>
        <button class="btn" id="gapRefresh">刷新统计</button>
      </div>
    </div>
    <div class="panel" id="gapBatchPanel" style="display:none;margin-bottom:14px">
      <div id="gapBatchHead" style="font-size:13px;margin-bottom:8px"></div>
      <div style="height:6px;background:var(--fill);border-radius:3px;overflow:hidden"><div id="gapBatchFill" style="height:100%;width:0;background:var(--accent);transition:width .3s"></div></div>
      <div id="gapBatchItems" style="margin-top:8px;max-height:170px;overflow:auto;font-size:12.5px;line-height:1.6"></div>
    </div>
    <div id="gapListWrap"><div class="loading">加载中…</div></div>
    <div class="pager" id="gapPager"></div>`;
  syncGapTabs();
  gapSyncBatchBtn();
  if (G.stats) renderGapStats();
  if (G.items && G.items.length) renderGapItems();
  await ensureLibs();
  const libSel = $("gapLib");
  if (libSel){
    libSel.innerHTML = `<option value="">全部库</option>` + ((LIBS && LIBS.libraries) || []).map(l => `<option value="${esc(l.name)}" ${G.lib === l.name ? "selected" : ""}>${esc(l.name)}</option>`).join("");
    libSel.onchange = e => { G.lib = e.target.value; G.page = 1; G.items = []; G.total = 0; loadGapItems(); };
  }
  let timer;
  if ($("gapQ")) $("gapQ").addEventListener("input", e => {
    clearTimeout(timer);
    timer = setTimeout(() => { G.q = e.target.value.trim(); G.page = 1; G.items = []; G.total = 0; loadGapItems(); }, 300);
  });
  if ($("gapBatch")) $("gapBatch").onclick = () => gapBatchStart();
  if ($("gapRefresh")) $("gapRefresh").onclick = () => { loadGapStats(true); };
  await Promise.all([loadGapStats(), loadGapItems()]);
  stopGapBatchPoll();
  api("/api/gaps/batch/status").then(j => {
    if (!j) return;
    if (j.status === "running"){ GAP_BATCH_ID = j.id; renderGapBatch(j); startGapBatchPoll(j.id); }
    else if (j.finished_at && Date.now() / 1000 - j.finished_at < 300){ renderGapBatch(j); }
  }).catch(() => {});
}

async function renderMdc(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">MDCNG</div><div class="h1">MDCNG 总览</div><div class="sub">只读 mdc_ng.db · 媒体库刮削任务总览</div></div><div class="loading">加载中…</div>`;
  let d;
  try { d = await api("/api/overview"); } catch(e){ c.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; return; }
  const s = d.stats, st = s.status || {}, ms = s.missing || {};
  const tile = (v, l, cls, go) => `<div class="tile ${cls || ""}" ${go ? `data-go="${go}" style="cursor:pointer"` : ""}><div class="tv">${fmtNum(v)}</div><div class="tl">${l}</div></div>`;
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">MDCNG</div><div class="h1">MDCNG 总览</div><div class="sub">只读 mdc_ng.db · 媒体库刮削任务总览</div></div>
    <div class="heroRail" id="mdcRail"><div class="railhead">最新刮削 <span>MDCNG 任务 · 刚刮削完成</span><div class="rnav"><button id="mdcPrev" title="后退">‹</button><button id="mdcNext" title="前进">›</button></div></div><div class="rtrack" id="mdcTrack"><div class="loading">加载中…</div></div></div>
    <div class="tiles">
      ${tile(s.total, "总任务", "blue")}
      ${tile(st.done, "已完成", "ok")}
      ${tile(st.failed, "失败", "bad")}
      ${tile(st.processing, "处理中", "")}
      ${tile(st.waiting, "等待中", "")}
      ${tile(st.aborted, "已终止", "")}
    </div>
    <div class="tiles">
      ${tile(ms.invalid, "无效", "", "invalid")}
      ${tile(ms.no_poster, "无封面", "", "no_poster")}
      ${tile(ms.no_meta, "无源数据", "", "no_meta")}
      ${tile(ms.error, "有错误", "", "error")}
    </div>
    <div class="panel">
      <h3>今日 · ${new Date().toISOString().slice(0,10)}</h3>
      <div class="statrow">
        <div class="si">今日任务<b>${fmtNum(s.today && s.today.total)}</b></div>
        <div class="si">成功<b>${fmtNum(s.today && s.today.done)}</b></div>
        <div class="si">失败<b>${fmtNum(s.today && s.today.failed)}</b></div>
      </div>
    </div>
    <div class="panel" style="padding:0;overflow:hidden">
      <h3 style="padding:12px 14px 0">最近刮削 <span style="color:var(--dim2);font-weight:400">· 点行看详情</span></h3>
      <div class="tblwrap" style="border:0;border-radius:0">
        <table class="tbl"><thead><tr><th>番号</th><th>标题</th><th>演员</th><th>状态</th><th>耗时</th><th>时间</th></tr></thead>
        <tbody>${(d.recent || []).map(it => `<tr data-id="${it.id}" style="cursor:pointer">
          <td class="numc">${esc(it.number || "—")}</td>
          <td class="cut" title="${esc(it.title)}">${esc(it.title || "（无标题）")}</td>
          <td class="cut">${esc(it.actors || "—")}</td>
          <td><span class="dot ${statusClass(it.status)}" style="display:inline-block;margin-right:5px"></span>${esc(it.status_text)}</td>
          <td>${fmtDur(it.duration)}</td>
          <td style="white-space:nowrap">${fmtTime(it.started_at || it.created_at)}</td></tr>`).join("")}</tbody></table>
      </div>
    </div>`;
  c.querySelectorAll("[data-go]").forEach(x => x.onclick = () => { T.filter = x.dataset.go; T.status = "all"; T.page = 1; T.selected.clear(); location.hash = "#/tasks"; if (currentPage() === "tasks") renderTasks(); });
  c.querySelectorAll("tr[data-id]").forEach(x => x.onclick = () => openMdcDetail(x.dataset.id));
  api("/api/home/mdc_latest?limit=18").then(r => {
    const tr = $("mdcTrack"); if (!tr) return;
    const its = r.items || [];
    if (!its.length){ const hr = $("mdcRail"); if (hr) hr.style.display = "none"; return; }
    const card = it => `<a class="rpost" href="http://${location.hostname}:9208/tasks/${it.id}" target="_blank" data-mdc="${esc(it.id)}" title="${esc(it.number)} ${esc(it.title)}"><div class="rimg"><img src="${esc(it.poster)}" loading="lazy" alt="" draggable="false"><span class="rlib">${esc(it.lib)}</span></div><div class="rnum">${esc(it.number || "—")}</div><div class="rtitle">${esc(it.title)}</div></a>`;
    tr.innerHTML = its.map(card).join("") + its.map(card).join("");
    RAIL_MDC = startRail(tr, 18);
    tr.addEventListener("click", e => {
      const a = e.target.closest(".rpost");
      if (!a) return;
      if (e.ctrlKey || e.metaKey || e.shiftKey) return;
      e.preventDefault();
      openMdcDetail(a.dataset.mdc);
    });
    const mp = $("mdcPrev"), mn = $("mdcNext");
    if (mp) mp.onclick = () => RAIL_MDC && RAIL_MDC.nudge(-1);
    if (mn) mn.onclick = () => RAIL_MDC && RAIL_MDC.nudge(1);
  }).catch(() => { const hr = $("mdcRail"); if (hr) hr.style.display = "none"; });
}
let RAIL_BIG = null, RAIL_MDC = null;
function startRail(track, speed){
  let x = 0, paused = false, half = 0, last = performance.now();
  let dragging = false, sx = 0, sx0 = 0, moved = 0;
  const norm = v => half ? ((v % half) + half) % half : 0;
  const measure = () => { half = track.scrollWidth / 2 || 0; };
  const frame = now => {
    if (!track.isConnected) return;
    const dt = Math.min(0.05, (now - last) / 1000); last = now;
    if (!paused && !dragging && half > 0){ x = (x + speed * dt) % half; track.style.transform = `translateX(${-x}px)`; }
    requestAnimationFrame(frame);
  };
  track.addEventListener("mouseenter", () => paused = true);
  track.addEventListener("mouseleave", () => paused = false);
  const onMove = e => {
    if (!dragging) return;
    const dx = e.clientX - sx;
    moved = Math.max(moved, Math.abs(dx));
    if (moved > 6){
      x = norm(sx0 - dx);
      track.style.transform = `translateX(${-x}px)`;
    }
  };
  const endDrag = () => {
    if (!dragging) return;
    dragging = false; track.style.cursor = "grab";
    window.removeEventListener("pointermove", onMove);
    window.removeEventListener("pointerup", endDrag);
    window.removeEventListener("pointercancel", endDrag);
    setTimeout(() => { moved = 0; }, 80);
  };
  track.addEventListener("pointerdown", e => {
    if (e.button !== 0) return;
    dragging = true; sx = e.clientX; sx0 = x; moved = 0;
    track.style.cursor = "grabbing";
    window.addEventListener("pointermove", onMove);
    window.addEventListener("pointerup", endDrag);
    window.addEventListener("pointercancel", endDrag);
  });
  track.addEventListener("click", e => {
    if (moved > 6){ e.preventDefault(); e.stopPropagation(); moved = 0; }
  }, true);
  measure(); requestAnimationFrame(frame);
  return {
    nudge(dir){
      if (!half) measure();
      const card = track.querySelector(".rpost");
      const gap = card ? (parseFloat(getComputedStyle(card).marginRight) || 0) : 0;
      const step = card ? (card.offsetWidth + gap) * 2 : 400;
      x = norm(x + dir * step);
      track.style.transform = `translateX(${-x}px)`;
    },
  };
}

/* ================= in-dashboard Emby player (ArtPlayer) ================= */
let ART = null, PLAYER = null, PROG_T = 0;
function destroyArt(){
  if (ART){ try { ART.destroy(); } catch(_){} ART = null; }
}
function sendProgress(stopped){
  if (!PLAYER || !ART) return;
  const v = ART.video || {};
  const ticks = Math.round((ART.currentTime || 0) * 1e7);
  fetch("/api/emby/progress", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id:PLAYER.id, msid:PLAYER.msid, session:PLAYER.session, ticks, stopped: !!stopped, paused: !!(v && v.paused) }) }).catch(() => {});
}
async function openPlayer(id, detailUrl){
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
      autoMini: true,
      backdrop: true,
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
  if (AD_ART){ try { AD_ART.destroy(); } catch(_){} AD_ART = null; }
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
    autoMini: true,
    backdrop: true,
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
  return MDC_ST[st] || ("状态 " + st);
}
function adMdcClass(st){
  st = Number(st);
  if (st === 2) return "vt mdc-ok";
  if (st === -1 || st === -2) return "vt mdc-bad";
  if (st === 0 || st === 1 || st === 3 || st === 4) return "vt mdc-run";
  return "vt mdc-none";
}
function adRenderMdc(){
  const d = ADETAIL, box = $("adMdc"); if (!box) return;
  if (!CAP.mdc || !d){ box.style.display = "none"; return; }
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
  if (st != null) meta.push("状态 " + (MDC_ST[st] || st));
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
    await api("/api/catalog/rescan?item=" + encodeURIComponent(id));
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
async function openAdminDetail(id){
  const m = $("admodal"); if (!m) return;
  const seq = ++AD_DETAIL_SEQ;
  AD_PLAY_SEQ++;
  m.classList.add("show");
  ADETAIL = null; AD_PLAY = null; AD_VER = null; AD_MDC_JOB = null; destroyAdArt(); adStopMdcPoll();
  $("adTitle").textContent = "加载中…"; $("adNow").style.display = "none"; $("adNow").textContent = "";
  $("adBadges").innerHTML = ""; $("adMeta").innerHTML = ""; $("adPlot").textContent = "";
  $("adVersHead").textContent = ""; $("adVers").innerHTML = ""; $("adPath").textContent = "";
  if ($("adMdc")) $("adMdc").style.display = "none";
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
function closeAdminDetail(){
  const m = $("admodal"); if (!m || !m.classList.contains("show")) return;
  AD_DETAIL_SEQ++; AD_PLAY_SEQ++;
  AD_MDC_JOB = null; destroyAdArt(); adStopMdcPoll();
  m.classList.remove("show");
  ADETAIL = null; AD_PLAY = null; AD_VER = null;
}
function closePlayer(){
  const m = $("pmodal"); if (!m || !m.classList.contains("show")) return;
  if (PLAYER) sendProgress(true);
  destroyArt();
  m.classList.remove("show"); PLAYER = null;
}
function bindPlayer(){
  const m = $("pmodal");
  if (m) m.addEventListener("click", e => { if (e.target === m) closePlayer(); });
  if ($("pclose")) $("pclose").onclick = closePlayer;
  const adm = $("admodal");
  if (adm) adm.addEventListener("click", e => { if (e.target === adm) closeAdminDetail(); });
  if ($("adClose")) $("adClose").onclick = closeAdminDetail;
  if ($("adMdcOpen")) $("adMdcOpen").onclick = () => { if (ADETAIL && ADETAIL.mdc_id) openMdcDetail(ADETAIL.mdc_id); };
  if ($("adMdcRestart")) $("adMdcRestart").onclick = adMdcRestart;
  if ($("adMdcAdd")) $("adMdcAdd").onclick = adMdcAdd;
  document.addEventListener("keydown", e => { if (e.key === "Escape"){ closePlayer(); closeMdcDetail(); closeAdminDetail(); } });
}

/* ================= MDCNG detail modal ================= */
let MDC_TASK = null;
const MDC_ST = {2:"已完成","-1":"失败","-2":"已终止",0:"等待",1:"处理中",3:"整理等待",4:"整理中",5:"跳过"};
function closeMdcDetail(){
  const m = $("mdmodal"); if (!m || !m.classList.contains("show")) return;
  m.classList.remove("show"); MDC_TASK = null;
}
function mdcTaskHtml(t){
  const meta = t.metadata || {}, em = (t.parse_result || {}).extra_meta || {}, ir = t.image_result || {};
  const poster = ir.poster ? "/img?p=" + encodeURIComponent(ir.poster) : "";
  const stLabel = MDC_ST[t.status] || ("状态 " + t.status);
  const stCls = t.status === 2 ? "ok" : (t.status === -1 || t.status === -2 ? "bad" : "");
  const res = em.resolution || meta.ResolutionPrefix || "";
  const badges = [stLabel, t.number, meta.Release, meta.Runtime ? meta.Runtime + " 分钟" : "", res,
    em.part ? ("分段 " + em.part) : "", em.is_uncensored ? "无码" : "", em.is_uncensored_leak ? "流出" : "",
    em.is_uncensored_hack ? "破解" : "", em.is_ltx ? "流出(ltx)" : "", em.has_subtitle ? "字幕" : ""].filter(Boolean);
  const kv = (k, v) => v ? `<div class="mdc-kv"><b>${esc(k)}</b>${esc(v)}</div>` : "";
  const tags = (meta.Tags || "").split(",").filter(Boolean).map(x => `<span class="mdc-badge">${esc(x)}</span>`).join("");
  const paths = [
    ["监控目录", t.watch_dir_path || meta.SourcePath],
    ["源文件", t.source_path],
    ["刮削目录", t.target_path],
    ["海报", ir.poster], ["fanart", ir.fanart], ["thumb", ir.thumb],
  ].filter(x => x[1]);
  const time = x => x ? String(x).replace("T", " ").slice(5, 19) : "";
  return `
  <div class="mdc-top">
    <div class="mdc-poster">${poster ? `<img src="${esc(poster)}" alt="">` : ""}</div>
    <div class="mdc-info">
      <div class="mdc-num">${esc(t.number || "")} ${meta.OriginalTitle && meta.OriginalTitle !== t.title ? "" : ""}</div>
      <div class="mdc-title">${esc(t.title || meta.OriginalTitle || "")}</div>
      <div class="mdc-badges">${badges.map(b => `<span class="mdc-badge ${stCls}">${esc(b)}</span>`).join("")}</div>
      ${tags ? `<div class="mdc-badges">${tags}</div>` : ""}
      <div class="mdc-grid">
        ${kv("演员", meta.Actors || t.actors)}
        ${kv("系列", meta.SerialName ? meta.SerialName + "-" + (meta.SerialNumber || "") : "")}
        ${kv("片商", meta.Studio)}
        ${kv("发行商", meta.Publisher)}
        ${kv("导演", meta.Director)}
        ${kv("发行日期", meta.Release)}
        ${kv("时长", meta.Runtime ? meta.Runtime + " 分钟" : "")}
        ${kv("分类", meta.Category || ((t.parse_result || {}).category || {}).JP)}
        ${kv("分辨率", res)}
        ${kv("来源", meta.Source)}
        ${kv("DMM", meta.DMMCid)}
        ${kv("创建", time(t.created_at))}
        ${kv("开始", time(t.started_at))}
        ${kv("结束", time(t.end_at))}
      </div>
    </div>
  </div>
  ${(meta.OriginalPlot || meta.Outline) ? `<div class="mdc-plot">${esc(meta.OriginalPlot || meta.Outline)}</div>` : ""}
  ${t.error_message ? `<div class="mdc-plot" style="color:#e5484d">${esc(t.error_message)}</div>` : ""}
  <div class="mdc-paths">${paths.map(([k, v]) => `<div class="mdc-path"><b>${esc(k)}</b><code>${esc(v)}</code></div>`).join("")}</div>
  <div class="mdc-acts">
    <button data-mact="restart">重试</button>
    <button data-mact="retranslate">重译</button>
    <button data-mact="reorganize">重整理</button>
    <button data-mact="delete" class="del">删除 MDC 记录</button>
  </div>`;
}
async function openMdcDetail(tid){
  const m = $("mdmodal"); if (!m || !tid) return;
  m.classList.add("show");
  $("mdtitle").textContent = "加载中…";
  $("mdbd").innerHTML = '<div class="loading">加载中…</div>';
  $("mdprev").style.visibility = "hidden"; $("mdnext").style.visibility = "hidden";
  try {
    const t = await api("/api/mdc/task?id=" + encodeURIComponent(tid));
    MDC_TASK = t;
    $("mdtitle").textContent = (t.number ? t.number + " · " : "") + (t.title || "");
    $("mdweb").href = `http://${location.hostname}:9208/tasks/${t.id}`;
    $("mdprev").style.visibility = t.prev ? "visible" : "hidden";
    $("mdnext").style.visibility = t.next ? "visible" : "hidden";
    $("mdbd").innerHTML = mdcTaskHtml(t);
    $("mdbd").querySelectorAll("[data-mact]").forEach(b => b.onclick = async () => {
      const act = b.dataset.mact;
      await doAction([Number(t.id)], act, b, b.textContent);
      if (act === "delete"){ closeMdcDetail(); }
      else setTimeout(() => openMdcDetail(t.id), 1200);
    });
  } catch(e){
    $("mdbd").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`;
  }
}
function bindMdcDetail(){
  const m = $("mdmodal"); if (!m) return;
  m.addEventListener("click", e => { if (e.target === m) closeMdcDetail(); });
  if ($("mdclose")) $("mdclose").onclick = closeMdcDetail;
  if ($("mdprev")) $("mdprev").onclick = () => MDC_TASK && MDC_TASK.prev && openMdcDetail(MDC_TASK.prev.id);
  if ($("mdnext")) $("mdnext").onclick = () => MDC_TASK && MDC_TASK.next && openMdcDetail(MDC_TASK.next.id);
}
function diskHtml(d){
  if (d.error) return `<div class="diskrow"><div class="dl"><span>${esc(d.name)}</span><span>${esc(d.error)}</span></div></div>`;
  const pct = d.total ? Math.round(d.used / d.total * 100) : 0;
  return `<div class="diskrow"><div class="dl"><span>${esc(d.name)} · ${esc(d.path)}</span><span>${fmtBytes(d.used)} / ${fmtBytes(d.total)} · 剩余 ${fmtBytes(d.free)}</span></div><div class="bar"><i style="width:${pct}%"></i></div></div>`;
}

/* ================= 刮削记录 ================= */
const STABS = [["all","全部"],["waiting","等待中"],["processing","处理中"],["done","已完成"],["failed","失败"],["aborted","已终止"]];
const FCHIPS = [["all","全部"],["invalid","无效"],["no_poster","无封面"],["no_meta","无源数据"],["error","有错误"]];

function renderTasks(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">MEDIA WORKSPACE</div><div class="h1">刮削记录</div><div class="sub">只读 mdc_ng.db · 任务记录库</div></div>
    <div class="panel filterbar">
      <div class="statusTabs" id="statusTabs"></div>
      <div class="fright">
        <input id="tq" class="search" placeholder="搜索番号 / 标题 / 演员 / 文件路径…" value="${esc(T.q)}">
        <button class="btn" id="viewBtn"></button>
        <button class="btn primary" id="refreshBtn">刷新</button>
      </div>
    </div>
    <div class="statrow" id="statRow"></div>
    <div class="chiprow" id="chipRow"></div>
    <div class="bulkbar" id="bulkBar"></div>
    <div id="listWrap"><div class="loading">加载中…</div></div>
    <div class="pager" id="pager"></div>`;
  $("viewBtn").textContent = T.view === "card" ? "▤ 表格" : "▦ 卡片";
  $("viewBtn").onclick = () => { T.view = T.view === "card" ? "table" : "card"; $("viewBtn").textContent = T.view === "card" ? "▤ 表格" : "▦ 卡片"; renderList(); };
  $("refreshBtn").onclick = () => { loadStats().then(() => { renderStatusTabs(); renderChips(); loadTasks(); }); };
  let timer;
  $("tq").addEventListener("input", e => { clearTimeout(timer); timer = setTimeout(() => { T.q = e.target.value.trim(); T.page = 1; T.selected.clear(); loadTasks(); }, 300); });
  renderStatusTabs(); renderChips(); renderBulk(); loadTasks();
}
function renderStatusTabs(){
  const st = STATS.status || {};
  $("statusTabs").innerHTML = STABS.map(([k, n]) => {
    const v = k === "all" ? STATS.total : st[k];
    return `<div class="stab ${T.status===k?"active":""}" data-k="${k}">${n}${v != null ? " " + fmtNum(v) : ""}</div>`;
  }).join("");
  $("statusTabs").querySelectorAll(".stab").forEach(t => t.onclick = () => { T.status = t.dataset.k; T.page = 1; T.selected.clear(); renderStatusTabs(); loadTasks(); });
  const rs = $("statRow");
  if (rs) rs.innerHTML = [["全部", STATS.total], ["等待", st.waiting], ["处理中", st.processing], ["已完成", st.done], ["失败", st.failed], ["已终止", st.aborted]]
    .map(([l, v]) => `<div class="si">${l}<b>${fmtNum(v)}</b></div>`).join("");
}
function renderChips(){
  const ms = STATS.missing || {};
  $("chipRow").innerHTML = FCHIPS.map(([k, n]) => {
    const v = k === "all" ? STATS.total : ms[k];
    return `<div class="chip ${T.filter===k?"active":""}" data-k="${k}">${n}<b>${v != null ? fmtNum(v) : "…"}</b></div>`;
  }).join("");
  $("chipRow").querySelectorAll(".chip").forEach(x => x.onclick = () => { T.filter = x.dataset.k; T.page = 1; T.selected.clear(); renderChips(); loadTasks(); });
}
function renderBulk(){
  const n = T.selected.size;
  const bar = $("bulkBar"); if (!bar) return;
  bar.innerHTML = `<span>已选择 <b>${n}</b> 条记录</span>
    <button class="btn sm" id="selAll" ${T.total ? "" : "disabled"}>全选全部 (${fmtNum(T.total)})</button>
    <button class="btn sm" id="selPage" ${T.items.length ? "" : "disabled"}>全选本页 (${T.items.length})</button>
    ${n ? '<button class="btn sm" id="selClear">清除选择</button>' : ""}
    <div class="bacts">
      <button class="btn sm" data-bact="stop" ${n?"":"disabled"}>停止</button>
      <button class="btn sm" data-bact="restart" ${n?"":"disabled"}>重新刮削</button>
      <button class="btn sm" data-bact="retranslate" ${n?"":"disabled"}>重译</button>
      <button class="btn sm" data-bact="reorganize" ${n?"":"disabled"}>重整理</button>
      <button class="btn sm danger" data-bact="delete" ${n?"":"disabled"}>删除</button>
    </div>`;
  $("selPage").onclick = () => { T.items.forEach(it => T.selected.add(it.id)); renderList(); renderBulk(); };
  $("selAll").onclick = async () => {
    try {
      const p = new URLSearchParams({ status:T.status, filter:T.filter, q:T.q, limit:200 });
      const d = await api("/api/ids?" + p);
      T.selected = new Set(d.ids);
      if (d.total > d.ids.length) toast(`共 ${fmtNum(d.total)} 条，接口单次上限 ${d.ids.length} 条，已选前 ${d.ids.length} 条`);
      renderList(); renderBulk();
    } catch(e){ toast("全选失败：" + e.message, true); }
  };
  const sc = $("selClear"); if (sc) sc.onclick = () => { T.selected.clear(); renderList(); renderBulk(); };
  bar.querySelectorAll("[data-bact]").forEach(b => b.onclick = () => doAction([...T.selected], b.dataset.bact, b, b.textContent));
}
function brk(p){ return esc(p).replace(/\//g, "/<wbr>"); }
function versionChips(it){
  const v = it.version || {};
  const out = [];
  if (v.resolution) out.push(`<span class="vt res">${esc(v.resolution)}</span>`);
  if (v.uncensored) out.push('<span class="vt unc">无码</span>');
  if (v.hack) out.push('<span class="vt hack">破解</span>');
  if (v.leak) out.push('<span class="vt leak">流出</span>');
  if (v.censored) out.push('<span class="vt cen">有码</span>');
  if (v.subtitle) out.push('<span class="vt sub">中字</span>');
  if (v.ltx) out.push('<span class="vt ltx">LTX</span>');
  if (v.part) out.push(`<span class="vt">${esc(v.part)}</span>`);
  return out.join("");
}
function cardHtml(it){
  const img = it.poster ? `<img src="/img?p=${encodeURIComponent(it.poster)}" loading="lazy" onerror="this.remove()">` : "无封面";
  const sel = T.selected.has(it.id);
  const badges = `${it.error ? '<span class="badge errb">错误</span>' : ''}${it.subtitle ? '<span class="badge sub">字幕</span>' : ''}${it.ltx ? '<span class="badge ltx">LTX</span>' : ''}`;
  const err = it.error ? `<div class="err" title="${esc(it.error)}">${esc(it.error)}</div>` : "";
  return `<div class="card ${sel?"sel":""}" data-id="${it.id}">
    <div class="thumb">
      <input type="checkbox" class="cardchk" data-id="${it.id}" ${sel?"checked":""}>
      ${img}${badges}
    </div>
    <div class="body">
      <div class="num" title="${esc(it.number)}">${esc(it.number || "(无番号)")}</div>
      <div class="chips">${versionChips(it)}${it.category ? `<span class="tag">${esc(it.category)}</span>` : ""}</div>
      <div class="line" title="${esc(it.title)}">标题：${esc(it.title || "（无标题）")}</div>
      <div class="line">演员：${esc(it.actors || "—")}</div>
      ${it.series ? `<div class="line" title="${esc(it.series)}">系列：${esc(it.series)}</div>` : ""}
      <div class="line wrap" title="${esc(it.watch_dir)}"><span class="pl">监控：</span>${brk(it.watch_dir || "—")}</div>
      <div class="line wrap" title="${esc(it.scrape_dir)}"><span class="pl">刮削：</span>${brk(it.scrape_dir || "—")}</div>
      <div class="line wrap" title="${esc(it.strm_dir)}"><span class="pl">STRM：</span>${brk(it.strm_dir || "—")}</div>
      <div class="line wrap" title="${esc(it.file)}"><span class="pl">文件：</span>${brk(it.file)}</div>
      ${err}
      <div class="status"><span class="dot ${statusClass(it.status)}"></span>${esc(it.status_text)} · ${esc(it.trigger_text)} · ${esc(it.link_text)}${it.duration != null ? " · " + fmtDur(it.duration) : ""}</div>
      <div class="acts">
        <button data-act="restart" title="重新刮削">重试</button>
        <button data-act="retranslate" title="重新翻译">重译</button>
        <button data-act="reorganize" title="重新整理">重整理</button>
        <button data-act="delete" class="del" title="从 MDC 数据库删除这条记录（不删文件）">删除</button>
      </div>
    </div>
  </div>`;
}
function tableHtml(){
  const rows = T.items.map(it => {
    const sel = T.selected.has(it.id);
    return `<tr data-id="${it.id}" class="${sel?"sel":""}">
      <td><input type="checkbox" class="rowchk" data-id="${it.id}" ${sel?"checked":""}></td>
      <td class="numc">${esc(it.number || "—")}</td>
      <td><div class="chips">${versionChips(it)}</div></td>
      <td class="cut" title="${esc(it.title)}">${esc(it.title || "（无标题）")}${it.error ? `<div class="err" title="${esc(it.error)}">${esc(it.error)}</div>` : ""}</td>
      <td class="cut" title="${esc(it.actors)}">${esc(it.actors || "—")}</td>
      <td class="cut" title="${esc(it.series)}">${esc(it.series || "")}</td>
      <td class="cut dcell" title="监控：${esc(it.watch_dir)}&#10;刮削：${esc(it.scrape_dir)}&#10;STRM：${esc(it.strm_dir)}">
        <div>监控：${esc(it.watch_dir || "—")}</div>
        <div>刮削：${esc(it.scrape_dir || "—")}</div>
        <div>STRM：${esc(it.strm_dir || "—")}</div>
      </td>
      <td style="white-space:nowrap"><span class="dot ${statusClass(it.status)}" style="display:inline-block;margin-right:5px"></span>${esc(it.status_text)}</td>
      <td>${fmtDur(it.duration)}</td>
      <td><div class="tacts">
        <button class="btn sm" data-act="restart">重试</button>
        <button class="btn sm" data-act="retranslate">重译</button>
        <button class="btn sm" data-act="reorganize">重整理</button>
        <button class="btn sm danger" data-act="delete">删除</button>
      </div></td></tr>`;
  }).join("");
  return `<div class="tblwrap"><table class="tbl">
    <thead><tr><th><input type="checkbox" id="chkPage"></th><th>番号</th><th>版本</th><th>标题</th><th>演员</th><th>系列</th><th>监控 / 刮削 / STRM 目录</th><th>状态</th><th>耗时</th><th>操作</th></tr></thead>
    <tbody>${rows}</tbody></table></div>`;
}
function renderList(){
  const wrap = $("listWrap"); if (!wrap) return;
  if (!T.items.length){ wrap.innerHTML = '<div class="empty">没有匹配的记录</div>'; return; }
  if (T.view === "card"){
    wrap.innerHTML = `<div class="grid">${T.items.map(cardHtml).join("")}</div>`;
    wrap.querySelectorAll(".card").forEach(c => c.onclick = e => {
      if (e.target.closest("button,input")) return;
      openMdcDetail(c.dataset.id);
    });
    wrap.querySelectorAll(".cardchk").forEach(ch => ch.onchange = () => { const id = Number(ch.dataset.id); ch.checked ? T.selected.add(id) : T.selected.delete(id); ch.closest(".card").classList.toggle("sel", ch.checked); renderBulk(); });
    wrap.querySelectorAll(".acts button").forEach(b => b.onclick = e => { e.stopPropagation(); doAction([Number(b.closest(".card").dataset.id)], b.dataset.act, b, b.textContent); });
  } else {
    wrap.innerHTML = tableHtml();
    const cp = $("chkPage");
    cp.checked = T.items.length > 0 && T.items.every(it => T.selected.has(it.id));
    cp.onchange = () => { T.items.forEach(it => cp.checked ? T.selected.add(it.id) : T.selected.delete(it.id)); renderList(); renderBulk(); };
    wrap.querySelectorAll(".rowchk").forEach(ch => ch.onchange = () => { const id = Number(ch.dataset.id); ch.checked ? T.selected.add(id) : T.selected.delete(id); renderBulk(); });
    wrap.querySelectorAll("tr[data-id]").forEach(tr => tr.ondblclick = e => { if (e.target.closest("button,input")) return; openMdcDetail(tr.dataset.id); });
    wrap.querySelectorAll(".tacts button").forEach(b => b.onclick = e => { e.stopPropagation(); doAction([Number(b.closest("tr").dataset.id)], b.dataset.act, b, b.textContent); });
  }
}
function renderPager(){
  const pg = $("pager"); if (!pg) return;
  const pages = Math.max(1, Math.ceil(T.total / T.size));
  pg.innerHTML = `<button class="btn" id="prev" ${T.page<=1?"disabled":""}>上一页</button><span>${T.page} / ${pages} · 共 ${fmtNum(T.total)} 条</span><button class="btn" id="next" ${T.page>=pages?"disabled":""}>下一页</button>`;
  $("prev").onclick = () => { if (T.page > 1){ T.page--; loadTasks(); window.scrollTo(0,0); } };
  $("next").onclick = () => { if (T.page < pages){ T.page++; loadTasks(); window.scrollTo(0,0); } };
}
async function loadTasks(){
  const p = new URLSearchParams({ status:T.status, filter:T.filter, q:T.q, page:T.page, size:T.size });
  try {
    const d = await api("/api/tasks?" + p);
    T.items = d.items; T.total = d.total;
    renderList(); renderBulk(); renderPager();
  } catch(e){ $("listWrap").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; }
}

/* ================= 演员管理 ================= */
async function renderActresses(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">MEDIA WORKSPACE</div><div class="h1">演员管理</div><div class="sub" id="asub">演员档案 · 只读 mdc_ng.db</div></div>
    <div class="panel filterbar">
      <div class="fright" style="margin-left:0">
        <input id="aq" class="search" placeholder="搜索演员名 / 别名…" value="${esc(A.q)}">
        <button class="btn primary" id="abtn">搜索</button>
      </div>
    </div>
    <div id="alist"><div class="loading">加载中…</div></div>
    <div class="pager" id="apager"></div>`;
  const go = () => { A.page = 1; loadActresses(); };
  $("abtn").onclick = go;
  $("aq").onkeydown = e => { if (e.key === "Enter") go(); };
  loadActresses();
}
async function loadActresses(){
  const p = new URLSearchParams({ q:A.q, page:A.page, size:A.size });
  try {
    const d = await api("/api/actresses?" + p);
    $("asub").textContent = `演员档案 · 共 ${fmtNum(d.total)} 位（按作品数排序）`;
    $("alist").innerHTML = d.items.length ? `<div class="agrid">${d.items.map(a => `
      <div class="acard" data-name="${esc(a.name)}">
        <div class="av">${a.avatar ? `<img src="${a.avatar}" loading="lazy" onerror="this.parentNode.textContent='${esc((a.name||"?").slice(0,1))}'">` : esc((a.name || "?").slice(0,1))}</div>
        <div class="an" title="${esc(a.name)}">${esc(a.name)}</div>
        <div class="aw">作品 ${fmtNum(a.work_count)}</div>
      </div>`).join("")}</div>` : '<div class="empty">没有匹配的演员</div>';
    $("alist").querySelectorAll(".acard").forEach(x => x.onclick = () => window.open(`http://${location.hostname}:9208/persons?q=${encodeURIComponent(x.dataset.name)}`, "_blank"));
    const pages = Math.max(1, Math.ceil(d.total / d.size));
    $("apager").innerHTML = `<button class="btn" id="aprev" ${d.page<=1?"disabled":""}>上一页</button><span>${d.page} / ${pages}</span><button class="btn" id="anext" ${d.page>=pages?"disabled":""}>下一页</button>`;
    $("aprev").onclick = () => { if (A.page > 1){ A.page--; loadActresses(); } };
    $("anext").onclick = () => { if (A.page < pages){ A.page++; loadActresses(); } };
  } catch(e){ $("alist").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; }
}

/* ================= 数据源 ================= */
async function renderData(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">数据源</div><div class="sub">存储挂载 · 路径映射 · 数据库</div></div><div class="loading">加载中…</div>`;
  let d;
  try { d = await api("/api/config"); CFG = d; renderTopDisk(); } catch(e){ c.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; return; }
  const db = d.db || {};
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">数据源</div><div class="sub">存储挂载 · 路径映射 · 数据库</div></div>
    <div class="panel"><h3>存储空间</h3>${(d.disks||[]).map(diskHtml).join("")}</div>
    <div class="panel"><h3>容器路径 → 宿主路径</h3>
      <table class="tbl"><thead><tr><th>容器内</th><th>宿主</th></tr></thead><tbody>
      ${(d.path_map||[]).map(m => `<tr><td><code>${esc(m.container)}</code></td><td><code>${esc(m.host)}</code></td></tr>`).join("")}
      </tbody></table></div>
    <div class="panel"><h3>数据库 mdc_ng.db</h3>
      <div class="statrow" style="padding-bottom:0">
        <div class="si">文件大小<b>${fmtBytes(db.size)}</b></div>
        ${Object.entries(db.counts||{}).map(([k,v]) => `<div class="si">${esc(k)}<b>${fmtNum(v)}</b></div>`).join("")}
      </div></div>`;
}

/* ================= 设置 ================= */
const CFG_NAMES = {common:"通用", watermark:"水印", parser:"解析", naming:"命名", download:"下载", metadata:"元数据", provider:"数据源 Provider", nfo:"NFO", proxy:"代理", actress:"演员", system:"系统", webhook:"Webhook", wash:"洗版"};
function featPanelHtml(f){
  const det = f.mdc_detected || {};
  const srcTxt = {auto:"自动检测", config:"配置文件", env:"环境变量 MMA_MDC"}[f.mdc_source] || f.mdc_source;
  return `<div class="panel" id="featPanel">
    <h3>功能开关</h3>
    <div class="kv">
      <div class="k"><b>MDCNG 刮削集成</b>：<span style="color:${f.mdc ? "#30a46c" : "#e5484d"};font-weight:700">${f.mdc ? "已开启" : "已关闭"}</span> <span style="color:var(--dim)">· ${esc(srcTxt)} · ${esc(f.mdc_reason || "")}</span></div>
      <div class="k"><b>实时监控</b>：<span style="color:${f.watch_enabled ? "#30a46c" : "#e5484d"};font-weight:700">${f.watch_enabled ? "运行中" : "未运行"}</span> <span style="color:var(--dim)">· 监听媒体库目录变化，自动增量索引</span></div>
      <div class="k"><b>自动检测</b>：mdc_ng.db ${det.db ? "可读" : "未找到"} · MDC 后端 9207 ${det.api ? "可达" : "不可达"}</div>
      <div class="k"><b>Emby</b>：${f.emby ? "已检测到" : "未检测到"} <span style="color:var(--dim)">· 配置文件 ${esc(f.config_file || "")}</span></div>
    </div>
    <div style="display:flex;gap:8px;margin-top:10px;flex-wrap:wrap">
      <button class="btn primary" id="featOn">开启 MDCNG</button>
      <button class="btn" id="featOff">关闭 MDCNG</button>
      <button class="btn" id="featAuto">恢复自动检测</button>
      <button class="btn" id="featRedetect">重新检测</button>
      <button class="btn primary" id="watchOn">开启实时监控</button>
      <button class="btn" id="watchOff">关闭实时监控</button>
    </div>
    ${f.mdc_source === "env" ? '<div class="sub" style="margin-top:8px">当前由环境变量 MMA_MDC 控制，界面开关会写入配置文件但会被环境变量覆盖。</div>' : ""}
  </div>`;
}

function mdcPanelHtml(n){
  return `<div class="panel" id="mdcPanel">
    <h3>MDCNG 连接</h3>
    <div class="sub" style="margin-bottom:10px">后台 MDCNG 页面直接读 mdc_ng.db；刮削/重刮/日志跳转走 MDC API。容器部署时这些路径需要挂载进容器。</div>
    <div class="kv">
      <div class="k"><b>MDC API</b>：<input id="mdcApi" class="search" style="width:380px;max-width:100%" value="${esc(n.mdc_api || "")}" placeholder="http://172.21.0.2:9207"></div>
      <div class="k"><b>mdc_ng.db</b>：<input id="mdcDb" class="search" style="width:480px;max-width:100%" value="${esc(n.mdc_db || "")}"></div>
      <div class="k"><b>config.json</b>：<input id="mdcConfig" class="search" style="width:480px;max-width:100%" value="${esc(n.mdc_config || "")}"></div>
      <div class="k"><b>演员图片目录</b>：<input id="mdcPhotos" class="search" style="width:480px;max-width:100%" value="${esc(n.actor_photos || "")}"></div>
    </div>
    <div style="margin-top:10px"><button class="btn primary" id="mdcSave">保存 MDCNG 连接</button></div>
  </div>`;
}

function pathPanelHtml(n){
  const pm = String(n.path_map || "").split(";").map(x => x.trim()).filter(Boolean).join("\n");
  return `<div class="panel" id="pathPanel">
    <h3>路径映射</h3>
    <div class="sub" style="margin-bottom:10px">每行一条：<code>容器内路径=实际路径</code>。例如挂载 <code>/媒体库</code> 时填 <code>/av1/=/媒体库/</code>；前台媒体库路径写 <code>/av1/电影</code> 即可。保存后即时生效，无需重启。</div>
    <textarea id="pmText" class="search" rows="4" style="width:100%;max-width:760px;font-family:ui-monospace,Menlo,Consolas,monospace;line-height:1.6;resize:vertical" placeholder="/av1/=/media/115/">${esc(pm)}</textarea>
    <div class="sub" style="margin:12px 0 6px">存储空间（顶栏显示）：<code>名称=路径</code>，分号分隔。例如 <code>媒体库=/media/115</code></div>
    <input id="pmDisks" class="search" style="width:100%;max-width:760px" value="${esc(n.disks || "")}" placeholder="媒体库=/media/115">
    <div style="margin-top:10px"><button class="btn primary" id="pmSave">保存路径映射</button></div>
  </div>`;
}

function libCardPanelHtml(n){
  const fields = String(n.lib_card_fields == null ? "num,title,date" : n.lib_card_fields).split(",").map(x => x.trim()).filter(Boolean);
  const has = k => fields.includes(k);
  return `<div class="panel" id="libCardPanel">
    <h3>库页卡片显示</h3>
    <div class="sub" style="margin-bottom:10px">前台媒体库详情页（Emby 卡片风格）显示的字段；修改后刷新前台页面生效。</div>
    <div class="kv">
      <div class="k"><label><input type="checkbox" id="lcNum" ${has("num")?"checked":""}> 番号</label> &nbsp; <label><input type="checkbox" id="lcTitle" ${has("title")?"checked":""}> 标题</label> &nbsp; <label><input type="checkbox" id="lcDate" ${has("date")?"checked":""}> 发行日期</label></div>
    </div>
    <div style="margin-top:10px"><button class="btn primary" id="lcSave">保存卡片显示</button></div>
  </div>`;
}
function notifyPanelHtml(n){
  const en = ["1","true","on"].includes(String(n.notify_enabled||"").toLowerCase());
  const poster = String(n.notify_send_poster||"1").toLowerCase() !== "0";
  const evNew = String(n.notify_new_item||"1").toLowerCase() !== "0";
  const evEp = String(n.notify_new_episode||"1").toLowerCase() !== "0";
  const tokenSet = !!n.tg_token_set;
  return `<div class="panel" id="notifyPanel">
    <h3>入库通知（Telegram）</h3>
    <div class="sub" style="margin-bottom:10px">通知只由后端发送；新增条目 / 新增集数触发。可复用现有 Emby 通知的 TG 机器人配置。</div>
    <div class="kv">
      <div class="k"><label><input type="checkbox" id="nEnabled" ${en?"checked":""}> 启用 TG 通知</label></div>
      <div class="k"><b>TG Token</b>：<input id="nToken" class="search" type="password" style="width:420px;max-width:100%" placeholder="${tokenSet?"已保存，留空不改":"粘贴 Bot Token"}"></div>
      <div class="k"><b>Chat ID</b>：<input id="nChat" class="search" style="width:260px" value="${esc(n.tg_chat_id||"")}" placeholder="-100..."></div>
      <div class="k"><b>代理</b>：<input id="nProxy" class="search" style="width:320px" value="${esc(n.tg_proxy||"")}" placeholder="http://127.0.0.1:7890"></div>
      <div class="k"><b>API 地址</b>：<input id="nApi" class="search" style="width:320px" value="${esc(n.tg_api_base||"")}" placeholder="https://api.telegram.org"></div>
      <div class="k"><label><input type="checkbox" id="nPoster" ${poster?"checked":""}> 发送海报（失败自动回退纯文本）</label></div>
      <div class="k"><label><input type="checkbox" id="nEvNew" ${evNew?"checked":""}> 新入库</label> &nbsp; <label><input type="checkbox" id="nEvEp" ${evEp?"checked":""}> 新增集 / 新版本</label></div>
    </div>
    <div style="display:flex;gap:8px;margin-top:10px;flex-wrap:wrap">
      <button class="btn primary" id="nSave">保存通知设置</button>
      <button class="btn" id="nTest">发送测试消息</button>
      <button class="btn" id="nImport">从现有 Emby 通知导入</button>
      <button class="btn" id="nLogBtn">刷新发送记录</button>
    </div>
    <div id="nLog" class="sub" style="margin-top:10px;white-space:pre-wrap"></div>
  </div>`;
}
function wireNotify(){
  if (!$("notifyPanel")) return;
  const loadLog = async () => {
    try {
      const d = await api("/api/notify/log");
      const rows = (d.items||[]).slice(0,8).map(x => `${x.ok?"✅":"❌"} ${new Date((x.created_at||0)*1000).toLocaleString()} ${x.event} ${x.title||""}${x.error?" · "+x.error:""}`);
      $("nLog").textContent = rows.length ? rows.join("\n") : "暂无发送记录";
    } catch(e){ $("nLog").textContent = "记录加载失败：" + e.message; }
  };
  $("nSave").onclick = async () => {
    const body = {
      notify_enabled: $("nEnabled").checked ? "1" : "0",
      tg_chat_id: $("nChat").value.trim(),
      tg_proxy: $("nProxy").value.trim(),
      tg_api_base: $("nApi").value.trim(),
      notify_send_poster: $("nPoster").checked ? "1" : "0",
      notify_new_item: $("nEvNew").checked ? "1" : "0",
      notify_new_episode: $("nEvEp").checked ? "1" : "0",
    };
    const tok = $("nToken").value.trim();
    if (tok) body.tg_token = tok;
    try {
      await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify(body) });
      toast("通知设置已保存"); renderSettings();
    } catch(e){ toast("保存失败：" + e.message, true); }
  };
  $("nTest").onclick = async () => {
    try {
      const r = await api("/api/notify/test", { method:"POST", headers:{"Content-Type":"application/json"}, body:"{}" });
      toast(r.ok ? "测试消息已发送" : "发送失败：" + (r.error||"未知错误"), !r.ok);
      loadLog();
    } catch(e){ toast("测试失败：" + e.message, true); }
  };
  $("nImport").onclick = async () => {
    try {
      const r = await api("/api/notify/import-emby", { method:"POST", headers:{"Content-Type":"application/json"}, body:"{}" });
      if (r.ok){ toast("已导入 TG Token / Chat ID"); renderSettings(); }
      else toast("导入失败：" + (r.error||"未知错误"), true);
    } catch(e){ toast("导入失败：" + e.message, true); }
  };
  $("nLogBtn").onclick = loadLog;
  loadLog();
}

async function renderSettings(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">设置</div><div class="sub">功能开关 · 媒体库管理</div></div><div class="loading">加载中…</div>`;
  let f;
  try { f = await api("/api/capabilities"); } catch(e){ f = { mdc: !!CAP.mdc, mdc_source: "auto", mdc_detected: {}, mdc_reason: "", config_file: "" }; }
  let n = {};
  try { n = await api("/api/system-config"); } catch(e){ n = {}; }
  await ensureLibs();
  const wireFeat = () => {
    const post = async (body) => {
      try {
        const r = await api("/api/features", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify(body) });
        CAP.mdc = !!r.mdc; applyCapabilities();
        toast(r.mdc ? "MDCNG 集成已开启" : "MDCNG 集成已关闭");
        STATS = await api("/api/stats").catch(() => STATS);
        if (!r.mdc && MDC_PAGES.includes(currentPage())) location.hash = "#/overview";
        renderSettings();
      } catch(e){ toast("操作失败：" + e.message, true); }
    };
    if ($("featOn")) $("featOn").onclick = () => post({ mdc: true });
    if ($("featOff")) $("featOff").onclick = () => post({ mdc: false });
    if ($("featAuto")) $("featAuto").onclick = () => post({ mdc: null });
    if ($("featRedetect")) $("featRedetect").onclick = () => post({});
    const postWatch = async (enabled) => {
      try {
        await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ catalog_watch: enabled ? "1" : "0" }) });
        toast(enabled ? "实时监控已开启" : "实时监控已关闭");
        renderSettings();
      } catch(e){ toast("操作失败：" + e.message, true); }
    };
    if ($("watchOn")) $("watchOn").onclick = () => postWatch(true);
    if ($("watchOff")) $("watchOff").onclick = () => postWatch(false);
  };
  const wireMdc = () => {
    if (!$("mdcSave")) return;
    $("mdcSave").onclick = async () => {
      try {
        await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({
          mdc_api: $("mdcApi").value.trim(),
          mdc_db: $("mdcDb").value.trim(),
          mdc_config: $("mdcConfig").value.trim(),
          actor_photos: $("mdcPhotos").value.trim(),
        })});
        const r = await api("/api/features", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({}) });
        CAP.mdc = !!r.mdc; applyCapabilities();
        toast("MDCNG 连接已保存");
        renderSettings();
      } catch(e){ toast("保存失败：" + e.message, true); }
    };
  };
  const wireLibCard = () => {
    if (!$("lcSave")) return;
    $("lcSave").onclick = async () => {
      const fields = [["num","lcNum"],["title","lcTitle"],["date","lcDate"]].filter(([k,id]) => $(id) && $(id).checked).map(([k]) => k).join(",");
      try {
        await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ lib_card_fields: fields }) });
        toast("卡片显示设置已保存");
        renderSettings();
      } catch(e){ toast("保存失败：" + e.message, true); }
    };
  };
  const wirePath = () => {
    if (!$("pmSave")) return;
    $("pmSave").onclick = async () => {
      const lines = $("pmText").value.split(/\r?\n/).map(x => x.trim()).filter(Boolean);
      for (const line of lines) {
        if (!line.includes("=") || !line.split("=")[0].trim() || !line.split("=").slice(1).join("=").trim()) {
          toast("路径映射格式错误：" + line + "（应为 容器内路径=实际路径）", true);
          return;
        }
      }
      try {
        await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({
          path_map: lines.join(";"),
          disks: $("pmDisks").value.trim(),
        }) });
        toast("路径映射已保存");
        renderSettings();
      } catch(e){ toast("保存失败：" + e.message, true); }
    };
  };
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">设置</div><div class="sub">功能开关 · 实时监控 · 路径映射 · MDCNG 连接 · 媒体库管理 · 通知设置 · 卡片显示</div></div>` +
    featPanelHtml(f) + pathPanelHtml(n) + mdcPanelHtml(n) + libCardPanelHtml(n) + notifyPanelHtml(n) + libManagerHtml();
  wireFeat(); wirePath(); wireMdc(); wireLibCard(); wireNotify(); wireLibManager();
}

/* ================= 浏览记录 ================= */
async function renderHistory(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">WATCH HISTORY</div><div class="h1">浏览记录</div><div class="sub">播放历史 · 最近播放 · 观看进度</div></div>
    <div class="tiles" id="htiles"><div class="loading" style="grid-column:1/-1">加载中…</div></div>
    <div class="panel" id="hlist"><div class="loading">加载中…</div></div>`;
  try {
    const d = await api("/api/play/history?limit=100");
    const items = d.items || [];
    const tile = (v, l) => `<div class="tile"><div class="tv">${fmtNum(v)}</div><div class="tl">${l}</div></div>`;
    $("htiles").innerHTML = tile(d.total || 0, "浏览过的影片") + tile(d.today || 0, "今日播放") +
      tile(items.filter(x => x.last_event !== "stop" && x.position_ms > 0).length, "进行中");
    if (!items.length){ $("hlist").innerHTML = '<div class="empty">暂无浏览记录，前台播放一部影片后会出现在这里</div>'; return; }
    $("hlist").innerHTML = `<div class="tblwrap"><table class="tbl">
      <thead><tr><th style="width:64px">封面</th><th>影片</th><th>媒体库</th><th>进度</th><th>状态</th><th>最近播放</th><th>次数</th></tr></thead>
      <tbody>${items.map(x => {
        const secs = Math.round((x.position_ms || 0) / 1000);
        const pos = secs > 0 ? `${String(Math.floor(secs / 60)).padStart(2,"0")}:${String(secs % 60).padStart(2,"0")}` : "—";
        const st = x.last_event === "stop" ? '<span class="tag">已结束</span>' : (x.position_ms > 0 ? '<span class="tag">播放中</span>' : "—");
        const ts = x.last_played_at ? new Date(x.last_played_at * 1000).toLocaleString("zh-CN", { month:"2-digit", day:"2-digit", hour:"2-digit", minute:"2-digit", hour12:false }) : "—";
        return `<tr>
          <td><img src="${esc(x.poster)}" alt="" loading="lazy" style="width:44px;height:62px;object-fit:cover;border-radius:5px;background:var(--fill)"></td>
          <td><a href="/#/movie/${encodeURIComponent(x.id)}" target="_blank" rel="noopener" style="color:var(--text);text-decoration:none"><b>${esc(x.num || "")}</b> ${esc(x.name || "")}</a></td>
          <td>${esc(x.lib || "")}</td>
          <td class="mono">${pos}</td>
          <td>${st}</td>
          <td>${esc(ts)}</td>
          <td class="mono">${x.play_count || 1}</td>
        </tr>`;
      }).join("")}</tbody></table></div>`;
  } catch(e) {
    $("hlist").innerHTML = `<div class="empty">加载失败：${esc(e.message || e)}</div>`;
  }
}

/* ================= 日志 ================= */
async function renderLogs(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">日志</div><div class="sub">mdc_ng.db · log 表（最新在前）</div></div>
    <div class="panel filterbar">
      <div class="statusTabs" id="lvlTabs"></div>
      <div class="fright">
        <input id="ltid" class="search" style="width:160px" placeholder="按任务 ID 过滤" value="${esc(L.tid)}">
        <button class="btn primary" id="lbtn">查询</button>
      </div>
    </div>
    <div id="llist"><div class="loading">加载中…</div></div>
    <div class="pager" id="lpager"></div>`;
  const tabs = [["all","全部"],["Error","Error"],["Warn","Warn"],["Info","Info"]];
  $("lvlTabs").innerHTML = tabs.map(([k, n]) => `<div class="stab ${L.level===k?"active":""}" data-k="${k}">${n}</div>`).join("");
  $("lvlTabs").querySelectorAll(".stab").forEach(t => t.onclick = () => { L.level = t.dataset.k; L.page = 1; $("lvlTabs").querySelectorAll(".stab").forEach(x => x.classList.toggle("active", x.dataset.k === L.level)); loadLogs(); });
  $("lbtn").onclick = () => { L.tid = $("ltid").value.trim(); L.page = 1; loadLogs(); };
  $("ltid").onkeydown = e => { if (e.key === "Enter") $("lbtn").click(); };
  loadLogs();
}
async function loadLogs(){
  const p = new URLSearchParams({ level:L.level, task_id:L.tid, page:L.page, size:L.size });
  try {
    const d = await api("/api/logs?" + p);
    $("llist").innerHTML = d.items.length ? `<div class="tblwrap"><table class="tbl">
      <thead><tr><th>任务</th><th>阶段</th><th>级别</th><th>内容</th></tr></thead>
      <tbody>${d.items.map(x => `<tr>
        <td><a href="http://${location.hostname}:9208/tasks/${x.task_id}" target="_blank" style="color:var(--accent);text-decoration:none">#${x.task_id}</a></td>
        <td>${x.stage}</td>
        <td><span style="color:${x.level==="Error"?"var(--bad)":x.level==="Warn"?"var(--warn)":"var(--dim)"};font-weight:600">${esc(x.level)}</span></td>
        <td style="word-break:break-all">${esc(x.message)}</td></tr>`).join("")}</tbody></table></div>` : '<div class="empty">没有日志</div>';
    $("lpager").innerHTML = `<button class="btn" id="lprev" ${d.page<=1?"disabled":""}>上一页</button><span>第 ${d.page} 页</span><button class="btn" id="lnext" ${d.has_more?"":"disabled"}>下一页</button>`;
    $("lprev").onclick = () => { if (L.page > 1){ L.page--; loadLogs(); } };
    $("lnext").onclick = () => { if (d.has_more){ L.page++; loadLogs(); } };
  } catch(e){ $("llist").innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; }
}

/* ================= Emby 媒体库（仅 JAV 27 库） ================= */
const E = { lib:"", filter:"all", q:"", page:1, size:24, items:[], total:0 };
const ETABS = [["all","全部"],["any","全部缺失"],["overview","无源数据"],["poster","无海报"]];
let EOV = null;
const ELIB_CACHE = new Map();
let ELIB_REQ = 0, ELIB_CTL = null;

async function renderEmby(){
  const c = $("content");
  c.innerHTML = `
    <div class="pagehead"><div class="eyebrow">MEDIA LIBRARY</div><div class="h1">MMA 媒体库</div><div class="sub">对接 <b id="elibcnt">—</b> 个库（设置 → 媒体库管理里自定义）· 读取 MMA 自己的索引库 mma_catalog.db · 不依赖 Emby</div></div>
    <div class="tiles" id="embyTiles"><div class="loading" style="grid-column:1/-1">加载中…</div></div>
    <div class="panel" id="watchPanel" style="margin-bottom:14px"><div class="loading">监控状态加载中…</div></div>
    <div class="panel filterbar">
      <div class="statusTabs" id="etabs"></div>
      <div class="fright">
        <select class="sel" id="elib"></select>
        <input id="eq" class="search" placeholder="搜索番号 / 名称 / 路径…" value="${esc(E.q)}">
        <button class="btn" id="elibmgr">库管理</button>
        <button class="btn primary" id="erefresh">刷新</button>
      </div>
    </div>
    <div class="panel" id="libmgrPanel" style="display:none"></div>
    <div class="elibrow" id="elibrow"></div>
    <div id="elistWrap"><div class="loading">加载中…</div></div>
    <div class="pager" id="epager"></div>`;
  $("etabs").innerHTML = ETABS.map(([k, n]) => `<div class="stab ${E.filter===k?"active":""}" data-k="${k}">${n}</div>`).join("");
  $("etabs").querySelectorAll(".stab").forEach(t => t.onclick = () => { E.filter = t.dataset.k; E.page = 1; $("etabs").querySelectorAll(".stab").forEach(x => x.classList.toggle("active", x.dataset.k === E.filter)); loadEmby(); });
  $("elib").onchange = e => { E.lib = e.target.value; E.page = 1; syncEmbyLibActive(); loadEmby(); };
  let timer;
  $("eq").addEventListener("input", e => { clearTimeout(timer); timer = setTimeout(() => { E.q = e.target.value.trim(); E.page = 1; loadEmby(); }, 300); });
  $("erefresh").onclick = () => { EOV = null; ELIB_CACHE.clear(); loadEmbyOverview(true).then(renderEmbyTiles); loadEmby(); loadWatchStatus(); };
  await ensureLibs();
  if ($("elibcnt")) $("elibcnt").textContent = (LIBS.libraries || []).length;
  if ($("elibmgr")) $("elibmgr").onclick = () => {
    const mp = $("libmgrPanel");
    if (!mp) return;
    if (mp.style.display !== "none"){ mp.style.display = "none"; return; }
    const em = (LIBS.libraries || []);
    mp.innerHTML = `<h3>对接库管理 <span style="color:var(--dim2);font-weight:400">· 勾选要在 Emby 媒体库页显示的库（增删库去 设置 → 媒体库管理）</span></h3>` +
      `<div style="display:flex;flex-wrap:wrap;gap:6px;margin-top:8px">` +
      (em.length ? em.map(l => `<label style="display:inline-flex;align-items:center;gap:4px;padding:4px 8px;border:1px solid var(--line);border-radius:6px;cursor:pointer;font-size:12.5px;background:var(--card)"><input type="checkbox" data-embychk="${esc(l.name)}" ${l.emby_page ? "checked" : ""}>${esc(l.name)}</label>`).join("") : '<span class="sub">还没有媒体库</span>') +
      `</div>` +
      `<div style="display:flex;gap:8px;margin-top:10px"><button class="btn" id="emby_chkAll">全选</button><button class="btn" id="emby_chkNone">全不选</button><button class="btn primary" id="emby_chkSave">保存</button></div>`;
    mp.style.display = "";
    const boxes = () => [...mp.querySelectorAll("[data-embychk]")];
    $("emby_chkAll").onclick = () => boxes().forEach(b => { b.checked = true; });
    $("emby_chkNone").onclick = () => boxes().forEach(b => { b.checked = false; });
    $("emby_chkSave").onclick = async () => {
      const on = new Set(boxes().filter(b => b.checked).map(b => b.dataset.embychk));
      const arr = (LIBS.libraries || []).map(l => Object.assign({}, l, { emby_page: on.has(l.name) }));
      if (await saveLibraries(arr, `已保存，对接 ${on.size} 个库`)){
        EOV = null;
        if (E.lib && !on.has(E.lib)) E.lib = "";
        E.page = 1;
        renderEmby();
      }
    };
  };
  loadEmbyOverview().then(() => { renderEmbyTiles(); renderEmbyLibSelect(); });
  loadEmby();
  startWatchPoll();
}
let WATCH_TIMER = null;
function stopWatchPoll(){
  if (WATCH_TIMER){ clearInterval(WATCH_TIMER); WATCH_TIMER = null; }
}
function startWatchPoll(){
  stopWatchPoll();
  loadWatchStatus();
  WATCH_TIMER = setInterval(() => {
    if (currentPage() !== "emby"){ stopWatchPoll(); return; }
    loadWatchStatus();
  }, 10000);
}
async function loadWatchStatus(){
  const p = $("watchPanel"); if (!p) return;
  try {
    const d = await api("/api/catalog/watch/status", { timeout: 15000 });
    renderWatchPanel(d);
    const btn = $("watchToggle");
    if (btn) btn.onclick = async () => {
      const enabled = btn.dataset.en === "1";
      btn.disabled = true;
      try {
        await api("/api/system-config", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ catalog_watch: enabled ? "1" : "0" }) });
        toast(enabled ? "实时监控已开启" : "实时监控已关闭");
        setTimeout(loadWatchStatus, 400);
      } catch(e){ toast("操作失败：" + e.message, true); btn.disabled = false; }
    };
  } catch(e){
    p.innerHTML = `<div class="empty">监控状态加载失败：${esc(e.message)}</div>`;
  }
}
function renderWatchPanel(d){
  const p = $("watchPanel"); if (!p) return;
  const max = Number(d.max_user_watches) || 0;
  const watches = Number(d.watches) || 0;
  const pct = max ? Math.round(watches / max * 100) : 0;
  const failed = d.failed || [];
  const roots = d.roots || [];
  const state = d.enabled ? `<span class="pill" style="margin-left:8px">运行中</span>` : `<span class="pill" style="margin-left:8px;color:var(--bad)">未运行</span>`;
  const failHtml = failed.length
    ? `<div style="margin-top:8px;font-size:12px;color:var(--bad);word-break:break-all">失败 watch：${failed.slice(0,5).map(f => `<code>${esc(f.path)}</code> (${f.attempts} 次)`).join(" · ")}${failed.length > 5 ? ` 等 ${failed.length} 个` : ""}</div>`
    : "";
  const errHtml = d.last_error ? `<div style="margin-top:6px;font-size:12px;color:var(--bad);word-break:break-all">最近错误：${esc(d.last_error)}${d.last_error_at ? " · " + esc(d.last_error_at) : ""}</div>` : "";
  const rootsHtml = roots.length
    ? `<details style="margin-top:8px"><summary style="cursor:pointer;color:var(--dim2);font-size:12px">媒体库根目录（${roots.length}）</summary><div style="margin-top:6px;font-size:12px;color:var(--dim2);word-break:break-all;line-height:1.7">${roots.map(r => `<code>${esc(r)}</code>`).join(" · ")}</div></details>`
    : "";
  const btn = d.enabled
    ? `<button class="btn sm" id="watchToggle" data-en="0">关闭监控</button>`
    : `<button class="btn sm primary" id="watchToggle" data-en="1">开启监控</button>`;
  p.innerHTML = `
    <div style="display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap">
      <div style="display:flex;align-items:center;gap:8px;flex-wrap:wrap"><b>实时监控</b>${state}${btn}</div>
      <div style="font-size:12px;color:var(--dim2)">inotify watch ${fmtNum(watches)} / ${fmtNum(max)}（${pct}%） · 重试 ${fmtNum(d.retries || 0)} · 事件 ${fmtNum(d.events || 0)}</div>
    </div>
    <div style="margin-top:6px;font-size:12px;color:var(--dim2)">媒体库根目录 ${fmtNum(roots.length)} 个 · 失败 ${fmtNum(d.failed_count || 0)} 个${d.started_at ? " · 启动 " + esc(d.started_at) : ""}${d.last_event ? " · 最近事件 " + esc(d.last_event) : ""}</div>
    ${failHtml}${errHtml}${rootsHtml}`;
}
async function loadEmbyOverview(force){
  try { EOV = await api("/api/emby/overview" + (force ? "?force=1" : ""), { timeout: 15000 }); } catch(e){ EOV = null; toast("MMA 媒体库概览加载失败：" + e.message, true); }
}
function renderEmbyTiles(){
  const t = $("embyTiles"); if (!t) return;
  const d = EOV;
  if (!d) { t.innerHTML = '<div class="empty" style="grid-column:1/-1">无法读取 MMA 索引库 mma_catalog.db</div>'; return; }
  const tile = (v, l, cls) => `<div class="tile ${cls||""}"><div class="tv">${fmtNum(v)}</div><div class="tl">${l}</div></div>`;
  t.innerHTML = tile(d.total, "媒体总数", "blue") + tile(d.no_overview, "无源数据（缺简介）", "") + tile(d.no_poster, "无海报", "bad") + tile((d.libs||[]).length, "媒体库数", "");
}
function renderEmbyLibSelect(){
  const s = $("elib"); if (!s || !EOV) return;
  s.innerHTML = `<option value="">全部 ${(EOV.libs||[]).length} 库</option>` + (EOV.libs||[]).map(l => `<option value="${esc(l.name)}" ${E.lib===l.name?"selected":""}>${esc(l.name)} (${fmtNum(l.total)})</option>`).join("");
  const row = $("elibrow"); if (!row) return;
  row.innerHTML = (EOV.libs||[]).map(l => `<div class="elib ${E.lib===l.name?"active":""}" data-lib="${esc(l.name)}" title="缺源数据 ${l.no_overview} · 缺海报 ${l.no_poster}">${esc(l.name.replace("小姐姐",""))}<b>${fmtNum(l.total)}</b></div>`).join("");
  row.querySelectorAll(".elib").forEach(x => x.onclick = () => { E.lib = E.lib === x.dataset.lib ? "" : x.dataset.lib; E.page = 1; syncEmbyLibActive(); loadEmby(); });
}
function syncEmbyLibActive(){
  const row = $("elibrow");
  if (row) row.querySelectorAll(".elib").forEach(x => x.classList.toggle("active", x.dataset.lib === E.lib));
  const s = $("elib");
  if (s) s.value = E.lib;
}
function mdcCardTag(it){
  if (!CAP.mdc) return "";
  if (!it.local) return it.mdc_id ? `<span class="vt">MDC #${it.mdc_id}</span>` : "";
  if (it.mdc_lib === false) return '<span class="vt mdc-none">非 MDC 库</span>';
  if (it.mdc_state === "unlinked" || !it.mdc_id) return '<span class="vt mdc-none">未关联 MDC</span>';
  const st = Number(it.mdc_status);
  const label = st === 2 ? "MDC 已刮削" : ((st === -1 || st === -2) ? "MDC 失败" : ((st === 0 || st === 1 || st === 3 || st === 4) ? "MDC 进行中" : ("MDC " + (MDC_ST[st] || st))));
  return `<span class="${adMdcClass(st)}" title="MDC #${it.mdc_id}">${esc(label)}</span>`;
}
function embyCard(it){
  const badges = `${!it.has_poster ? '<span class="badge errb">无海报</span>' : ""}${!it.has_overview ? '<span class="badge ltx" style="left:6px;right:auto;background:#6b7280">无源数据</span>' : ""}`;
  const typeTag = it.is_series ? `<span class="tag">剧集 · ${fmtNum(it.episode_count || 0)} 集</span>` : '<span class="tag">影片</span>';
  const acts = it.local
    ? '<button data-eact="open" title="在后台内嵌查看详情并播放">查看详情</button>'
    : `<button data-eact="refresh" title="Emby 重新刮削（走 Emby 插件 MovieDb/MetaTube/ThePornDB）">Emby 刷新</button>
        <button data-eact="nfo_push" title="把目录 NFO 的简介/类型写回 Emby">NFO 回写</button>
        ${(CAP.mdc && it.mdc_id) ? '<button data-eact="mdc_restart" title="让 MDC 重刮这条任务">MDC 重刮</button>' : ""}`;
  return `<div class="card" data-eid="${esc(it.id)}">
    <div class="thumb"><img src="${esc(it.poster)}" loading="lazy" onerror="this.remove()">${badges}</div>
    <div class="body">
      <div class="num" title="${esc(it.name)}">${esc(it.name || "(无名称)")}</div>
      <div class="chips"><span class="tag">${esc(it.lib)}</span>${typeTag}${it.has_nfo ? '<span class="vt sub">有NFO</span>' : '<span class="vt cen">无NFO</span>'}${it.has_poster_file ? '<span class="vt res">有海报文件</span>' : '<span class="vt cen">无海报文件</span>'}${mdcCardTag(it)}</div>
      <div class="line wrap" title="${esc(it.folder)}"><span class="pl">目录：</span>${brk(it.folder)}</div>
      <div class="line wrap" title="${esc(it.path)}"><span class="pl">文件：</span>${brk(it.path.split("/").pop())}</div>
      <div class="acts">${acts}</div>
    </div>
  </div>`;
}
async function loadEmby(){
  const seq = ++ELIB_REQ;
  if (ELIB_CTL){ try { ELIB_CTL.abort(); } catch(_){} }
  const ctl = new AbortController(); ELIB_CTL = ctl;
  const p = new URLSearchParams({ lib:E.lib, filter:E.filter, q:E.q, page:E.page, size:E.size });
  const key = p.toString();
  const wrap = $("elistWrap");
  const hit = ELIB_CACHE.get(key);
  if (hit && Date.now() - hit.at < 60000){ renderEmbyList(hit.data); return; }
  if (wrap){
    if (!wrap.querySelector(".card")) wrap.innerHTML = '<div class="loading">加载中…</div>';
    else wrap.style.opacity = ".55";
  }
  try {
    const d = await api("/api/emby/items?" + p, { signal: ctl.signal });
    if (seq !== ELIB_REQ) return;
    ELIB_CACHE.set(key, { at: Date.now(), data: d });
    if (ELIB_CACHE.size > 40) ELIB_CACHE.delete(ELIB_CACHE.keys().next().value);
    renderEmbyList(d);
  } catch(e){
    if (e.name === "AbortError" || seq !== ELIB_REQ) return;
    if (wrap) wrap.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`;
  } finally {
    if (seq === ELIB_REQ && wrap) wrap.style.opacity = "";
  }
}
function renderEmbyList(d){
  E.items = d.items; E.total = d.total;
  const wrap = $("elistWrap"); if (!wrap) return;
  wrap.innerHTML = d.items.length ? `<div class="grid">${d.items.map(embyCard).join("")}</div>` : '<div class="empty">没有匹配的条目</div>';
  wrap.querySelectorAll(".card").forEach(card => {
    const id = card.dataset.eid;
    card.onclick = e => { if (e.target.closest(".acts")) return; openAdminDetail(id); };
    card.querySelectorAll(".acts button").forEach(b => b.onclick = e => {
      e.stopPropagation();
      if (b.dataset.eact === "open"){ openAdminDetail(id); return; }
      embyAction(id, b.dataset.eact, b);
    });
  });
  const pages = Math.max(1, Math.ceil(E.total / E.size));
  $("epager").innerHTML = `<button class="btn" id="eprev" ${E.page<=1?"disabled":""}>上一页</button><span>${E.page} / ${pages} · 共 ${fmtNum(E.total)} 条</span><button class="btn" id="enext" ${E.page>=pages?"disabled":""}>下一页</button>`;
  $("eprev").onclick = () => { if (E.page > 1){ E.page--; loadEmby(); window.scrollTo(0,0); } };
  $("enext").onclick = () => { if (E.page < pages){ E.page++; loadEmby(); window.scrollTo(0,0); } };
}
async function embyAction(id, act, btn){
  const old = btn ? btn.textContent : "";
  if (btn){ btn.disabled = true; btn.textContent = "…"; }
  try {
    const d = await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id, action: act }) });
    if (act === "refresh") toast("Emby 刷新已提交，稍后重载看结果");
    else if (act === "nfo_push"){
      if (d.changed && d.changed.length) toast(`NFO 已回写：${d.changed.join(" / ")}${d.empty_plot ? "（plot 为空）" : ""}`);
      else toast(d.empty_plot ? "NFO 里 plot 是空的，没有可回写的内容" : "NFO 里没有可回写的字段", true);
    } else if (act === "mdc_restart") toast(`已提交 MDC 重刮 #${d.mdc_id}`);
    if (act === "refresh") setTimeout(() => loadEmby(), 4000);
  } catch(e){ toast("操作失败：" + e.message, true); }
  finally { if (btn){ btn.disabled = false; btn.textContent = old; } }
}

bindPlayer();
bindMdcDetail();
/* ================= boot ================= */
async function loadStats(){ try { STATS = await api("/api/stats"); } catch(e){} }
(async () => {
  try {
    const cap = await api("/api/capabilities");
    CAP = Object.assign({ mdc:true, emby:true }, cap);
  } catch(e){}
  applyCapabilities();
  wireFolderPicker();
  route();
  initRealtime();
  if (CAP.mdc) loadStats().then(() => {
    if (currentPage() === "tasks"){ renderStatusTabs(); renderChips(); }
  });
  api("/api/config").then(d => { CFG = d; renderTopDisk(); }).catch(() => {});
})();
function initRealtime(){
  if (!window.EventSource) return;
  let es;
  try { es = new EventSource("/api/events"); } catch(e){ return; }
  let t = null;
  es.addEventListener("item", () => {
    clearTimeout(t);
    t = setTimeout(() => {
      const pg = currentPage();
      const sy = window.scrollY;
      ELIB_CACHE.clear();
      route();
      setTimeout(() => window.scrollTo(0, sy), 400);
      if (pg === "overview" || pg === "emby") setTimeout(() => window.scrollTo(0, sy), 1200);
    }, 800);
  });
}
