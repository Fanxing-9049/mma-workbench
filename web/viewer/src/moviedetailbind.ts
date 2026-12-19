// @ts-nocheck
import { $, esc, api, toast } from "../../shared/src/index";
import { movieResText } from "./moviedetailview";

export interface MovieBindDeps {
  getState: () => any;
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
}

let deps: MovieBindDeps;

export function initMovieDetailBind(d: MovieBindDeps): void {
  deps = d;
}

export function bindMovieDetail(d, id){
  const playSel = () => {
    const s = deps.getState();
    if (!s) return;
    const v = (s.d.versions || [])[s.sel];
    const dd = s.d;
    if (!v){ deps.openPlayer(dd.id); return; }
    if (String(v.id) !== String(dd.id)) deps.openPlayer(v.id);
    else if (!v.current) deps.openPlayer(dd.id, "", v.file);
    else deps.openPlayer(dd.id);
  };
  $("kbPlay").onclick = playSel;
  const back = $("kbBack");
  if (back) back.onclick = () => { if (history.length > 1) history.back(); else location.hash = "#/"; };
  const vers = $("kbVers");
  const vs = d.versions || [];
  if (vers) vers.querySelectorAll(".kb-ver").forEach(b => b.onclick = () => {
    const s = deps.getState();
    if (!s) return;
    s.sel = +b.dataset.i;
    vers.querySelectorAll(".kb-ver").forEach(x => x.classList.toggle("on", x === b));
    const mt = document.querySelector(".kb-meta span:nth-child(5)");
    if (mt) mt.textContent = movieResText(vs[s.sel], !!s.d.episode_mode);
  });
  const toggleAct = async (btn, act, onAct, onHtml, offHtml) => {
    if (!btn || btn.disabled) return;
    const on = btn.classList.contains("on");
    btn.disabled = true;
    try {
      await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id, action: on ? onAct : act }) });
      btn.classList.toggle("on", !on);
      btn.innerHTML = on ? offHtml : onHtml;
    } catch(e){ toast("操作失败：" + e.message, true); }
    btn.disabled = false;
  };
  const fav = $("kbFav"), wch = $("kbWatched");
  if (fav && d.favorite){ fav.classList.add("on"); fav.innerHTML = "<b>✓</b>已收藏"; }
  if (wch && d.played){ wch.classList.add("on"); wch.innerHTML = "<b>●</b>已看"; }
  if (fav) fav.onclick = () => toggleAct(fav, "favorite", "unfavorite", "<b>✓</b>已收藏", "<b>＋</b>收藏");
  if (wch) wch.onclick = () => toggleAct(wch, "played", "unplayed", "<b>●</b>已看", "<b>○</b>标为已看");
  const light = src => {
    const el = document.createElement("div");
    el.className = "kb-light";
    el.innerHTML = `<img src="${esc(src)}" alt="">`;
    el.onclick = () => el.remove();
    document.body.appendChild(el);
  };
  const poster = $("kbPoster");
  if (poster) poster.onclick = () => light(poster.src);
  document.querySelectorAll(".kb-shot").forEach(x => x.onclick = () => light(x.dataset.src));
}
