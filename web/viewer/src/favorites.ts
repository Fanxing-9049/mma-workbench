// @ts-nocheck
import { $, esc, fmtNum, api, toast } from "../../shared/src/index";
import { libCard } from "./library";

/* ---------- 收藏页 ---------- */
let FAVSTATE = null;
function favCard(it, st){
  let html = libCard(it, st);
  html = html.replace('class="lcard"', 'class="lcard favcard"');
  html = html.replace('<div class="rimg">', `<div class="rimg"><button class="favbtn" type="button" data-unfav="${esc(it.id)}" title="取消收藏" aria-label="取消收藏">♥</button>`);
  return html;
}
async function favLoadNext(reset){
  const st = FAVSTATE; if (!st || st.loading || (!reset && st.done)) return;
  st.loading = true;
  const page = reset ? 1 : st.page + 1;
  const more = $("favMore");
  if (more) more.innerHTML = '<span style="color:var(--dim2);font-size:12px">加载中…</span>';
  try {
    const d = await api(`/api/favorites?page=${page}&size=${st.size}`);
    if (FAVSTATE !== st) return;
    const items = d.items || [];
    const wrap = $("favGrid"); if (!wrap) return;
    if (reset) wrap.innerHTML = "";
    if (!items.length && reset) wrap.innerHTML = '<div class="empty" style="grid-column:1/-1">还没有收藏影片，去影片详情页点「＋ 收藏」吧</div>';
    else if (items.length) wrap.insertAdjacentHTML("beforeend", items.map(it => favCard(it, st)).join(""));
    if (reset) st.items = [];
    st.items = st.items.concat(items);
    st.page = page;
    st.total = d.total || 0;
    st.loaded = st.items.length;
    st.done = st.loaded >= st.total || items.length < st.size;
    const sub = $("favSub");
    if (sub) sub.textContent = `${fmtNum(st.total)} 部收藏` + (st.loaded < st.total ? ` · 已加载 ${fmtNum(st.loaded)} 部` : "");
    if (more){
      more.innerHTML = st.done ? (st.total ? '<span style="color:var(--dim2);font-size:12px">已全部加载</span>' : "")
        : `<button class="btn" id="favMoreBtn">加载更多（剩余 ${fmtNum(Math.max(0, st.total - st.loaded))}）</button>`;
      const mb = $("favMoreBtn"); if (mb) mb.onclick = () => favLoadNext(false);
    }
  } catch(e){
    if (more) more.innerHTML = `<span style="color:var(--bad);font-size:12px">加载失败：${esc(e.message)}</span>`;
  } finally {
    st.loading = false;
  }
}
export async function renderFavorites(){
  const c = $("content");
  c.innerHTML = `<div class="pagehead"><div class="eyebrow">FAVORITES</div><div class="h1">我的收藏</div><div class="sub" id="favSub">加载中…</div></div><div class="panel" style="padding:14px"><div class="lgrid" id="favGrid"><div class="loading" style="grid-column:1/-1">加载中…</div></div></div><div id="favMore" style="text-align:center;padding:14px 0 24px"></div>`;
  const grid = $("favGrid");
  if (!grid) return;
  grid.addEventListener("click", async e => {
    const ub = e.target.closest("[data-unfav]");
    if (ub){
      e.preventDefault(); e.stopPropagation();
      if (ub.disabled) return;
      ub.disabled = true;
      try {
        await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id: ub.dataset.unfav, action: "unfavorite" }) });
        const card = ub.closest(".lcard"); if (card) card.remove();
        if (FAVSTATE){
          const id = ub.dataset.unfav;
          FAVSTATE.items = (FAVSTATE.items || []).filter(x => String(x.id) !== String(id));
          FAVSTATE.total = Math.max(0, FAVSTATE.total - 1);
          FAVSTATE.loaded = Math.max(0, FAVSTATE.loaded - 1);
          if (FAVSTATE.total === 0){ renderFavorites(); }
          else {
            const sub = $("favSub");
            if (sub) sub.textContent = `${fmtNum(FAVSTATE.total)} 部收藏` + (FAVSTATE.loaded < FAVSTATE.total ? ` · 已加载 ${fmtNum(FAVSTATE.loaded)} 部` : "");
          }
        }
        toast("已取消收藏");
      } catch(err){ ub.disabled = false; toast("操作失败：" + (err.message || err), true); }
      return;
    }
    const a = e.target.closest(".lcard");
    if (!a || !a.dataset.id) return;
    if (e.ctrlKey || e.metaKey || e.shiftKey) return;
    e.preventDefault();
    location.hash = "#/movie/" + encodeURIComponent(a.dataset.id);
  });
  FAVSTATE = { page: 0, size: 60, total: 0, loaded: 0, loading: false, done: false, items: [] };
  await favLoadNext(true);
}
