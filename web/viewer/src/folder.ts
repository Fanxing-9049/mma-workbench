// @ts-nocheck
import { $, esc, api } from "../../shared/src/index";

let deps = null;
export function initFolder(d){ deps = d; }

export async function startFolderItem(lib, rel, verFile){
  $("ptitle").textContent = "加载中…";
  $("pfoot").textContent = "";
  deps.setSubIdx(0);
  deps.destroy();
  try {
    const d = await api(`/api/lib/play?lib=${encodeURIComponent(lib)}&rel=${encodeURIComponent(rel)}` + (verFile ? "&ver=" + encodeURIComponent(verFile) : ""));
    const PLAYER = d; PLAYER.baseId = d.id; PLAYER.ver = verFile || ""; PLAYER.kind = "folder"; deps.setPlayer(PLAYER);
    $("ptitle").textContent = d.name || rel;
    $("pdetail").style.display = "none";
    if ($("aEmby")) $("aEmby").style.display = "none";
    deps.renderVersions();
    deps.renderSubs();
    deps.mount(d.src, d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
  } catch(e){ $("ptitle").textContent = "打开失败"; $("pfoot").textContent = e.message; }
}
export async function openFolderPlayer(lib, rel, verFile){
  const m = $("pmodal"); if (!m) return;
  m.classList.add("show");
  $("ptitle").textContent = "加载中…"; $("pfoot").textContent = "";
  $("pdetail").style.display = "none";
  if ($("aEmby")) $("aEmby").style.display = "";
  if ($("pver")){ $("pver").style.display = "none"; $("pver").innerHTML = ""; }
  if ($("psub")){ $("psub").style.display = "none"; $("psub").innerHTML = ""; }
  if ($("pepbadge")){ $("pepbadge").style.display = "none"; $("pepbadge").innerHTML = ""; }
  if ($("pfile")) $("pfile").innerHTML = "";
  deps.setPL({ items: [], idx: 0, sid: "", folder: true });
  deps.renderEngines();
  try {
    const d = await api(`/api/lib/play?lib=${encodeURIComponent(lib)}&rel=${encodeURIComponent(rel)}` + (verFile ? "&ver=" + encodeURIComponent(verFile) : ""));
    const PL = { items: d.playlist || [], idx: d.index || 0, sid: "", folder: true }; deps.setPL(PL);
    const sel = $("pfile");
    if (sel){
      sel.innerHTML = PL.items.map((x, i) => `<option value="${i}">${esc(x.name || x.rel)}</option>`).join("");
      sel.value = String(PL.idx);
      sel.onchange = () => deps.playItem(+sel.value);
    }
    const PLAYER = d; PLAYER.baseId = d.id; PLAYER.ver = verFile || ""; PLAYER.kind = "folder"; deps.setPlayer(PLAYER);
    $("ptitle").textContent = d.name || rel;
    deps.setSubIdx(0);
    deps.renderVersions();
    deps.renderSubs();
    deps.mount(d.src, d.position_ticks / 1e7, d);
    if (d.offline) $("pfoot").textContent += ($("pfoot").textContent ? " · " : "") + "本地直读";
  } catch(e){ $("ptitle").textContent = "打开失败"; $("pfoot").textContent = e.message; }
}


