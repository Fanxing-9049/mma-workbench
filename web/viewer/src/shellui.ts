// @ts-nocheck
import { $ } from "../../shared/src/index";

/* ================= base helpers ================= */
/* ---------- 服务端登录 ---------- */
(function(){
  const gate = $("loginGate"), form = $("loginForm"), err = $("lgErr");
  if (!gate || !form) return;
  form.addEventListener("submit", async e => {
    e.preventDefault();
    const u = $("lgUser").value.trim(), p = $("lgPass").value;
    const btn = form.querySelector("button[type=submit]");
    if (err) err.classList.remove("show");
    if (btn) btn.disabled = true;
    try {
      const r = await fetch("/api/login", {
        method: "POST",
        headers: {"Content-Type": "application/json"},
        body: JSON.stringify({user: u, pass: p})
      });
      const d = await r.json().catch(() => ({}));
      if (!r.ok || !d.ok) throw new Error(d.error || "用户名或密码错误");
      if (d.must_change_pw) {
        const { changePasswordPrompt } = await import("../../shared/src/index");
        const ok = await changePasswordPrompt("首次登录需要修改密码");
        if (!ok) { if (btn) btn.disabled = false; return; }
      }
      location.reload();
    } catch (ex) {
      if (err){ err.textContent = ex.message || "用户名或密码错误"; err.classList.add("show"); }
      if (btn) btn.disabled = false;
      $("lgPass").focus(); $("lgPass").select();
    }
  });
})();

/* ================= theme ================= */
const THM_KEY = "mma_theme";
let THM = localStorage.getItem(THM_KEY) || "system";
const _mq = window.matchMedia("(prefers-color-scheme: dark)");
function applyTheme(){
  const dark = THM === "dark" || (THM === "system" && _mq.matches);
  document.documentElement.dataset.theme = dark ? "dark" : "light";
  const s = $("thm"); if (s) s.value = THM;
}
if (_mq.addEventListener) _mq.addEventListener("change", () => { if (THM === "system") applyTheme(); });
applyTheme();

if ($("thm")) $("thm").onchange = e => { THM = e.target.value; localStorage.setItem(THM_KEY, THM); applyTheme(); };
