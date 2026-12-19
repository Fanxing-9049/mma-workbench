// @ts-nocheck
import { api, toast } from "../../shared/src/index";

export function seriesBindActions(d, root, rerender){
  const fav = root.querySelector("[data-se-fav]");
  const wch = root.querySelector("[data-se-watched]");
  const paint = (btn, on, onHtml, offHtml) => {
    if (!btn) return;
    btn.classList.toggle("on", !!on);
    btn.innerHTML = on ? onHtml : offHtml;
  };
  paint(fav, d.favorite, "✓ 已收藏", "＋ 收藏");
  paint(wch, d.played, "● 已看", "○ 标为已看");
  const toggle = async (btn, onAct, act, onHtml, offHtml, key) => {
    if (!btn || btn.disabled) return;
    const on = !!d[key];
    btn.disabled = true;
    try {
      await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id:d.id, action: on ? onAct : act }) });
      d[key] = !on;
      if (key === "played" && d.episode_mode){
        (d.versions || []).forEach(v => {
          v.played = d.played;
          if (d.played){ v.progress_ms = 0; v.progress_pct = 0; }
        });
      }
      paint(btn, d[key], onHtml, offHtml);
      if (key === "played" && rerender) rerender();
    } catch(e){ toast("操作失败：" + e.message, true); }
    btn.disabled = false;
  };
  if (fav) fav.onclick = () => toggle(fav, "unfavorite", "favorite", "✓ 已收藏", "＋ 收藏", "favorite");
  if (wch) wch.onclick = () => toggle(wch, "unplayed", "played", "● 已看", "○ 标为已看", "played");
}
export function seriesBindFileActions(d, root, rerender){
  root.querySelectorAll("[data-se-file-act]").forEach(btn => {
    btn.onclick = async (e) => {
      e.preventDefault(); e.stopPropagation();
      if (btn.disabled) return;
      const fid = Number(btn.dataset.seFileId);
      const v = (d.versions || []).find(x => Number(x.file_id) === fid);
      if (!v) return;
      const key = btn.dataset.seFileAct;
      const on = key === "played" ? !!v.played : !!v.favorite;
      const action = key === "played" ? (on ? "unplayed" : "played") : (on ? "unfavorite" : "favorite");
      btn.disabled = true;
      try {
        await api("/api/emby/action", { method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({ id:d.id, action, file_id: fid }) });
        v[key] = !on;
        if (key === "played" && v.played){ v.progress_ms = 0; v.progress_pct = 0; }
        d.played = (d.versions || []).length > 0 && (d.versions || []).every(x => x.played);
        if (rerender) rerender();
      } catch(err){ toast("操作失败：" + err.message, true); btn.disabled = false; }
    };
  });
}
