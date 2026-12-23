import { initHome, renderOverview } from "./home";
import { renderKkbHero } from "./hero";
import { renderFavorites } from "./favorites";
import { renderContinue } from "./continue";

export interface OverviewDeps {
  currentPage: () => string;
  ensureLibs: () => Promise<any>;
  openFolderDetail: (lib: any, rel: any) => any;
  openFolderPlayer: (lib: any, rel: any, verFile?: any) => any;
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
  startRail: (track: any) => any;
}

export function initOverview(d: OverviewDeps): void {
  initHome(d);
}

export { renderOverview, renderFavorites, renderContinue, renderKkbHero };
