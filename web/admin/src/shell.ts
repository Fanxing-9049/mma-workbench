import { $, fmtBytes, api, toast } from "../../shared/src/index";
import { renderGaps } from "./gaps";
import { renderTasks } from "./tasks";
import { renderActresses } from "./actresses";
import { renderData } from "./data";
import { renderSettings } from "./settings";
import { renderHistory } from "./history";
import { renderLogs } from "./logs";
import { renderEmby, stopWatchPoll, ELIB_CACHE } from "./emby";
import { renderMdc } from "./mdc";
import { renderUsers } from "./users";

/* ================= state ================= */
let STATS = { total: 0, status: {}, missing: {}, today: {} };
let CFG = null;
let CAP = { mdc: true, emby: true, version: "" };

export function getCap() { return CAP; }
export function setCap(v) { CAP = v; }
export function getCfg() { return CFG; }
export function setCfg(d) { CFG = d; }
export function getStats() { return STATS; }
export function setStats(s) { STATS = s; }

export const PAGES = {
  emby:     ["工作空间", "MMA 媒体库", renderEmby],
  history:  ["工作空间", "浏览记录", renderHistory],
  gaps:     ["工作空间", "查缺补漏", renderGaps],
  mdc:      ["MDCNG", "总览", renderMdc],
  tasks:    ["MDCNG", "刮削记录", renderTasks],
  actresses:["MDCNG", "演员管理", renderActresses],
  users:    ["系统管理", "用户与权限", renderUsers],
  data:     ["系统管理", "数据源", renderData],
  settings: ["系统管理", "设置", renderSettings],
  logs:     ["系统管理", "日志", renderLogs],
};

/* ================= theme ================= */
const THM_KEY = "mma_theme";
let THM = localStorage.getItem(THM_KEY) || "system";
const _mq = window.matchMedia("(prefers-color-scheme: dark)");
function applyTheme() {
  const dark = THM === "dark" || (THM === "system" && _mq.matches);
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  const s = $("thm"); if (s) s.value = THM;
}
if (_mq.addEventListener) _mq.addEventListener("change", () => { if (THM === "system") applyTheme(); });
applyTheme();

/* ================= router ================= */
export function currentPage() {
  const h = (location.hash || "#/emby").replace(/^#\/?/, "");
  return PAGES[h] ? h : "emby";
}
export const MDC_PAGES = ["mdc", "tasks", "actresses", "logs"];
export function applyCapabilities() {
  const on = !!(CAP && CAP.mdc);
  document.querySelectorAll<HTMLElement>(".mdcgrp").forEach(x => { x.style.display = on ? "" : "none"; });
  if ($("ver") && CAP.version) $("ver").textContent = "v" + CAP.version;
}
export function route() {
  const pg = currentPage();
  if (CAP && CAP.mdc === false && MDC_PAGES.includes(pg)) { location.hash = "#/emby"; return; }
  document.querySelectorAll<HTMLElement>(".sitem").forEach(s => s.classList.toggle("active", s.dataset.page === pg));
  if (pg !== "emby") stopWatchPoll();
  const meta = PAGES[pg];
  $("crumb").innerHTML = meta[0] ? `${meta[0]} / <b>${meta[1]}</b>` : `<b>${meta[1]}</b>`;
  window.scrollTo(0, 0);
  meta[2]();
}
document.querySelectorAll<HTMLElement>(".sitem").forEach(s => s.onclick = () => { location.hash = "#/" + s.dataset.page; });
if ($("thm")) $("thm").onchange = e => { THM = e.target.value; localStorage.setItem(THM_KEY, THM); applyTheme(); };
window.addEventListener("hashchange", route);

/* ================= topbar disk ================= */
export function renderTopDisk() {
  const disks = (CFG && CFG.disks) || [];
  if (!disks.length) { $("topdisk").textContent = ""; return; }
  const d = disks[0];
  const pct = d.total ? Math.round(d.used / d.total * 100) : 0;
  $("topdisk").innerHTML = `<span>存储空间管理</span><span class="pill">已用 ${pct}% · 剩余 ${fmtBytes(d.free)}</span>`;
}

/* ================= actions ================= */
export function statusClass(st) {
  return st === 2 ? "" : st === -1 || st === -2 ? "bad" : (st === 1 || st === 4) ? "blue" : "warn";
}

export async function doAction(ids, act, btn, label) {
  if (!ids.length) return;
  if (act === "restart" && ids.length > 1 && !confirm(`确定对 ${ids.length} 条记录重新刮削？`)) return;
  if (act === "delete" && !confirm(`确定删除 ${ids.length} 条 MDC 记录？\n只删 MDC 数据库里的记录（不删文件、不删媒体库）。`)) return;
  const old = btn ? btn.textContent : "";
  if (btn) { btn.disabled = true; btn.textContent = "…"; }
  try {
    const d = await api("/api/action", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify({ action: act, ids }) });
    let fail = "";
    if (d.failed && d.failed.length) fail = d.failed[0].error || d.failed[0].message || d.failed[0].body || "失败";
    if (d.details && d.details.length && d.details[0].status === "failed") fail = d.details[0].reason || "失败";
    if (fail) throw new Error(fail);
    if (act === "delete") toast(`已删除 ${d.deleted != null ? d.deleted : ids.length} 条 MDC 记录`);
    else toast(`${label || act} 已提交（${ids.length} 条）`);
    STATS = await api("/api/stats");
    setTimeout(() => route(), 800);
  } catch (e) {
    if (btn) { btn.disabled = false; btn.textContent = old; }
    toast(`${label || act} 失败：${e.message}`, true);
  }
}

export async function loadStats() {
  try { STATS = await api("/api/stats"); } catch (e) {}
}

export function initRealtime() {
  if (!window.EventSource) return;
  let es;
  try { es = new EventSource("/api/events"); } catch (e) { return; }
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
