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

export function startHomeRails(c: HTMLElement, hr: HTMLElement): void {
    const loadRail = async (wrap, url, lib, landscape = false, withWatched = false) => {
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
      const loadLatest = () => loadRail($("railLatest"), "/api/home/latest?limit=20", "").then(latestRes => {
        const latestWrap = $("railLatest");
        if (latestWrap){
          const sub = latestWrap.querySelector(".railhead span");
          const n = latestRes && latestRes.total != null ? latestRes.total : latestWrap.querySelectorAll(".rpost").length;
          const label = latestRes && latestRes.scope === "week" ? "近一周新入库" : "今日新入库";
          if (sub) sub.textContent = `${label} ${fmtNum(n)} 部`;
        }
        return latestRes;
      });
      const pContinue = window.__mmaRefreshContinue();
      const pLatest = loadLatest();
      // 首页所有库轮播直接并发加载，不再依赖 IntersectionObserver；避免快速滚动/回到首页时卡在“加载中…”
      const railEls = [...c.querySelectorAll<HTMLElement>(".heroRail[data-lib]")];
      const pLibs = Promise.all(railEls.map(w => loadRail(w, `/api/home/lib_latest?lib=${encodeURIComponent(w.dataset.lib)}&limit=20`, w.dataset.lib)));
      // 实时刷新：只原地替换各轮播轨道内容，不重建整页，避免页面高度塌陷造成上下跳动
      window.__mmaReloadRails = async () => {
        const jobs = [];
        if ($("railContinue") && window.__mmaRefreshContinue) jobs.push(window.__mmaRefreshContinue());
        if ($("railLatest")) jobs.push(loadLatest());
        [...document.querySelectorAll<HTMLElement>(".heroRail[data-lib]")].forEach(w => {
          jobs.push(loadRail(w, `/api/home/lib_latest?lib=${encodeURIComponent(w.dataset.lib)}&limit=20`, w.dataset.lib));
        });
        await Promise.all(jobs);
      };
      await Promise.all([pContinue, pLatest, pLibs]);
      setTimeout(() => {
        if (deps.currentPage() !== "overview") return;
        const vis = [...document.querySelectorAll<HTMLElement>(".heroRail")].filter(x => x.style.display !== "none");
        if (!vis.length && hr && !hr.querySelector("#emptyHint")) hr.insertAdjacentHTML("afterbegin", '<div class="empty" id="emptyHint">媒体库还没有内容：检查挂载目录是否正确、目录里是否有视频文件（.mp4/.mkv/.strm），然后去 <a href="#/settings" style="color:var(--accent)">设置 → 媒体库管理</a> 检查路径。</div>');
      }, 1500);
    })();
}
