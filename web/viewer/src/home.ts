// @ts-nocheck
import { $, esc } from "../../shared/src/index";
import { initHero, renderKkbHero } from "./hero";
import { initHomeRails, startHomeRails } from "./homerail";

export interface HomeDeps {
  currentPage: () => string;
  ensureLibs: () => Promise<any>;
  openFolderDetail: (lib: any, rel: any) => any;
  openFolderPlayer: (lib: any, rel: any) => any;
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
  startRail: (track: any) => any;
}

let deps: HomeDeps;

export function initHome(d: HomeDeps): void {
  deps = d;
  initHero(d);
  initHomeRails(d);
}

export async function renderOverview(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">MEDIA WORKSPACE</div><div class="h1">首页</div><div class="sub">Emby 媒体库 · 每个库一条最近入库轮播</div></div><div id="homeRails"><div class="loading">加载中…</div></div>`;
  const st = await deps.ensureLibs();
  const allLibs = (st && st.libraries) || [];
  const rails = allLibs.filter(l => l.home_rail).map(l => l.name);
  const hr = $("homeRails");
  if (!allLibs.length){
    hr.innerHTML = `<div class="panel" id="firstRun">
      <h3>还没有配置媒体库</h3>
      <div class="sub" style="line-height:1.9">
        当前是全新实例：数据库、媒体库都还没有内容，这是正常状态。按下面 3 步就能开始用：<br>
        <b>1.</b> 把视频目录挂进容器/本机（每个片子一个文件夹，放 .mp4/.mkv/.strm，可选同目录 poster.jpg + 同名 .nfo）。<br>
        <b>2.</b> 点下方按钮去「设置 → 媒体库管理」添加一个 <b>本地库</b> 类型媒体库，选到视频根目录。<br>
        <b>3.</b> 回到首页，库就会出现在轮播里；点卡片看详情、点播放。<br>
        <span style="color:var(--dim2)">Emby 库是可选功能：有 Emby library.db 才会出现，没有也能用文件夹库完整播放。</span>
      </div>
      <div style="margin-top:12px;display:flex;gap:8px;flex-wrap:wrap">
        <a class="btn primary" href="#/settings" style="text-decoration:none">去设置添加媒体库</a>
        <button class="btn" onclick="renderOverview()">重新检查</button>
      </div>
    </div>`;
  } else {
    const railHtml = (title, sub, id, trackId, more) => `<div class="heroRail" id="${id}"><div class="railhead">${esc(title)} <span>${esc(sub)}</span>${more || ""}</div><div class="rwrap"><button class="rarrow prev" data-rnav="prev" aria-label="往前">‹</button><div class="rview"><div class="rtrack" id="${trackId}"><div class="loading">加载中…</div></div></div><button class="rarrow next" data-rnav="next" aria-label="往后">›</button></div></div>`;
    hr.innerHTML = `<section class="kkb-hero" id="kkbHero"></section>`
      + railHtml("继续播放", "接着上次进度", "railContinue", "continueTrack", `<a class="rmore" id="continueMore" href="#/continue" style="display:none"></a>`)
      + railHtml("最新入库", "全库最近入库", "railLatest", "latestTrack")
      + rails.map(lib => `<div class="heroRail" data-lib="${esc(lib)}"><div class="railhead">${esc(lib)} <span>最近入库</span><a class="rmore" href="#/lib/${encodeURIComponent(lib)}">更多 ›</a></div><div class="rwrap"><button class="rarrow prev" data-rnav="prev" aria-label="往前">‹</button><div class="rview"><div class="rtrack" data-track="${esc(lib)}"><div class="loading">加载中…</div></div></div><button class="rarrow next" data-rnav="next" aria-label="往后">›</button></div></div>`).join("");
    renderKkbHero(rails);
    startHomeRails(c, hr);
  }
  window.__mmaRefreshHome = async () => {
    if (deps.currentPage() !== "overview") return;
    const sy = window.scrollY;
    if (typeof window.__mmaReloadRails === "function"){
      await window.__mmaReloadRails();
    } else {
      await renderOverview();
    }
    if (window.scrollY !== sy) window.scrollTo(0, sy);
  };
}
