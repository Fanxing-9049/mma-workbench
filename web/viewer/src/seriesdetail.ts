// @ts-nocheck
import { initSeriesNav } from "./seriesnav";

export interface SeriesDetailDeps {
  currentPage: () => string;
  currentMovieRoute: () => any;
  openPlayer: (id: any, detailUrl?: any, verFile?: any) => any;
}

let SERIES_STATE = null;

export function clearSeriesState(): void {
  SERIES_STATE = null;
}

export function setSeriesState(v: any): void {
  SERIES_STATE = v;
}

export function initSeriesDetail(d: SeriesDetailDeps): void {
  initSeriesNav({
    openPlayer: d.openPlayer,
    getState: () => SERIES_STATE,
    currentPage: d.currentPage,
    currentMovieRoute: d.currentMovieRoute,
  });
}

export {
  seriesSeasonLabel, seriesBaseName, seriesGroups, seriesThumb, seriesFileMeta,
  seriesSeasonRoute, seriesEpisodeRoute, seriesPct, seriesEpActs, seriesEpisodeCard,
} from "./serieshelpers";
export { seriesBindActions } from "./seriesactions";
export { seriesBindNav } from "./seriesnav";
