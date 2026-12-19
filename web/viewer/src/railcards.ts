// @ts-nocheck
import { $, esc, api, toast } from "../../shared/src/index";
import { updateContinueMore } from "./continue";

export function railCardHtml(it, lib, sid, landscape, withWatched){
  const cls = landscape ? "rpost landscape" : "rpost";
  const prog = it.progress ? `<div class="rprog"><i style="width:${Math.min(100, Math.max(0, Number(it.progress) || 0))}%"></i></div>` : "";
  const watchBtn = (withWatched && it.id) ? `<button class="watchedbtn" type="button" data-watched="${esc(it.id)}" title="标记为已看" aria-label="标记为已看">✓</button>` : "";
  const rawName = String(it.name || "");
  const num = String(it.num || "");
  let title = rawName;
  if (num && rawName.toUpperCase().startsWith(num.toUpperCase())){
    const rest = rawName.slice(num.length).replace(/^[\s\-_:：·]+/, "");
    if (rest) title = rest;
  }
  const numLine = num ? `<span class="rnum">${esc(num)}</span>` : "";
  const ttl = `<span class="rcap">${numLine}<span class="rtitle">${esc(title)}</span></span>`;
  const imgSrc = (landscape && num && it.id) ? `/api/emby/image?id=${encodeURIComponent(it.id)}&kind=backdrop` : it.poster;
  const imgHtml = imgSrc ? `<img src="${esc(imgSrc)}" loading="lazy" alt="" draggable="false">` : '<div class="loading" style="padding-top:42%">无海报</div>';
  if (!it.id && it.rel !== undefined){
    return `<a class="${cls}" href="#" data-rel="${esc(it.rel)}" data-lib="${esc(it.lib || lib)}" title="${esc(it.name)}"><div class="rimg">${imgHtml}${watchBtn}${prog}${ttl}</div></a>`;
  }
  if (!it.id){
    const pu = imgSrc || "#";
    return `<a class="${cls}" href="${esc(pu)}" target="_blank" rel="noopener" title="${esc(it.name)}"><div class="rimg">${imgHtml}${watchBtn}${prog}${ttl}</div></a>`;
  }
  const url = `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(it.id)}${sid ? "&serverId=" + encodeURIComponent(sid) : ""}`;
  return `<a class="${cls}" href="${esc(url)}" target="_blank" rel="noopener" data-play="${esc(it.id)}" data-url="${esc(url)}" title="${esc(it.name)}"><div class="rimg">${imgHtml}${watchBtn}${prog}${ttl}</div></a>`;
}

export function bindRailCards(wrap, tr, lib, openFolderDetail){
  tr.addEventListener("click", e => {
    const wb = e.target.closest("[data-watched]");
    if (wb){
      e.preventDefault(); e.stopPropagation();
      if (wb.disabled) return;
      wb.disabled = true;
      const id = wb.dataset.watched;
      api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id, action:"played" }) })
        .then(() => {
          const card = wb.closest(".rpost"); if (card) card.remove();
          toast("已标记为已看");
          if (typeof window.__continueTotal === "number" && window.__continueTotal > 0) window.__continueTotal--;
          updateContinueMore();
          const rail = $("railContinue");
          if (rail && !rail.querySelector(".rpost")) rail.style.display = "none";
        })
        .catch(err => { wb.disabled = false; toast("操作失败：" + (err.message || err), true); });
      return;
    }
    const a = e.target.closest(".rpost");
    if (!a) return;
    if (e.ctrlKey || e.metaKey || e.shiftKey) return;
    if (a.dataset.rel !== undefined){ e.preventDefault(); openFolderDetail(a.dataset.lib || lib, a.dataset.rel); return; }
    if (!a.dataset.play) return;
    e.preventDefault();
    location.hash = "#/movie/" + encodeURIComponent(a.dataset.play);
  });
}
