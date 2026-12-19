// @ts-nocheck
import { esc, fmtBytes } from "../../shared/src/index";

  export function movieResText(v, epMode){
    if (!v) return "";
    if (epMode && v.file){
      const base = String(v.file).split("/").pop();
      return base.replace(/\.[^.]+$/, "");
    }
    const h = +v.height || 0;
    let r = h >= 2000 ? "4K" : (v.width && v.height ? v.width + "×" + v.height : (h >= 1000 ? "1080p" : h >= 700 ? "720p" : ""));
    const parts = [r, v.size ? fmtBytes(v.size) : (v.kind === "strm" ? "strm" : "")].filter(Boolean);
    return parts.join(" · ");
  }
  export function movieVtag(v, epMode, allTags){
    if (!v) return epMode ? "剧集" : "版本";
    if (epMode) return v.label || "剧集";
    if (v.label && /ltx/i.test(v.label)) return "破解 · LTX";
    if (v.label && /中字|字幕/.test(v.label)) return "中字";
    if (v.current && allTags.some(x => /中字|字幕/.test(x))) return "中字";
    return v.label || "版本";
  }

export function renderMovieView(d, id, shots, selIdx){
  const resText = v => movieResText(v, epMode);
  const vtag = v => movieVtag(v, epMode, allTags);
  const vs = d.versions || [];
  const allTags = [...(d.genres || []), ...(d.tags || [])].filter(Boolean);
  const uniq = a => a.filter((x, i) => x && a.indexOf(x) === i);
  const mvTitle = (d.num && d.name && d.name.startsWith(d.num)) ? d.name.slice(d.num.length).trim() : (d.name || id);
  const orig = d.original || d.name || "";
  const flags = [];
  if (allTags.some(x => /破解/.test(x))) flags.push("破解");
  if (allTags.some(x => /中字|字幕/.test(x))) flags.push("中字");
  if (allTags.some(x => /LTX/i.test(x))) flags.push("LTX");
  const flagText = flags.length ? flags.join(" · ") : (d.lib || "详情");
  const epMode = !!d.episode_mode;
  const meta = [d.premiere, d.studio, d.runtime ? d.runtime + " 分钟" : "", d.lib, resText(vs[selIdx]), d.num].filter(Boolean);
  const verHtml = vs.length ? vs.map((v, i) => `<button class="kb-ver ${epMode ? "kb-ep" : ""} ${i === selIdx ? "on" : ""}" data-i="${i}" title="${esc(v.file || v.label || "")}">
      <span class="tag"><b>${esc(vtag(v))}</b></span>${epMode ? "" : `<span class="vmediatxt">${esc(resText(v))}</span>`}${v.extZh ? '<span class="kb-ext">外挂字幕</span>' : ""}</button>`).join("") : '<div class="empty">没有找到可播放的文件</div>';
  const skipTag = /^(系列:|片商:|发行:|破解$|LTX$)/i;
  const genres = uniq((d.genres || []).concat(d.tags || [])).filter(t => !skipTag.test(t) && t !== d.num && !(d.actors || []).includes(t) && !/^[A-Z]{2,6}$/.test(t)).slice(0, 16);
  const seriesChips = uniq([d.series, d.label || d.publisher || d.studio]).filter(Boolean);
  const actorHtml = (d.actors || []).map(n => `<button class="kb-actor" type="button" title="${esc(n)}"><span class="av">${esc((n || "?").slice(0, 1))}<img src="/api/emby/actor?name=${encodeURIComponent(n)}" alt="" loading="lazy" onerror="this.remove()"></span><span>${esc(n)}</span></button>`).join("");
  const shotHtml = shots.map((x, i) => `<div class="kb-shot" data-src="${esc(x.url)}"><img alt="剧照 ${i + 1}" loading="lazy" src="${esc(x.url)}"></div>`).join("");
  const html = `
    <div class="kb-wrap">
      <div class="kb-art">${d.backdrop ? `<img src="${esc(d.backdrop)}" alt="">` : ""}</div>
      <button class="kb-back" id="kbBack" aria-label="返回">‹</button>
      <div class="kb-body">
        <img class="kb-poster" id="kbPoster" src="${esc(d.poster || "")}" alt="" title="点开看大图" onerror="this.style.visibility='hidden'">
        <div class="kb-main">
          <span class="kb-tag"><b>${esc(d.num || d.lib || "影片")}</b><i><span>${esc(flagText)}</span></i></span>
          <h1 class="serif">${esc(mvTitle)}</h1>
          ${orig ? `<p class="kb-orig">${esc(orig)}</p>` : ""}
          <div class="kb-meta">${meta.map(x => `<span>${esc(x)}</span>`).join("")}</div>
          <div class="kb-acts"><button class="kb-play" id="kbPlay">▶ 播放</button></div>
          <div class="kb-mini">
            <button id="kbFav"><b>＋</b>收藏</button>
            <button id="kbWatched"><b>○</b>标为已看</button>
          </div>
          ${d.plot ? `<p class="kb-plot">${esc(d.plot)}</p>` : ""}
          <h3>${epMode ? "剧集" : "版本"} · ${vs.length} ${epMode ? "集" : "个"}</h3>
          <div id="kbVers" class="kb-vers">${verHtml}</div>
          ${actorHtml ? `<h3>演员</h3><div class="kb-actors">${actorHtml}</div>` : ""}
          ${shotHtml ? `<h3>剧照</h3><div class="kb-shots">${shotHtml}</div>` : ""}
          ${genres.length ? `<h3>类型</h3><div class="kb-chips">${genres.map(t => `<span>${esc(t)}</span>`).join("")}</div>` : ""}
          ${seriesChips.length ? `<h3>系列与厂牌</h3><div class="kb-chips">${seriesChips.map(t => `<span>${esc(t)}</span>`).join("")}</div>` : ""}
        </div>
      </div>
    </div>`;
  return html;
}
