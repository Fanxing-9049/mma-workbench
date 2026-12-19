// @ts-nocheck
import { $, esc, fmtNum, api, toast } from "../../shared/src/index";
import { updateContinueMore } from "./continue";

export interface HomeRailDeps {
  currentPage: () => string;
  openFolderDetail: (lib: any, rel: any) => any;
  startRail: (track: any) => any;
}

let deps: HomeRailDeps;

export function initHomeRails(d: HomeRailDeps): void {
  deps = d;
}

export function startHomeRails(c, hr): void {
    const cardHtml = (it, lib, sid, landscape, withWatched) => {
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
    };
    const bindCards = (wrap, tr, lib) => {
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
        if (a.dataset.rel !== undefined){ e.preventDefault(); deps.openFolderDetail(a.dataset.lib || lib, a.dataset.rel); return; }
        if (!a.dataset.play) return;
        e.preventDefault();
        location.hash = "#/movie/" + encodeURIComponent(a.dataset.play);
      });
    };
    const loadRail = async (wrap, url, lib, landscape, withWatched) => {
      if (!wrap) return null;
      const tr = wrap.querySelector(".rtrack");
      if (!tr) return null;
      try {
        const r = await api(url);
        const its = r.items || [];
        if (!its.length){ wrap.style.display = "none"; return r; }
        wrap.style.display = "";
        const sid = r.sid || "";
        tr.innerHTML = its.map(it => cardHtml(it, lib, sid, landscape, withWatched)).join("");
        bindCards(wrap, tr, lib);
        deps.startRail(tr);
        return r;
      } catch(e){
        if (!tr.dataset.retried){ tr.dataset.retried = "1"; setTimeout(() => { if (document.body.contains(tr)) loadRail(wrap, url, lib, landscape, withWatched); }, 1500); return null; }
        wrap.style.display = "none"; return null;
      }
    };
    (async () => {
      window.__mmaRefreshContinue = async () => {
        const r = await loadRail($("railContinue"), "/api/home/continue?limit=12", "", true, true);
        if (r){
          window.__continueTotal = (r.total != null) ? Number(r.total) : ((r.items || []).length);
          updateContinueMore();
        }
        return r;
      };
      await window.__mmaRefreshContinue();
      const latestRes = await loadRail($("railLatest"), "/api/home/latest?limit=20", "");
      const latestWrap = $("railLatest");
      if (latestWrap){
        const sub = latestWrap.querySelector(".railhead span");
        const n = latestRes && latestRes.total != null ? latestRes.total : latestWrap.querySelectorAll(".rpost").length;
        const label = latestRes && latestRes.scope === "week" ? "近一周新入库" : "今日新入库";
        if (sub) sub.textContent = `${label} ${fmtNum(n)} 部`;
      }
      const lazyRail = async (wrap, lib) => {
        if (!wrap || wrap.dataset.loaded) return;
        wrap.dataset.loaded = "1";
        await loadRail(wrap, `/api/home/lib_latest?lib=${encodeURIComponent(lib)}&limit=20`, lib);
      };
      const railEls = [...c.querySelectorAll(".heroRail[data-lib]")];
      if ("IntersectionObserver" in window){
        const io = new IntersectionObserver((entries) => {
          for (const en of entries){
            if (!en.isIntersecting) continue;
            io.unobserve(en.target);
            lazyRail(en.target, en.target.dataset.lib);
          }
        }, {rootMargin: "500px 0px"});
        railEls.forEach(w => io.observe(w));
      } else {
        for (const w of railEls) await lazyRail(w, w.dataset.lib);
      }
      setTimeout(() => {
        if (deps.currentPage() !== "overview") return;
        const vis = [...document.querySelectorAll(".heroRail")].filter(x => x.style.display !== "none");
        if (!vis.length && hr && !hr.querySelector("#emptyHint")) hr.insertAdjacentHTML("afterbegin", '<div class="empty" id="emptyHint">媒体库还没有内容：检查挂载目录是否正确、目录里是否有视频文件（.mp4/.mkv/.strm），然后去 <a href="#/settings" style="color:var(--accent)">设置 → 媒体库管理</a> 检查路径。</div>');
      }, 1500);
    })();
}
