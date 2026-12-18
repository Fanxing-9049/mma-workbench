// @ts-nocheck
import { $, esc, fmtBytes, fmtNum, api } from "../../shared/src/index";

export interface DataDeps {
  setCfg: (d: any) => void;
  renderTopDisk: () => void;
}

let deps: DataDeps;

export function initData(d: DataDeps): void {
  deps = d;
}

function diskHtml(d){
  if (d.error) return `<div class="diskrow"><div class="dl"><span>${esc(d.name)}</span><span>${esc(d.error)}</span></div></div>`;
  const pct = d.total ? Math.round(d.used / d.total * 100) : 0;
  return `<div class="diskrow"><div class="dl"><span>${esc(d.name)} · ${esc(d.path)}</span><span>${fmtBytes(d.used)} / ${fmtBytes(d.total)} · 剩余 ${fmtBytes(d.free)}</span></div><div class="bar"><i style="width:${pct}%"></i></div></div>`;
}

/* ================= 数据源 ================= */
export async function renderData(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">SYSTEM</div><div class="h1">数据源</div><div class="sub">存储挂载 · 路径映射 · 数据库</div></div><div class="loading">加载中…</div>`;
  let d;
  try { d = await api("/api/config"); deps.setCfg(d); deps.renderTopDisk(); } catch(e){ c.innerHTML = `<div class="empty">加载失败：${esc(e.message)}</div>`; return; }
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
