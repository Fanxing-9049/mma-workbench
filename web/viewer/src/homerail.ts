// @ts-nocheck
import { $, fmtNum, api } from "../../shared/src/index";
import { updateContinueMore } from "./continue";
import { railCardHtml, bindRailCards } from "./railcards";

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
        tr.innerHTML = its.map(it => railCardHtml(it, lib, sid, landscape, withWatched)).join("");
        bindRailCards(wrap, tr, lib, deps.openFolderDetail);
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
