// @ts-nocheck
import { $, esc, fmtDur, fmtBytes, fmtNum, fmtTime, api, toast } from "../../shared/src/index";
import { initGaps, renderGaps } from "./gaps";
import { T, renderTasks, renderStatusTabs, renderChips, initTasks } from "./tasks";
import { renderActresses } from "./actresses";
import { renderData, initData } from "./data";
import { renderSettings, initSettings } from "./settings";
import { renderHistory } from "./history";
import { renderLogs } from "./logs";
import { renderEmby, stopWatchPoll, loadEmby, ELIB_CACHE, initEmby } from "./emby";
// Migrated from the v1 inline script; split into modules incrementally.

/* ================= base helpers ================= */


/* ================= state ================= */
let STATS = {total:0, status:{}, missing:{}, today:{}};
let CFG = null;
let CAP = {mdc:true, emby:true, version:""};
let LIBS = null;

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

bindPlayer();
bindMdcDetail();
initEmby({
  getCap: () => CAP,
  getLibs: () => LIBS,
  currentPage,
  ensureLibs,
  saveLibraries,
  openAdminDetail,
  adMdcClass,
  getMdcSt: () => MDC_ST,
});
initSettings({
  getCap: () => CAP,
  getStats: () => STATS,
  setStats: (s: any) => { STATS = s; },
  applyCapabilities,
  currentPage,
  isMdcPage: (p: string) => MDC_PAGES.includes(p),
  ensureLibs,
  libManagerHtml,
  wireLibManager,
});
initTasks({
  getStats: () => STATS,
  doAction,
  loadStats,
  statusClass,
  openMdcDetail,
});
initData({
  setCfg: (d: any) => { CFG = d; },
  renderTopDisk,
});
initGaps({
  currentPage,
  ensureLibs,
  getLibs: () => LIBS,
  openDetail: openAdminDetail,
});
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
