import { $ } from "./dom";

let toastTimer: ReturnType<typeof setTimeout> | undefined;

export function toast(msg: string, bad?: boolean): void {
  const t = $("toast");
  if (!t) return;
  t.textContent = msg;
  t.className = "toast show" + (bad ? " bad" : "");
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { t.className = "toast"; }, 3000);
}
