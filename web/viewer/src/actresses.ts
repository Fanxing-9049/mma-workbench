// @ts-nocheck
import { $, esc, fmtNum, api } from "../../shared/src/index";

export const A = { q: "", page: 1, size:48 };

export function initActresses(): void {}

/* ================= 演员管理 ================= */
export async function renderActresses(){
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
export async function loadActresses(){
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
