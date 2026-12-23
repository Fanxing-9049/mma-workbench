import { $, esc } from "../../shared/src/index";

export interface LibCardDeps {
  getCap: () => any;
  getState: () => any;
}

let deps: LibCardDeps;
let LIBCARD_STYLE = "home";
try { if (localStorage.getItem("mma_libcard_style") === "emby") LIBCARD_STYLE = "emby"; } catch(e){}

export function initLibCard(d: LibCardDeps): void {
  deps = d;
}

function libCardTitle(it){
  const raw = String(it.name || "(无名称)");
  const num = String(it.num || "");
  if (num && raw.toUpperCase().startsWith(num.toUpperCase())){
    const rest = raw.slice(num.length).replace(/^[\s\-_:：·]+/, "");
    if (rest) return rest;
  }
  return raw;
}
function libCardAttrs(it, st){
  if (!it.id && it.rel !== undefined){
    return `href="#" data-rel="${esc(it.rel)}" data-lib="${esc(st.lib)}"`;
  }
  if (it.id){
    return `href="#/movie/${encodeURIComponent(it.id)}" data-id="${esc(it.id)}"`;
  }
  return `href="${esc(it.poster || "#")}" target="_blank" rel="noopener"`;
}
function libCardFields(){
  const cap = deps.getCap();
  const raw = cap && cap.lib_card_fields != null ? String(cap.lib_card_fields) : "num,title,date";
  return new Set(raw.split(",").map(x => x.trim()).filter(Boolean));
}
function libCardDate(it){
  const p = String(it.premiere || "").trim();
  if (p && p !== "0000-00-00") return p;
  const y = Number(it.year || 0);
  return y > 0 ? String(y) : "";
}
function libCardHome(it, st){
  const p = it.poster || "";
  const img = p ? `<img src="${esc(p)}" loading="lazy" alt="" draggable="false">` : '<div class="libnoimg">无海报</div>';
  const num = String(it.num || "");
  const title = libCardTitle(it);
  return `<a class="lcard lcard-home" ${libCardAttrs(it, st)} title="${esc(it.name || "(无名称)")}"><div class="rimg">${img}<span class="rcap">${num ? `<span class="rnum">${esc(num)}</span>` : ""}<span class="rtitle">${esc(title)}</span></span></div></a>`;
}
function libCardEmby(it, st){
  const p = it.poster || "";
  const img = p ? `<img src="${esc(p)}" loading="lazy" alt="" draggable="false">` : '<div class="libnoimg">无海报</div>';
  const f = libCardFields();
  const num = String(it.num || "").trim();
  const title = libCardTitle(it);
  const parts = [];
  if (f.has("num") && num) parts.push(`<span class="rnum">${esc(num)}</span>`);
  if (f.has("title")) parts.push(`<span class="rtitle">${esc(title)}</span>`);
  const line1 = parts.length ? `<div class="rline1">${parts.join("")}</div>` : "";
  const line2 = f.has("date") ? `<div class="rdate">${esc(libCardDate(it) || "—")}</div>` : "";
  return `<a class="lcard lcard-emby" ${libCardAttrs(it, st)} title="${esc(it.name || "(无名称)")}"><div class="rimg">${img}</div><div class="rbody">${line1}${line2}</div></a>`;
}
export function libCardForLib(it, st){
  return libCardEmby(it, st);
}
function libStyleSync(){
  const bar = $("libStyleBar"); if (!bar) return;
  bar.querySelectorAll("[data-cardstyle]").forEach(b => {
    const on = b.dataset.cardstyle === LIBCARD_STYLE;
    b.classList.toggle("on", on);
    b.setAttribute("aria-pressed", on ? "true" : "false");
  });
  const grid = $("libGrid");
  if (grid){
    grid.classList.toggle("style-home", LIBCARD_STYLE === "home");
    grid.classList.toggle("style-emby", LIBCARD_STYLE === "emby");
  }
}
export function libStyleSet(style){
  LIBCARD_STYLE = style === "emby" ? "emby" : "home";
  try { localStorage.setItem("mma_libcard_style", LIBCARD_STYLE); } catch(e){}
  libStyleSync();
  const grid = $("libGrid");
  const st = deps.getState();
  if (grid && st && st.items){
    grid.innerHTML = st.items.map(it => libCardForLib(it, st)).join("");
  }
}
export function libCard(it, st){
  if (!it.id && it.rel !== undefined){
    const p = it.poster || "";
    return `<a class="lcard" href="#" data-rel="${esc(it.rel)}" data-lib="${esc(st.lib)}" title="${esc(it.name)}"><div class="rimg">${p ? `<img src="${esc(p)}" loading="lazy" alt="" draggable="false">` : ""}${it.num ? `<span class="rnumtag">${esc(it.num)}</span>` : `<span class="rlib">${esc(it.lib || st.lib)}</span>`}</div><div class="rtitle">${esc(it.name || "(无名称)")}</div></a>`;
  }
  const url = it.id ? `http://${location.hostname}:8099/web/index.html#!/item?id=${encodeURIComponent(it.id)}${st.sid ? "&serverId=" + encodeURIComponent(st.sid) : ""}` : (it.poster || "#");
  const pa = it.id ? `data-id="${esc(it.id)}" data-url="${esc(url)}"` : `target="_blank" rel="noopener"`;
  return `<a class="lcard" href="${esc(url)}" ${pa} title="${esc(it.name)}"><div class="rimg">${it.poster ? `<img src="${esc(it.poster)}" loading="lazy" alt="" draggable="false">` : ""}${it.num ? `<span class="rnumtag">${esc(it.num)}</span>` : `<span class="rlib">${esc(it.lib || st.lib)}</span>`}</div><div class="rtitle">${esc(it.name || "(无名称)")}</div></a>`;
}
