import "./styles.css";
import { api } from "../../shared/src/index";
import { initGaps } from "./gaps";
import { renderStatusTabs, renderChips, initTasks } from "./tasks";
import { initData } from "./data";
import { initSettings } from "./settings";
import { initEmby } from "./emby";
import { bindPlayer, openAdminDetail, adMdcClass, initDetail } from "./detail";
import { MDC_ST, openMdcDetail, closeMdcDetail, bindMdcDetail, initMdc } from "./mdc";
import { ensureLibs, saveLibraries, libManagerHtml, wireLibManager, wireFolderPicker, getLibs } from "./libraries";
import { initUserModalEsc } from "./users";
import {
  getCap, setCap, setCfg, getStats, setStats, currentPage, MDC_PAGES,
  applyCapabilities, route, renderTopDisk, doAction, loadStats, initRealtime, statusClass,
} from "./shell";

initMdc({
  doAction,
  statusClass,
  currentPage,
});
initDetail({
  getCap,
  getMdcSt: () => MDC_ST,
  openMdcDetail,
  closeMdcDetail,
});
bindPlayer();
bindMdcDetail();
initEmby({
  getCap,
  getLibs,
  currentPage,
  ensureLibs,
  saveLibraries,
  openAdminDetail,
  adMdcClass,
  getMdcSt: () => MDC_ST,
});
initSettings({
  getCap,
  getStats,
  setStats,
  applyCapabilities,
  currentPage,
  isMdcPage: (p: string) => MDC_PAGES.includes(p),
  ensureLibs,
  libManagerHtml,
  wireLibManager,
});
initTasks({
  getStats,
  doAction,
  loadStats,
  statusClass,
  openMdcDetail,
});
initData({
  setCfg,
  renderTopDisk,
});
initGaps({
  currentPage,
  ensureLibs,
  getLibs,
  openDetail: openAdminDetail,
});

(async () => {
  let me: any = null;
  try {
    me = await api("/api/me");
  } catch (e: any) {
    location.href = "/";
    return;
  }
  if (me && me.auth) {
    const who = document.getElementById("whoami");
    if (who) who.textContent = `${me.display_name || me.user} · ${me.role_name || me.role}`;
    const lb = document.getElementById("logoutBtn") as HTMLButtonElement | null;
    if (lb) {
      lb.style.display = "";
      lb.onclick = async () => {
        try { await api("/api/logout", { method: "POST" }); } catch (e) {}
        location.href = "/";
      };
    }
    if (!(me.permissions || []).includes("user.manage")) {
      document.querySelectorAll('.sitem[data-page="users"]').forEach(x => { (x as HTMLElement).style.display = "none"; });
    }
  }
  initUserModalEsc();
  try {
    const cap = await api("/api/capabilities");
    setCap(Object.assign({ mdc: true, emby: true }, cap));
  } catch (e) {}
  applyCapabilities();
  wireFolderPicker();
  route();
  initRealtime();
  if (getCap().mdc) loadStats().then(() => {
    if (currentPage() === "tasks") { renderStatusTabs(); renderChips(); }
  });
  api("/api/config").then(d => { setCfg(d); renderTopDisk(); }).catch(() => {});
})();
