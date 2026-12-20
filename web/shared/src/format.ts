export const esc = (s: unknown): string =>
  String(s == null ? "" : s).replace(/[&<>"']/g, c => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" }[c] as string));

export const fmtDur = (d: number | null | undefined): string =>
  d == null ? "" : (d >= 60 ? (d / 60).toFixed(1) + "m" : d.toFixed(1) + "s");

export const fmtBytes = (b: number | null | undefined): string => {
  if (b == null) return "—";
  const u = ["B", "KB", "MB", "GB", "TB"];
  let i = 0, v = b;
  while (v >= 1024 && i < u.length - 1) { v /= 1024; i++; }
  return (i === 0 ? v : v.toFixed(1)) + " " + u[i];
};

export const fmtNum = (n: number | string | null | undefined): string =>
  n == null ? "—" : Number(n).toLocaleString("en-US");

export const fmtTime = (s: string | null | undefined): string =>
  s ? String(s).replace("T", " ").slice(5, 19) : "";
