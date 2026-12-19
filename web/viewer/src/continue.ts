// @ts-nocheck
import { $, esc, api, toast } from "../../shared/src/index";
import { libCard } from "./library";

/* ---------- 继续播放完整列表 ---------- */
export function updateContinueMore(){
  const el = $("continueMore");
  if (!el) return;
  const n = Number(window.__continueTotal) || 0;
  el.style.display = n > 12 ? "" : "none";
  el.textContent = "全部 " + n + " ›";
}
function contCard(it){
  let html = libCard(it, { lib: "", sid: "" });
  html = html.replace('class="lcard"', 'class="lcard watchedcard"');
  const pct = Math.min(100, Math.max(0, Number(it.progress) || 0));
  html = html.replace('<div class="rimg">', `<div class="rimg"><div class="rprog"><i style="width:${pct}%"></i></div><button class="watchedbtn" type="button" data-watched="${esc(it.id)}" title="标记为已看" aria-label="标记为已看">✓</button>`);
  return html;
}
export async function renderContinue(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">CONTINUE WATCHING</div><div class="h1">继续播放</div><div class="sub" id="contSub">加载中…</div></div><div class="panel" style="padding:14px"><div class="lgrid" id="contGrid"><div class="loading" style="grid-column:1/-1">加载中…</div></div></div>`;
  const grid = $("contGrid");
  if (!grid) return;
  let total = 0;
  grid.addEventListener("click", async e => {
    const wb = e.target.closest("[data-watched]");
    if (wb){
      e.preventDefault(); e.stopPropagation();
      if (wb.disabled) return;
      wb.disabled = true;
      try {
        await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id: wb.dataset.watched, action:"played" }) });
        const card = wb.closest(".lcard"); if (card) card.remove();
        total = Math.max(0, total - 1);
        const sub = $("contSub"); if (sub) sub.textContent = `${total} 部正在观看`;
        toast("已标记为已看");
        if (total === 0) grid.innerHTML = '<div class="empty" style="grid-column:1/-1">没有正在观看的影片</div>';
      } catch(err){ wb.disabled = false; toast("操作失败：" + (err.message || err), true); }
      return;
    }
    const a = e.target.closest(".lcard");
    if (!a || !a.dataset.id) return;
    if (e.ctrlKey || e.metaKey || e.shiftKey) return;
    e.preventDefault();
    location.hash = "#/movie/" + encodeURIComponent(a.dataset.id);
  });
  try {
    const d = await api("/api/home/continue?limit=200");
    const items = d.items || [];
    total = (d.total != null) ? Number(d.total) : items.length;
    const sub = $("contSub");
    if (sub) sub.textContent = `${total} 部正在观看`;
    if (!items.length){
      grid.innerHTML = '<div class="empty" style="grid-column:1/-1">没有正在观看的影片</div>';
      return;
    }
    grid.innerHTML = items.map(contCard).join("");
  } catch(e){
    grid.innerHTML = `<div class="empty" style="grid-column:1/-1">加载失败：${esc(e.message || e)}</div>`;
  }
}
