// @ts-nocheck
import { seriesGroups, setSeriesState } from "./seriesdetail";
import { renderSeriesHome } from "./serieshome";
import { renderSeriesSeason } from "./seriesseason";
import { renderSeriesEpisode } from "./seriesepisode";

export function renderSeriesRoute(d, shots, r){
  setSeriesState({ d, r });
  const groups = seriesGroups(d);
  if (r.view === "season") return renderSeriesSeason(d, groups, r, shots, () => renderSeriesRoute(d, shots, r));
  if (r.view === "episode") return renderSeriesEpisode(d, groups, r, shots, () => renderSeriesRoute(d, shots, r));
  return renderSeriesHome(d, groups, r, shots, () => renderSeriesRoute(d, shots, r));
}
