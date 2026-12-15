#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""MMA 媒体库工作台 —— 只读 mdc_ng.db 的补充工作台（左侧栏 + 概览/刮削记录/演员/数据源/设置/日志）
用法: python3 mdc_dashboard.py   (默认监听 0.0.0.0:9210)
"""
import html
import http.client
import json
import mimetypes
import os
import re
import shutil
import sqlite3
import threading
import time
import urllib.error
import urllib.parse
from concurrent.futures import ThreadPoolExecutor
import urllib.request
from datetime import datetime
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

APP_DIR = os.path.dirname(os.path.abspath(__file__))
VERSION = "1.0.6"
HTML = os.path.join(APP_DIR, "mma.html")
PORT = int(os.environ.get("MMA_PORT", "9212"))
HOST = os.environ.get("MMA_HOST", "0.0.0.0")
DATA_DIR = os.environ.get("MMA_DATA_DIR", os.path.join(APP_DIR, "data"))
CONFIG_FILE = os.environ.get("MMA_CONFIG") or os.path.join(DATA_DIR, "mma_config.json")
PROGRESS_FILE = os.environ.get("MMA_PROGRESS") or os.path.join(DATA_DIR, "progress.json")
DB = os.environ.get("MMA_MDC_DB", "/mdc/mdc_ng.db")
MDC_API = os.environ.get("MMA_MDC_API", "http://mdc:9207")
ACTOR_PHOTOS = os.environ.get("MMA_ACTOR_PHOTOS", "/mdc/actor_photos")
CONFIG_JSON = os.environ.get("MMA_MDC_CONFIG", "/mdc/config.json")


def _parse_kv_pairs(text, sep=";"):
    out = []
    for seg in (text or "").split(sep):
        if "=" in seg:
            k, v = seg.split("=", 1)
            if k.strip() and v.strip():
                out.append((k.strip(), v.strip()))
    return out


# 容器/Emby 路径前缀 -> 宿主(本机)路径；Docker 里用 MMA_PATH_MAP="/av1/=/media/115/;/av/=/media/cloud/" 覆盖
PATH_MAP = _parse_kv_pairs(os.environ.get("MMA_PATH_MAP") or
                           "/av1/=/media/115/")
for _i, (_a, _b) in enumerate(PATH_MAP):
    if not _a.endswith("/"):
        _a += "/"
    if not _b.endswith("/"):
        _b += "/"
    PATH_MAP[_i] = (_a, _b)

DISKS = _parse_kv_pairs(os.environ.get("MMA_DISKS") or
                        "媒体库=/media/115")

STATUS = {-2: "已终止", -1: "失败", 0: "等待中", 1: "处理中", 2: "已完成", 3: "整理等待", 4: "整理中", 5: "已跳过"}
STATUS_GROUP = {
    "all": None,
    "waiting": [0, 3],
    "processing": [1, 4],
    "done": [2],
    "failed": [-1],
    "aborted": [-2],
    "skipped": [5],
}
TRIGGER = {0: "手动", 1: "监控"}
LINK = {0: "硬链", 1: "复制", 2: "移动", 3: "原地", 4: "软链"}

FILTERS = {
    "all": "1=1",
    "invalid": "(coalesce(actors,'') = '' or coalesce(title,'') = '' or coalesce(number,'') = '')",
    "no_actors": "(actors is null or actors = '')",
    "no_title": "(title is null or title = '')",
    "no_poster": "(image_result is null or image_result = '' or image_result = '{}')",
    "no_meta": "(metadata is null or metadata = '' or metadata = '{}')",
    "error": "(error_message is not null and error_message != '')",
}
MISSING_KEYS = ["invalid", "no_poster", "no_meta", "error"]

# ---- Emby 对接（只读 library.db + API 操作） ----
EMBY = os.environ.get("MMA_EMBY_URL", "http://emby:8096")
EMBY_DB = os.environ.get("MMA_EMBY_DB", "/emby/library.db")
AUTH_DB = os.environ.get("MMA_EMBY_AUTH_DB", "/emby/authentication.db")
PS_DB = os.environ.get("MMA_PS_DB", "/ps2115/ps.db")
JAV_WHERE = "(Path like '/Media/115/R+18/JAV/%' or Path like '/Media/115/R+18/大洋马%')"
EMBY_MEDIA_PREFIX = os.environ.get("MMA_EMBY_MEDIA_PREFIX", "/Media/115/")
EMBY_MEDIA_HOST = os.environ.get("MMA_EMBY_MEDIA_HOST", "/media/115/")
# 媒体代理允许转发的上游主机；留空 = 不限制（仅内网自用）
PROXY_ALLOW = set(x.strip() for x in (os.environ.get("MMA_PROXY_ALLOW") or "").split(",") if x.strip())
EMBY_FILTERS = {
    "any": "(Overview is null or Overview = '' or Images is null or Images = '' or Images not like '%Primary%')",
    "overview": "(Overview is null or Overview = '')",
    "poster": "(Images is null or Images = '' or Images not like '%Primary%')",
    "all": "1=1",
}
_EMBY_OV = {"t": 0.0, "v": None}
_EMBY_OV_TTL = 120.0
_MDC_DIRS = {"t": 0.0, "v": None}
_MDC_DIRS_TTL = 120.0
_EMBY_TOKEN = {"t": 0.0, "v": ""}
_ITEMS_CACHE = {}
_HOME_LATEST = {"t": 0.0, "v": None}
_HOME_LATEST_TTL = 60.0
_HOME_MDC = {"t": 0.0, "v": None}
_EMBY_SID = {"v": ""}
_EMBY_UID = {"v": ""}
_EMBY_UTOK = {"v": "", "t": 0.0}
_HOME_MDC_TTL = 60.0

_STATS = {"t": 0.0, "v": None}
_STATS_TTL = 60.0


def db():
    c = sqlite3.connect("file:%s?mode=ro" % DB, uri=True, timeout=5)
    c.row_factory = sqlite3.Row
    return c


def parse_iso(s):
    if not s:
        return None
    s = re.sub(r"(\.\d{6})\d+", r"\1", s)
    try:
        return datetime.fromisoformat(s)
    except Exception:
        return None


def host_path(p):
    for pre, host in PATH_MAP:
        if p.startswith(pre):
            return host + p[len(pre):]
    return None


def cat_text(cat):
    if not cat:
        return ""
    if isinstance(cat, str):
        return cat
    if isinstance(cat, dict):
        for k, v in cat.items():
            if isinstance(v, dict):
                t = cat_text(v)
                return (k + "/" + t) if t else str(k)
            if v is not None:
                return str(v)
            return str(k)
    return ""


def row_to_item(r):
    d = dict(r)
    try:
        ir = json.loads(d.get("image_result") or "{}") or {}
    except Exception:
        ir = {}
    try:
        pr = json.loads(d.get("parse_result") or "{}") or {}
    except Exception:
        pr = {}
    try:
        md = json.loads(d.get("metadata") or "{}") or {}
    except Exception:
        md = {}
    em = pr.get("extra_meta") or {}
    target = d.get("target_path") or d.get("source_path") or ""
    a, b = parse_iso(d.get("started_at") or d.get("created_at")), parse_iso(d.get("end_at"))
    dur = round((b - a).total_seconds(), 2) if (a and b) else None
    poster = ir.get("poster") or ""
    scrape = d.get("target_path") or d.get("target_dir") or ""
    return {
        "id": d["id"],
        "number": d.get("number") or "",
        "title": d.get("title") or md.get("Title") or "",
        "actors": d.get("actors") or "",
        "series": md.get("Series") or "",
        "poster": poster,
        "dir": os.path.dirname(target),
        "file": os.path.basename(target),
        "watch_dir": os.path.dirname(d.get("source_path") or ""),
        "scrape_dir": os.path.dirname(scrape),
        "strm_dir": os.path.dirname(poster),
        "version": {
            "resolution": str(em.get("resolution") or "").lstrip("_"),
            "uncensored": bool(em.get("is_uncensored")),
            "leak": bool(em.get("is_uncensored_leak")),
            "hack": bool(em.get("is_uncensored_hack")),
            "censored": bool(em.get("is_censored")),
            "ltx": bool(em.get("is_ltx")),
            "subtitle": bool(em.get("has_subtitle")),
            "part": em.get("part") or "",
        },
        "status": d.get("status"),
        "status_text": STATUS.get(d.get("status"), str(d.get("status"))),
        "trigger_text": TRIGGER.get(d.get("trigger"), str(d.get("trigger"))),
        "link_text": LINK.get(d.get("link_mode"), str(d.get("link_mode"))),
        "subtitle": bool(em.get("has_subtitle")),
        "ltx": bool(em.get("is_ltx")),
        "category": cat_text(pr.get("category")),
        "error": d.get("error_message") or "",
        "duration": dur,
        "created_at": d.get("created_at") or "",
        "started_at": d.get("started_at") or "",
        "end_at": d.get("end_at") or "",
    }


FEATURES = {"mdc": True, "mdc_source": "auto", "mdc_detected": {}, "mdc_reason": ""}
_FEAT_LOCK = threading.Lock()


def load_mma_config():
    try:
        with open(CONFIG_FILE, "r", encoding="utf-8") as f:
            d = json.load(f)
        return d if isinstance(d, dict) else {}
    except Exception:
        return {}


def save_mma_config(cfg):
    try:
        tmp = CONFIG_FILE + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(cfg, f, ensure_ascii=False, indent=2)
        os.replace(tmp, CONFIG_FILE)
        return True
    except Exception:
        return False


def mdc_detect():
    """探测 MDCNG：mdc_ng.db 可读 且 MDC 后端 9207 可达。"""
    db_ok = False
    try:
        if os.path.isfile(DB) and os.access(DB, os.R_OK):
            c = db()
            try:
                c.execute("select 1 from task limit 1").fetchone()
                db_ok = True
            finally:
                c.close()
    except Exception:
        db_ok = False
    api_ok = False
    try:
        req = urllib.request.Request(MDC_API + "/api/tasks?limit=1")
        with urllib.request.urlopen(req, timeout=1.2) as f:
            api_ok = (f.status == 200)
    except Exception:
        api_ok = False
    return {"db": db_ok, "api": api_ok, "ok": bool(db_ok and api_ok)}


def features_info():
    libs = []
    try:
        libs = get_libraries()
    except Exception:
        pass
    emby_db_ok = os.path.isfile(EMBY_DB)
    media_roots = []
    for nm, host in DISKS:
        if os.path.isdir(host):
            media_roots.append({"name": nm, "path": host})
    for _pre, host in PATH_MAP:
        if os.path.isdir(host) and not any(x["path"] == host.rstrip("/") for x in media_roots):
            media_roots.append({"name": host.rstrip("/").split("/")[-1] or host, "path": host.rstrip("/")})
    return {"version": VERSION, "mdc": bool(FEATURES["mdc"]), "mdc_source": FEATURES["mdc_source"],
            "mdc_detected": FEATURES["mdc_detected"], "mdc_reason": FEATURES["mdc_reason"],
            "emby": emby_db_ok, "emby_db": emby_db_ok, "emby_url": EMBY, "emby_up": bool(emby_up()) if emby_db_ok else False,
            "emby_db_path": EMBY_DB, "config_file": CONFIG_FILE, "progress_file": PROGRESS_FILE,
            "data_dir": DATA_DIR, "libraries": len(libs),
            "libraries_folder": sum(1 for l in libs if l.get("source") == "folder"),
            "libraries_emby": sum(1 for l in libs if l.get("source") == "emby"),
            "first_run": len(libs) == 0, "media_roots": media_roots,
            "path_map": [{"container": a, "host": b} for a, b in PATH_MAP]}


def resolve_features():
    """优先级：环境变量 MMA_MDC > 配置文件 features.mdc > 自动探测。"""
    cfg = load_mma_config()
    env = (os.environ.get("MMA_MDC") or "").strip().lower()
    det = mdc_detect()
    val, src = None, "auto"
    if env in ("1", "true", "on", "yes"):
        val, src = True, "env"
    elif env in ("0", "false", "off", "no"):
        val, src = False, "env"
    else:
        f = (cfg.get("features") or {}).get("mdc")
        if isinstance(f, bool):
            val, src = f, "config"
    if val is None:
        val = det["ok"]
        if val:
            reason = "检测到 MDCNG（db + 9207 可用）"
        elif not det["db"]:
            reason = "未找到 mdc_ng.db"
        else:
            reason = "MDC 后端 9207 不可达"
    elif src == "env":
        reason = "由环境变量 MMA_MDC 指定"
    else:
        reason = "由配置文件指定"
    with _FEAT_LOCK:
        FEATURES.update({"mdc": bool(val), "mdc_source": src, "mdc_detected": det, "mdc_reason": reason})
    return features_info()


MDC_ONLY_ROUTES = {"/api/stats", "/api/tasks", "/api/ids", "/api/overview", "/api/actresses",
                   "/api/logs", "/api/avatar", "/api/mdc/task"}


def compute_stats():
    if not FEATURES["mdc"]:
        return {"total": 0, "status": {}, "missing": {}, "today": {}}
    c = db()
    try:
        by_status = {}
        for st, n in c.execute("select status, count(*) from task group by status"):
            by_status[int(st)] = int(n)
        groups = {
            "waiting": sum(by_status.get(s, 0) for s in STATUS_GROUP["waiting"]),
            "processing": sum(by_status.get(s, 0) for s in STATUS_GROUP["processing"]),
            "done": sum(by_status.get(s, 0) for s in STATUS_GROUP["done"]),
            "failed": sum(by_status.get(s, 0) for s in STATUS_GROUP["failed"]),
            "aborted": sum(by_status.get(s, 0) for s in STATUS_GROUP["aborted"]),
            "skipped": sum(by_status.get(s, 0) for s in STATUS_GROUP["skipped"]),
        }
        cols = ["sum(case when %s then 1 else 0 end)" % FILTERS[k] for k in MISSING_KEYS]
        row = c.execute("select count(*), %s from task" % ", ".join(cols)).fetchone()
        missing = {k: int(row[i + 1] or 0) for i, k in enumerate(MISSING_KEYS)}
        total = int(row[0] or 0)
        today = datetime.now().strftime("%Y-%m-%d")
        trow = c.execute(
            "select count(*), sum(case when status=2 then 1 else 0 end), sum(case when status=-1 then 1 else 0 end) "
            "from task where substr(coalesce(started_at, created_at),1,10) = ?",
            (today,),
        ).fetchone()
        return {
            "total": total,
            "status": groups,
            "missing": missing,
            "today": {"total": int(trow[0] or 0), "done": int(trow[1] or 0), "failed": int(trow[2] or 0)},
        }
    finally:
        c.close()


def stats_refresher():
    while True:
        if FEATURES["mdc"]:
            try:
                _STATS["v"] = compute_stats()
                _STATS["t"] = time.time()
            except Exception:
                pass
        time.sleep(_STATS_TTL)


def get_stats():
    if _STATS["v"] is None or (time.time() - _STATS["t"]) > _STATS_TTL:
        try:
            _STATS["v"] = compute_stats()
            _STATS["t"] = time.time()
        except Exception:
            pass
    return _STATS["v"] or {"total": 0, "status": {}, "missing": {}, "today": {}}


def disks_info():
    out = []
    for name, p in DISKS:
        if name == "MDC 数据" and not FEATURES["mdc"]:
            continue
        try:
            u = shutil.disk_usage(p)
            out.append({"name": name, "path": p, "total": u.total, "used": u.used, "free": u.free})
        except Exception as e:
            out.append({"name": name, "path": p, "error": str(e)})
    return out


def sanitize(obj, key=""):
    if isinstance(obj, dict):
        out = {}
        for k, v in obj.items():
            if re.search(r"(key|token|secret|password|cookie)", k, re.I) and not isinstance(v, (dict, list)):
                out[k] = "***" if v not in (None, "") else v
            else:
                out[k] = sanitize(v, k)
        return out
    if isinstance(obj, list):
        return [sanitize(v, key) for v in obj]
    return obj


def load_config():
    try:
        with open(CONFIG_JSON, "r", encoding="utf-8") as f:
            return sanitize(json.load(f))
    except Exception as e:
        return {"error": str(e)}


# ===================== Emby =====================
def emby_token():
    if _EMBY_TOKEN["v"] and time.time() - _EMBY_TOKEN["t"] < 600:
        return _EMBY_TOKEN["v"]
    tok = ""
    try:
        c = sqlite3.connect("file:%s?mode=ro" % PS_DB, uri=True, timeout=3)
        try:
            row = c.execute("select value from settings where key='emby_api_key'").fetchone()
            if row and row[0]:
                tok = row[0]
        finally:
            c.close()
    except Exception:
        pass
    _EMBY_TOKEN["v"] = tok
    _EMBY_TOKEN["t"] = time.time()
    return tok


def emby_api(path, method="GET", params=None, body=None, timeout=60, raw=False):
    p = dict(params or {})
    url = EMBY + path + ("?" + urllib.parse.urlencode(p) if p else "")
    data = None
    headers = {"X-Emby-Token": emby_token()}
    if body is not None:
        data = json.dumps(body).encode("utf-8")
        headers["Content-Type"] = "application/json"
    req = urllib.request.Request(url, data=data, method=method, headers=headers)
    with urllib.request.urlopen(req, timeout=timeout) as r:
        b = r.read()
        if raw:
            return r.status, b
        return r.status, (json.loads(b) if b else None)


def emby_db():
    if not os.path.isfile(EMBY_DB):
        raise RuntimeError("未配置 Emby 数据库（library.db）：%s" % EMBY_DB)
    c = sqlite3.connect("file:%s?mode=ro" % EMBY_DB, uri=True, timeout=5)
    c.row_factory = sqlite3.Row
    return c


def emby_db_ok():
    return os.path.isfile(EMBY_DB)


def emby_lib_name(path):
    p = path or ""
    if p.startswith("/Media/115/R+18/JAV/"):
        seg = p[len("/Media/115/R+18/JAV/"):]
        if seg:
            return "小姐姐" + seg[0]
    if p.startswith("/Media/115/R+18/大洋马"):
        return "洋马"
    return ""


DEFAULT_LIB_PATHS = {"小姐姐" + c: "/Media/115/R+18/JAV/" + c for c in "ABCDEFGHIJKLMNOPQRSTUVWXYZ"}
DEFAULT_LIB_PATHS["洋马"] = "/Media/115/R+18/大洋马"
ALL_LIBS = list(DEFAULT_LIB_PATHS.keys())
VIDEO_EXT = (".strm", ".mp4", ".mkv", ".avi", ".wmv", ".mov", ".ts", ".m2ts", ".flv", ".rmvb")


def default_libraries():
    return [{"name": n, "source": "emby", "path": p, "home_rail": True, "emby_page": True}
            for n, p in DEFAULT_LIB_PATHS.items()]


def normalize_lib_path(path, source):
    """把容器路径(/av1/...)、宿主路径、Emby 路径互转成该类型该存的路径。"""
    p = (path or "").strip().rstrip("/") or "/"
    if not p.startswith("/"):
        return None
    if source == "emby":
        if p.startswith(EMBY_MEDIA_PREFIX):
            return p
        if p.startswith(EMBY_MEDIA_HOST):
            return EMBY_MEDIA_PREFIX + p[len(EMBY_MEDIA_HOST):]
        hp = host_path(p + "/") if p != "/" else None
        if hp and hp.startswith(EMBY_MEDIA_HOST):
            return EMBY_MEDIA_PREFIX + hp[len(EMBY_MEDIA_HOST):].rstrip("/")
        return None
    # folder: 保留用户选的写法（/av1/... 容器路径或宿主路径都行）
    return p


def _clean_lib(x):
    if not isinstance(x, dict):
        return None
    name = str(x.get("name") or "").strip()[:60]
    src = str(x.get("source") or "emby").strip()
    path = str(x.get("path") or "").strip()
    if not name or src not in ("emby", "folder") or not path.startswith("/"):
        return None
    path = normalize_lib_path(path, src)
    if not path:
        return None
    return {"name": name, "source": src, "path": path,
            "home_rail": bool(x.get("home_rail", True)),
            "emby_page": bool(x.get("emby_page", src == "emby"))}


def fs_roots():
    out = []
    for pre, host in PATH_MAP:
        nm = {"av1": "115 媒体库", "av": "CloudDrive", "av2": "磁盘 av2"}.get(pre.strip("/"), pre.strip("/"))
        out.append({"name": nm, "path": "/" + pre.strip("/"), "host": host.rstrip("/")})
    out.append({"name": "根目录", "path": "/", "host": "/"})
    return [x for x in out if os.path.isdir(x["host"])]


def _display_to_host(p):
    p = (p or "/").strip() or "/"
    if p == "/":
        return "/", "/"
    if p.startswith("/vol") or p.startswith("/mnt") or p.startswith("/srv"):
        return p.rstrip("/"), p.rstrip("/")
    hp = host_path(p + "/")
    if hp:
        return p.rstrip("/"), hp.rstrip("/")
    return None, None


def fs_browse(root):
    disp, host = _display_to_host(root)
    if not host:
        return {"error": "路径不在可浏览范围（支持 /av1、/av、/av2、宿主路径）"}
    if not os.path.isdir(host):
        return {"error": "目录不存在: %s" % disp, "path": disp}
    entries = []
    try:
        with os.scandir(host) as it:
            for e in it:
                try:
                    if e.name.startswith(".") or not e.is_dir(follow_symlinks=True):
                        continue
                    entries.append({"name": e.name, "path": (disp.rstrip("/") + "/" + e.name) if disp != "/" else "/" + e.name, "is_dir": True})
                except Exception:
                    pass
    except PermissionError:
        return {"error": "无权限读取: %s" % disp, "path": disp}
    entries.sort(key=lambda x: x["name"])
    if disp == "/":
        parent = ""
    elif disp.count("/") == 1:
        parent = "/"
    else:
        parent = disp.rsplit("/", 1)[0] or "/"
    # 容器路径的上一级到根 /av1 时再上一级回 "/"
    if disp in ("/av1", "/av", "/av2"):
        parent = "/"
    return {"path": disp, "host": host, "parent": parent, "entries": entries[:1000],
            "count": len(entries), "roots": fs_roots()}


def get_libraries():
    cfg = load_mma_config()
    libs = cfg.get("libraries")
    if isinstance(libs, list):
        out, seen = [], set()
        for x in libs:
            c = _clean_lib(x)
            if c and c["name"] not in seen:
                seen.add(c["name"]); out.append(c)
        return out
    # 新装用户：配置文件里没有 libraries 也没有旧字段 → 空列表（走首次配置引导）
    if not cfg.get("emby") and not cfg.get("home"):
        return []
    # 兼容旧格式 emby.libs / home.rails
    e = (cfg.get("emby") or {}).get("libs")
    h = (cfg.get("home") or {}).get("rails")
    out = []
    for n, p in DEFAULT_LIB_PATHS.items():
        out.append({"name": n, "source": "emby", "path": p,
                    "home_rail": (n in h) if isinstance(h, list) else True,
                    "emby_page": (n in e) if isinstance(e, list) else True})
    return out


def save_libraries(libs):
    cfg = load_mma_config()
    cfg.pop("emby", None)
    cfg.pop("home", None)
    cfg["libraries"] = libs
    return save_mma_config(cfg)


def libs_state():
    return {"libraries": get_libraries()}


def emby_page_libraries():
    return [l for l in get_libraries() if l["source"] == "emby" and l["emby_page"]]


def emby_libs_where(libs=None):
    libs = libs if libs is not None else emby_page_libraries()
    pats = [l["path"].rstrip("/") + "/%" for l in libs]
    if not pats:
        return "0", []
    return "(" + " or ".join(["Path like ?"] * len(pats)) + ")", pats


def lib_of_path(path, libs):
    best, nm = "", ""
    for l in libs:
        pre = l["path"].rstrip("/") + "/"
        if path.startswith(pre) and len(pre) > len(best):
            best, nm = pre, l["name"]
    return nm or emby_lib_name(path)


def resolve_host_path(p):
    if p.startswith("/Media/"):
        return emby_host(p)
    hp = host_path(p)
    return hp if hp else p


def _find_poster(dirpath, files):
    lower = {f.lower(): f for f in files}
    for cand in ("poster.jpg", "poster.png", "poster.jpeg", "folder.jpg", "folder.png", "cover.jpg", "cover.png"):
        if cand in lower:
            return os.path.join(dirpath, lower[cand])
    for f in files:
        lf = f.lower()
        if lf.endswith((".jpg", ".jpeg", ".png")) and ("poster" in lf or "fanart" in lf):
            return os.path.join(dirpath, f)
    return ""


def _nfo_info(dirpath, files):
    import xml.etree.ElementTree as ET
    for f in files:
        if f.lower().endswith(".nfo"):
            try:
                root = ET.parse(os.path.join(dirpath, f)).getroot()
                return (root.findtext("title") or "").strip(), (root.findtext("plot") or "").strip()
            except Exception:
                return "", ""
    return "", ""


_LIB_SCAN = {}


def scan_folder_library(lib, limit=18):
    limit = max(4, min(int(limit or 18), 30))
    root = resolve_host_path(lib["path"])
    if not root or not os.path.isdir(root):
        return {"items": [], "lib": lib["name"], "ts": time.time(), "sid": "",
                "error": "路径不存在: %s" % (root or lib["path"])}
    root = root.rstrip("/") or "/"
    hit = _LIB_SCAN.get(root)
    if hit and time.time() - hit["t"] < _HOME_LATEST_TTL:
        items = hit["items"]
    else:
        items = []
        base_depth = root.count("/")
        for dirpath, dirnames, filenames in os.walk(root):
            dirnames[:] = [d for d in dirnames if not d.startswith(".")]
            if dirpath.count("/") - base_depth > 4:
                dirnames[:] = []
                continue
            vids = [f for f in filenames if f.lower().endswith(VIDEO_EXT)]
            if not vids:
                continue
            # 同一目录有本地视频时优先本地文件，strm 只作兜底
            vids.sort(key=lambda f: (f.lower().endswith(".strm"), f.lower()))
            title, plot = _nfo_info(dirpath, filenames)
            poster = _find_poster(dirpath, filenames)
            mt = 0
            try:
                mt = os.path.getmtime(os.path.join(dirpath, vids[0]))
            except Exception:
                pass
            rel = os.path.relpath(dirpath, root)
            nm = title or (os.path.basename(dirpath) if rel != "." else os.path.basename(root))
            items.append({
                "id": "", "name": nm, "lib": lib["name"], "folder": dirpath,
                "path": os.path.join(dirpath, vids[0]), "rel": rel, "mtime": mt,
                "has_poster": bool(poster), "has_overview": bool(plot), "plot": plot,
                "poster": ("/api/lib/poster?lib=%s&d=%s" % (urllib.parse.quote(lib["name"]), urllib.parse.quote(rel))) if poster else "",
            })
            dirnames[:] = []
            if len(items) >= 2000:
                break
        items.sort(key=lambda x: x["mtime"], reverse=True)
        _LIB_SCAN[root] = {"t": time.time(), "items": items}
    return {"items": items[:limit], "lib": lib["name"], "ts": time.time(), "sid": ""}


def folder_library_items(libname, page=1, size=60):
    """文件夹库分页列表（复用 scan_folder_library 的缓存）。"""
    libs = {l["name"]: l for l in get_libraries()}
    lib = libs.get(libname)
    if not lib or lib["source"] != "folder":
        return None
    scan_folder_library(lib, 30)
    root = resolve_host_path(lib["path"])
    if not root:
        return {"total": 0, "page": 1, "size": size, "items": []}
    hit = _LIB_SCAN.get(root.rstrip("/") or "/")
    items = hit["items"] if hit else []
    size = max(1, min(int(size or 60), 60))
    page = max(1, int(page or 1))
    return {"total": len(items), "page": page, "size": size, "items": items[(page - 1) * size: page * size]}


def _folder_lib_lookup(libname, rel):
    """按 库名+rel 找到文件夹库条目，返回 (lib, root, items, idx, item)。"""
    libs = {l["name"]: l for l in get_libraries()}
    lib = libs.get(libname)
    if not lib or lib["source"] != "folder":
        return None
    scan_folder_library(lib, 30)
    root = resolve_host_path(lib["path"])
    if not root:
        return None
    root = root.rstrip("/") or "/"
    hit = _LIB_SCAN.get(root)
    items = hit["items"] if hit else []
    for i, it in enumerate(items):
        if it.get("rel") == rel:
            return lib, root, items, i, it
    return None


def folder_item_versions(it):
    """同目录所有视频文件（按标签去重，本地文件优先于 strm）。"""
    folder = it.get("folder") or ""
    cur = os.path.basename(it.get("path") or "")
    out = []
    try:
        names = sorted(os.listdir(folder))
    except Exception:
        names = []
    for f in names:
        if not f.lower().endswith(VIDEO_EXT):
            continue
        hp = os.path.join(folder, f)
        if not os.path.isfile(hp):
            continue
        lab = _ver_label(f, 0, 0)
        kind = "strm" if f.lower().endswith(".strm") else "local"
        size = 0
        if kind == "local":
            try:
                size = os.path.getsize(hp)
            except Exception:
                size = 0
        rec = {"id": "", "file": f, "label": lab, "kind": kind, "size": size,
               "width": 0, "height": 0, "current": f == cur, "path": hp}
        for i, ex in enumerate(out):
            if ex["label"] == lab:
                if ex["kind"] == "strm" and kind != "strm":
                    out[i] = rec
                break
        else:
            out.append(rec)
    if out and not any(v["current"] for v in out):
        out[0]["current"] = True
    return out


def folder_play(libname, rel, ver_file=""):
    hit = _folder_lib_lookup(libname, rel)
    if not hit:
        raise ValueError("未找到该条目")
    lib, root, items, idx, it = hit
    folder = it.get("folder") or ""
    hp = it.get("path") or ""
    if ver_file:
        cand = os.path.join(folder, os.path.basename(ver_file))
        if os.path.isfile(cand):
            hp = cand
    if not hp or not os.path.isfile(hp):
        raise ValueError("文件不存在: %s" % hp)
    src = _src_for_hostfile(hp)
    if not src:
        raise ValueError("没有可播放的源")
    key = "f:%s:%s" % (libname, rel)
    pos = prog_get(key, os.path.basename(hp))
    playlist = [{"id": "f:" + urllib.parse.quote(libname, safe="") + ":" + urllib.parse.quote(x.get("rel") or "", safe=""),
                 "rel": x.get("rel") or "", "name": x.get("name") or "", "lib": libname} for x in items[:300]]
    cur_id = "f:" + urllib.parse.quote(libname, safe="") + ":" + urllib.parse.quote(rel, safe="")
    return {"ok": True, "id": cur_id, "kind": "folder", "lib": libname, "rel": rel,
            "name": it.get("name") or os.path.basename(folder), "src": src,
            "codec": "", "acodec": "", "width": 0, "height": 0,
            "container": os.path.splitext(hp)[1].lower().lstrip("."),
            "duration_ticks": 0, "position_ticks": pos, "file": os.path.basename(hp),
            "versions": folder_item_versions(it), "offline": True,
            "playlist": playlist, "index": idx}


def folder_detail(libname, rel):
    hit = _folder_lib_lookup(libname, rel)
    if not hit:
        return {"error": "not found"}
    lib, root, items, idx, it = hit
    folder = it.get("folder") or ""
    nfo = _nfo_full(folder)
    fs = []
    try:
        fs = os.listdir(folder)
    except Exception:
        pass
    poster = _find_poster(folder, fs)
    backdrop = _find_art(folder, ("fanart", "backdrop", "thumb")) or poster
    size = 0
    try:
        size = os.path.getsize(it.get("path") or "")
    except Exception:
        pass
    q = lambda p: "/api/lib/file?p=" + urllib.parse.quote(p, safe="")
    plot = nfo.get("plot") or nfo.get("outline") or it.get("plot") or ""
    plot = re.sub(r"<br\s*/?>", "\n", plot)
    plot = re.sub(r"<[^>]+>", "", plot).strip()
    return {
        "id": "f:" + urllib.parse.quote(libname, safe="") + ":" + urllib.parse.quote(rel, safe=""),
        "kind": "folder", "lib": libname, "rel": rel,
        "name": nfo.get("title") or it.get("name") or "",
        "plot": plot, "year": nfo.get("year") or "", "premiere": nfo.get("premiered") or "",
        "studio": nfo.get("studio") or "", "runtime": nfo.get("runtime") or "",
        "num": nfo.get("num") or "", "tags": nfo.get("tags") or [],
        "genres": nfo.get("genres") or [], "actors": nfo.get("actors") or [],
        "path": it.get("path") or "", "folder": folder,
        "poster": q(poster) if poster else "", "backdrop": q(backdrop) if backdrop else "",
        "has_nfo": bool(nfo), "width": 0, "height": 0, "size": size,
        "versions": folder_item_versions(it),
    }


def folder_file_bytes(libname, rel, p):
    """文件夹库图片/附件读取（realpath 限制在库根目录内）。"""
    libs = {l["name"]: l for l in get_libraries()}
    lib = libs.get(libname)
    if not lib or lib["source"] != "folder":
        return None
    root = resolve_host_path(lib["path"])
    if not root or not os.path.isdir(root):
        return None
    root = os.path.realpath(root)
    rp = os.path.realpath(p)
    if not (rp == root or rp.startswith(root + os.sep)) or not os.path.isfile(rp):
        return None
    if not rp.lower().endswith((".jpg", ".jpeg", ".png", ".webp")):
        return None
    try:
        with open(rp, "rb") as f:
            return f.read()
    except Exception:
        return None


def lib_poster_bytes(libname, rel):
    libs = {l["name"]: l for l in get_libraries()}
    lib = libs.get(libname)
    if not lib or lib["source"] != "folder":
        return None
    root = resolve_host_path(lib["path"])
    if not root or not os.path.isdir(root):
        return None
    root = os.path.realpath(root)
    d = os.path.realpath(os.path.join(root, rel or "."))
    if not (d == root or d.startswith(root + os.sep)):
        return None
    try:
        files = os.listdir(d)
    except Exception:
        return None
    p = _find_poster(d, files)
    if not p:
        return None
    try:
        with open(p, "rb") as f:
            return f.read()
    except Exception:
        return None


def emby_host(path):
    if path.startswith(EMBY_MEDIA_PREFIX):
        return EMBY_MEDIA_HOST + path[len(EMBY_MEDIA_PREFIX):]
    return path


def mdc_dir_map():
    if _MDC_DIRS["v"] is not None and time.time() - _MDC_DIRS["t"] < _MDC_DIRS_TTL:
        return _MDC_DIRS["v"]
    mp = {}
    P = "/av/115open/R+18/待整理/刮削中/刮削目录/"
    c = db()
    try:
        for tid, tp, number in c.execute(
            "select id, target_path, number from task where status=2 and target_path like ?", (P + "%",)
        ):
            d = os.path.dirname(tp).replace(P, EMBY_MEDIA_HOST + "R+18/JAV/", 1)
            mp[d] = [int(tid), number or ""]
    except Exception:
        pass
    finally:
        c.close()
    _MDC_DIRS["v"] = mp
    _MDC_DIRS["t"] = time.time()
    return mp


def _emby_lib_counts(lib):
    pat = lib["path"].rstrip("/") + "/%"
    c = emby_db()
    try:
        r = c.execute(
            "select count(*), "
            "sum(case when Images is null or Images='' or Images not like '%Primary%' then 1 else 0 end), "
            "sum(case when Overview is null or Overview='' then 1 else 0 end) "
            "from MediaItems where type=5 and Path like ?", (pat,)
        ).fetchone()
        return {"name": lib["name"], "total": int(r[0] or 0),
                "no_poster": int(r[1] or 0), "no_overview": int(r[2] or 0)}
    finally:
        c.close()


def emby_overview(force=False):
    if not force and _EMBY_OV["v"] is not None and time.time() - _EMBY_OV["t"] < _EMBY_OV_TTL:
        return _EMBY_OV["v"]
    elibs = emby_page_libraries() if emby_db_ok() else []
    libs, total, np, no = [], 0, 0, 0
    if elibs:
        try:
            with ThreadPoolExecutor(max_workers=8) as ex:
                res = list(ex.map(_emby_lib_counts, elibs))
        except Exception:
            res = []
            for l in elibs:
                try:
                    res.append(_emby_lib_counts(l))
                except Exception:
                    pass
        for x in res:
            if x["total"] <= 0:
                continue
            libs.append(x)
            total += x["total"]; np += x["no_poster"]; no += x["no_overview"]
    out = {"total": total, "no_poster": np, "no_overview": no, "libs": libs, "ts": time.time()}
    _EMBY_OV["v"] = out
    _EMBY_OV["t"] = time.time()
    return out


def emby_server_id():
    if os.environ.get("MMA_NO_EMBY") == "1":
        return ""
    if _EMBY_SID["v"]:
        return _EMBY_SID["v"]
    if time.time() - _EMBY_SID.get("t", 0) < 30:
        return ""
    try:
        _EMBY_SID["v"] = (emby_api("/System/Info", timeout=2)[1] or {}).get("Id") or ""
    except Exception:
        pass
    _EMBY_SID["t"] = time.time()
    return _EMBY_SID["v"]


_EMBY_UP = {"t": 0.0, "v": False}


def emby_up():
    """Emby 服务端是否在线（2 秒探测，结果缓存 30 秒）。"""
    if os.environ.get("MMA_NO_EMBY") == "1":
        return False
    if time.time() - _EMBY_UP["t"] < 30:
        return _EMBY_UP["v"]
    ok = False
    try:
        emby_api("/System/Info", timeout=2)
        ok = True
    except Exception:
        ok = False
    _EMBY_UP["t"] = time.time()
    _EMBY_UP["v"] = ok
    return ok


_PROG_LOCK = threading.Lock()


def _prog_load():
    try:
        with open(PROGRESS_FILE, "r", encoding="utf-8") as f:
            d = json.load(f)
            return d if isinstance(d, dict) else {}
    except Exception:
        return {}


def prog_get(iid, ver=""):
    k = str(iid) + ("|" + ver if ver else "")
    try:
        return int(_prog_load().get(k) or 0)
    except Exception:
        return 0


def prog_set(iid, ver, ticks):
    k = str(iid) + ("|" + ver if ver else "")
    with _PROG_LOCK:
        d = _prog_load()
        if ticks and ticks > 0:
            d[k] = int(ticks)
        else:
            d.pop(k, None)
        if len(d) > 3000:
            for kk in list(d)[:500]:
                d.pop(kk, None)
        try:
            tmp = PROGRESS_FILE + ".tmp"
            with open(tmp, "w", encoding="utf-8") as f:
                json.dump(d, f, ensure_ascii=False)
            os.replace(tmp, PROGRESS_FILE)
        except Exception:
            pass


def item_row(iid):
    try:
        c = emby_db()
        try:
            return c.execute(
                "select Id,Name,Path,Overview,ProductionYear,PremiereDate,RunTimeTicks,Images,Width,Height,Size,Container"
                " from MediaItems where Id=?", (iid,)).fetchone()
        finally:
            c.close()
    except Exception:
        return None


def _media_host_file(p):
    if not p:
        return ""
    if p.startswith("/Media/"):
        return emby_host(p)
    return host_path(p) or p


def _read_strm(hp):
    try:
        with open(hp, "r", encoding="utf-8", errors="replace") as f:
            for line in f:
                line = line.strip()
                if line.startswith("http://") or line.startswith("https://"):
                    return line
    except Exception:
        pass
    return ""


def _src_for_hostfile(hp):
    if hp.lower().endswith(".strm"):
        u = _read_strm(hp)
        if u:
            return "/api/emby/media?u=" + urllib.parse.quote(u, safe="")
        return ""
    return "/api/local/stream?p=" + urllib.parse.quote(hp, safe="")


def _allowed_media_file(hp):
    try:
        rp = os.path.realpath(hp)
        roots = [os.path.realpath(EMBY_MEDIA_HOST)]
        for l in get_libraries():
            if l.get("source") == "folder":
                r = resolve_host_path(l.get("path") or "")
                if r:
                    roots.append(os.path.realpath(r))
        for r in roots:
            r = r.rstrip("/")
            if rp == r or rp.startswith(r + "/"):
                return True
    except Exception:
        pass
    return False


def _ver_label(fn, w=0, h=0):
    base = os.path.splitext(os.path.basename(fn))[0]
    base = re.sub(r"\s*\([^)]*\)", "", base).strip()
    m = re.match(r"^[A-Za-z0-9]+-\d+[-_ ]+(.+)$", base)
    if m:
        return m.group(1).strip(" -_")
    if h:
        if h >= 2000:
            return "4K"
        if h >= 1000:
            return "1080p"
        if h >= 700:
            return "720p"
    return "默认"


_VER_CACHE = {}


def item_versions(iid, row=None):
    """多版本检测：同目录其他视频/strm 文件 + 同名条目在别的目录的副本。"""
    hit = _VER_CACHE.get(str(iid))
    if hit and time.time() - hit[0] < 300:
        return [dict(v) for v in hit[1]]
    if row is None:
        row = item_row(iid)
    if not row:
        return []
    out, seen = [], set()
    primary_hp = _media_host_file(row["Path"] or "")

    def add(vid, hp, w=0, h=0, size=0, label_hint=""):
        if not hp:
            return
        try:
            rp = os.path.realpath(hp)
        except Exception:
            return
        if rp in seen or not os.path.isfile(rp):
            return
        seen.add(rp)
        fn = os.path.basename(rp)
        lab = label_hint or _ver_label(fn, w or 0, h or 0)
        if not size and not fn.lower().endswith(".strm"):
            try:
                size = os.path.getsize(rp)
            except Exception:
                size = 0
        kind = "strm" if fn.lower().endswith(".strm") else "local"
        rec = {"id": str(vid), "file": fn, "label": lab, "kind": kind,
               "size": size, "width": int(w or 0), "height": int(h or 0)}
        # 同标签去重：本地文件优先于 strm 占位
        for i, ex in enumerate(out):
            if ex["label"] == lab:
                if ex["kind"] == "strm" and kind != "strm":
                    out[i] = rec
                return
        out.append(rec)

    folder = os.path.dirname(primary_hp)
    primary_fn = os.path.basename(primary_hp)
    if folder and os.path.isdir(folder):
        try:
            for f in sorted(os.listdir(folder)):
                if f.lower().endswith(VIDEO_EXT):
                    sz = int(row["Size"] or 0) if f == primary_fn else 0
                    add(row["Id"], os.path.join(folder, f), row["Width"], row["Height"], sz)
        except Exception:
            pass
    if row["Name"] and emby_db_ok():
        try:
            c = emby_db()
            try:
                rows = c.execute(
                    "select Id,Path,Width,Height,Size from MediaItems where type=5 and Name=? and Id<>?",
                    (row["Name"], row["Id"])).fetchall()
            finally:
                c.close()
            for r in rows:
                hp = _media_host_file(r["Path"] or "")
                if not hp:
                    continue
                lab = _ver_label(hp, r["Width"], r["Height"])
                parent = os.path.basename(os.path.dirname(hp))
                if parent and lab == "默认":
                    lab = "默认 · " + parent
                add(r["Id"], hp, r["Width"], r["Height"], r["Size"], lab)
        except Exception:
            pass
    cur_fn = os.path.basename(primary_hp)
    for v in out:
        v["current"] = (v["id"] == str(iid) and v["file"] == cur_fn)
    _VER_CACHE[str(iid)] = (time.time(), out)
    if len(_VER_CACHE) > 2000:
        for k in list(_VER_CACHE)[:500]:
            _VER_CACHE.pop(k, None)
    return [dict(v) for v in out]


def _nfo_full(folder):
    import xml.etree.ElementTree as ET
    try:
        fs = os.listdir(folder)
    except Exception:
        return {}
    for f in fs:
        if f.lower().endswith(".nfo"):
            try:
                root = ET.parse(os.path.join(folder, f)).getroot()
                g = lambda t: (root.findtext(t) or "").strip()
                return {
                    "title": g("title"), "plot": g("plot"), "outline": g("outline"),
                    "studio": g("studio"), "year": g("year"),
                    "premiered": g("premiered") or g("releasedate"), "runtime": g("runtime"),
                    "num": g("num"),
                    "tags": [(x.text or "").strip() for x in root.findall("tag") if (x.text or "").strip()],
                    "genres": [(x.text or "").strip() for x in root.findall("genre") if (x.text or "").strip()],
                    "actors": [(x.findtext("name") or "").strip() for x in root.findall("actor") if (x.findtext("name") or "").strip()],
                }
            except Exception:
                return {}
    return {}


def _images_local(row):
    out = {}
    for seg in (row["Images"] or "").split("|"):
        parts = seg.split("*")
        if len(parts) >= 3:
            p, kind = parts[0], parts[2]
            hp = _media_host_file(p)
            try:
                if hp and os.path.isfile(hp):
                    out.setdefault(kind, hp)
            except Exception:
                pass
    return out


def _find_art(folder, keys):
    try:
        for f in sorted(os.listdir(folder)):
            lf = f.lower()
            if lf.endswith((".jpg", ".jpeg", ".png", ".webp")) and any(k in lf for k in keys):
                return os.path.join(folder, f)
    except Exception:
        pass
    return ""


def emby_detail(iid):
    if not emby_db_ok():
        return {"error": "未配置 Emby 数据库（library.db），请使用文件夹库或配置 MMA_EMBY_DB"}
    row = item_row(iid)
    if not row:
        return {"error": "not found"}
    p = row["Path"] or ""
    hp = _media_host_file(p)
    folder = os.path.dirname(hp)
    nfo = _nfo_full(folder) if folder else {}
    imgs = _images_local(row)
    plot = (row["Overview"] or "").strip() or nfo.get("plot") or nfo.get("outline") or ""
    plot = re.sub(r"<br\s*/?>", "\n", plot)
    plot = re.sub(r"<[^>]+>", "", plot).strip()
    year = row["ProductionYear"] or (nfo.get("year") if (nfo.get("year") or "").isdigit() else "")
    prem = row["PremiereDate"]
    try:
        premiere = datetime.fromtimestamp(prem).strftime("%Y-%m-%d") if prem else (nfo.get("premiered") or "")
    except Exception:
        premiere = nfo.get("premiered") or ""
    backdrop = "/api/emby/image?id=%s&kind=backdrop" % iid if (imgs.get("Backdrop") or _find_art(folder, ("fanart", "backdrop", "thumb"))) else ""
    return {
        "id": str(iid), "name": row["Name"] or nfo.get("title") or "",
        "lib": emby_lib_name(p), "plot": plot,
        "year": year, "premiere": premiere, "studio": nfo.get("studio") or "",
        "runtime": nfo.get("runtime") or "", "num": nfo.get("num") or "",
        "tags": nfo.get("tags") or [], "genres": nfo.get("genres") or [], "actors": nfo.get("actors") or [],
        "path": hp, "folder": folder,
        "poster": "/api/emby/poster?id=%s" % iid, "backdrop": backdrop,
        "has_nfo": bool(nfo), "width": int(row["Width"] or 0), "height": int(row["Height"] or 0),
        "size": int(row["Size"] or 0), "versions": item_versions(iid, row),
    }


def emby_user_id():
    if _EMBY_UID["v"]:
        return _EMBY_UID["v"]
    try:
        users = emby_api("/Users", timeout=10)[1] or []
        _EMBY_UID["v"] = users[0]["Id"] if users else ""
    except Exception:
        pass
    return _EMBY_UID["v"]


def emby_user_token():
    """用当前有效的登录 token 上报播放进度（API key 没有用户会话，进度写不进去）。"""
    if _EMBY_UTOK["v"] and time.time() - _EMBY_UTOK["t"] < 60:
        return _EMBY_UTOK["v"]
    tok = ""
    try:
        c = sqlite3.connect("file:%s?mode=ro" % AUTH_DB, uri=True, timeout=3)
        try:
            r = c.execute("select AccessToken from Tokens_2 where UserId=1 and IsActive=1 "
                          "order by DateLastActivityInt desc limit 1").fetchone()
            if r and r[0]:
                tok = r[0]
        finally:
            c.close()
    except Exception:
        pass
    _EMBY_UTOK["v"] = tok or emby_token()
    _EMBY_UTOK["t"] = time.time()
    return _EMBY_UTOK["v"]



_CDN_UA = "curl/7.88.1"


def _cdn_open(url, rng, timeout=30):
    """按 curl UA 打开 115 CDN 直链（CDN 签名绑定这个 UA）。返回 (conn, resp)。"""
    p = urllib.parse.urlparse(url)
    cls = http.client.HTTPSConnection if p.scheme == "https" else http.client.HTTPConnection
    c = cls(p.hostname, p.port or (443 if p.scheme == "https" else 80), timeout=timeout)
    hdr = {"User-Agent": _CDN_UA, "Accept": "*/*", "Accept-Encoding": "identity"}
    if rng:
        hdr["Range"] = rng
    c.request("GET", p.path + ("?" + p.query if p.query else ""), headers=hdr)
    return c, c.getresponse()


def _strm302_location(url, timeout=20):
    """向 strm302 要一个新鲜的 CDN 跳转地址（带 curl UA，命中 ps2115 的 curl 缓存桶）。"""
    p = urllib.parse.urlparse(url)
    c = http.client.HTTPConnection(p.hostname, p.port or 80, timeout=timeout)
    try:
        c.request("GET", p.path + ("?" + p.query if p.query else ""),
                  headers={"User-Agent": _CDN_UA, "Accept": "*/*"})
        r = c.getresponse()
        if r.status in (301, 302, 303, 307, 308):
            return r.getheader("Location") or ""
        return ""
    finally:
        c.close()


_PS_TOKEN = {"t": 0, "tok": ""}
_CDN_URLS = {}


def _ps_admin():
    try:
        txt = open("/vol1/1000/app/ps2115/config.yaml", encoding="utf-8").read()
        mu = re.search(r"^\s*username:\s*(\S+)", txt, re.M)
        mp = re.search(r"^\s*password:\s*(\S+)", txt, re.M)
        return (mu.group(1).strip("\"'") if mu else "admin",
                mp.group(1).strip("\"'") if mp else "")
    except Exception:
        return "admin", ""


def _ps_token(force=False):
    if not force and _PS_TOKEN["tok"] and time.time() - _PS_TOKEN["t"] < 6 * 3600:
        return _PS_TOKEN["tok"]
    u, p = _ps_admin()
    req = urllib.request.Request("http://127.0.0.1:8080/api/login",
                                 data=json.dumps({"username": u, "password": p}).encode("utf-8"),
                                 method="POST", headers={"Content-Type": "application/json"})
    with urllib.request.urlopen(req, timeout=6) as r:
        d = json.loads(r.read().decode("utf-8"))
    _PS_TOKEN["t"] = time.time()
    _PS_TOKEN["tok"] = d.get("token") or ""
    return _PS_TOKEN["tok"]


def _ps_cdn_url(pickcode, ua):
    key = (pickcode, ua or "")
    hit = _CDN_URLS.get(key)
    if hit and time.time() - hit[0] < 90:
        return hit[1]
    for attempt in (0, 1):
        try:
            tok = _ps_token(force=attempt == 1)
            req = urllib.request.Request(
                "http://127.0.0.1:8080/api/strm302/url?pickcode=" + urllib.parse.quote(pickcode),
                headers={"Authorization": "Bearer " + tok, "User-Agent": ua or "Mozilla/5.0"})
            with urllib.request.urlopen(req, timeout=8) as r:
                d = json.loads(r.read().decode("utf-8"))
            u = d.get("url") or ""
            if u:
                _CDN_URLS[key] = (time.time(), u)
                if len(_CDN_URLS) > 400:
                    for k in list(_CDN_URLS)[:100]:
                        _CDN_URLS.pop(k, None)
                return u
        except urllib.error.HTTPError as e:
            if e.code in (401, 403):
                continue
        except Exception:
            pass
    return ""


_CDN_LOC = {}
_CDN_LOCK = threading.Lock()


def _strm302_location_cached(url, force=False, timeout=20):
    """按 pickcode 缓存 CDN 跳转地址 90 秒，避免每个 Range 请求都重新解析 strm302。"""
    qs = urllib.parse.parse_qs(urllib.parse.urlparse(url).query)
    key = (qs.get("pickcode") or [url])[0]
    now = time.time()
    if not force:
        with _CDN_LOCK:
            e = _CDN_LOC.get(key)
            if e and now - e[1] < 90:
                return e[0]
    loc = _strm302_location(url, timeout=timeout)
    if loc:
        with _CDN_LOCK:
            _CDN_LOC[key] = (loc, time.time())
            if len(_CDN_LOC) > 64:
                for k in sorted(_CDN_LOC, key=lambda k: _CDN_LOC[k][1])[:16]:
                    _CDN_LOC.pop(k, None)
    return loc


def mdc_task(tid):
    """读取 MDCNG 单条任务详情（走 MDC 后端 9207，无需登录）。"""
    r = urllib.request.Request(MDC_API + "/api/tasks/%d" % int(tid))
    with urllib.request.urlopen(r, timeout=15) as f:
        return json.loads(f.read().decode("utf-8"))


_HOME_LIB = {}


def emby_play(iid, ver=""):
    """返回浏览器可直接播放的地址：直读 .strm / 本地文件，不依赖 Emby 服务端；Emby 在线时附加编码与进度。"""
    if not emby_db_ok():
        raise ValueError("未配置 Emby 数据库（library.db），请使用文件夹库或配置 MMA_EMBY_DB")
    row = item_row(iid)
    if not row:
        raise ValueError("item not found")
    base_host = _media_host_file(row["Path"] or "")
    host_file = base_host
    if ver:
        cand = os.path.join(os.path.dirname(base_host), os.path.basename(ver))
        if os.path.isfile(cand):
            host_file = cand
    src = _src_for_hostfile(host_file)
    if not src:
        raise ValueError("没有可播放的源: %s" % (row["Path"] or ""))
    up = emby_up()
    codec = acodec = msid = session = ""
    width = int(row["Width"] or 0)
    height = int(row["Height"] or 0)
    dur = int(row["RunTimeTicks"] or 0)
    container = (row["Container"] or "").strip()
    if not container:
        ext = os.path.splitext(host_file)[1].lower().lstrip(".")
        container = "" if ext == "strm" else ext
    emby_pos = 0
    if up:
        try:
            uid = emby_user_id()
            body = {"DeviceProfile": {
                "MaxStreamingBitrate": 120000000,
                "DirectPlayProfiles": [{"Container": "mp4,m4v,ts,mkv,webm", "Type": "Video",
                                        "VideoCodec": "h264,hevc,vp9,av1", "AudioCodec": "aac,mp3,opus,flac"}],
                "TranscodingProfiles": [{"Container": "ts", "Type": "Video", "VideoCodec": "h264",
                                         "AudioCodec": "aac", "Protocol": "hls"}],
            }}
            code, d = emby_api("/Items/%s/PlaybackInfo?UserId=%s" % (iid, uid), method="POST", body=body, timeout=6)
            ms = (d.get("MediaSources") or [{}])[0]
            streams = ms.get("MediaStreams") or []
            v = next((x for x in streams if x.get("Type") == "Video"), {})
            a = next((x for x in streams if x.get("Type") == "Audio"), {})
            codec = v.get("Codec") or ""
            acodec = a.get("Codec") or ""
            width = width or int(v.get("Width") or 0)
            height = height or int(v.get("Height") or 0)
            container = container or (ms.get("Container") or "")
            msid = ms.get("Id") or ""
            session = d.get("PlaySessionId") or ""
            dur = dur or int(ms.get("RunTimeTicks") or 0)
            _, item = emby_api("/Users/%s/Items/%s" % (uid, iid), timeout=6)
            emby_pos = int(((item or {}).get("UserData") or {}).get("PlaybackPositionTicks") or 0)
        except Exception:
            pass
    pos = prog_get(iid, ver) or emby_pos
    versions = item_versions(iid, row)
    return {"ok": True, "id": str(iid), "name": row["Name"] or "", "lib": emby_lib_name(row["Path"] or ""),
            "src": ("/api/stream?id=%s%s" % (urllib.parse.quote(str(iid)),
                                             ("&ver=" + urllib.parse.quote(ver)) if ver else ""))
                   if isinstance(src, str) and src.startswith("/api/emby/media") else src,
            "codec": codec, "acodec": acodec, "width": width, "height": height,
            "container": container, "session": session, "msid": msid,
            "duration_ticks": dur, "position_ticks": pos, "file": os.path.basename(host_file),
            "versions": versions, "offline": not up}


def home_lib_latest(libname, limit=18):
    """首页某库轮播：Emby 库查 library.db，文件夹库直接扫目录。"""
    limit = max(4, min(int(limit or 18), 30))
    libs = get_libraries()
    lib = next((l for l in libs if l["name"] == libname), None)
    if not lib:
        return {"items": [], "lib": libname, "ts": time.time(), "sid": ""}
    if lib["source"] == "folder":
        return scan_folder_library(lib, limit)
    hit = _HOME_LIB.get(libname)
    if hit and time.time() - hit["t"] < _HOME_LATEST_TTL:
        return {"items": hit["items"][:limit], "lib": libname, "ts": hit["t"], "sid": emby_server_id()}
    pat = lib["path"].rstrip("/") + "/%"
    try:
        c = emby_db()
        try:
            rows = c.execute(
                "select Id, Name, Path, DateCreated from MediaItems where type=5 and Path like ?"
                " and Images like '%Primary%' order by DateCreated desc limit 120", (pat,)
            ).fetchall()
        finally:
            c.close()
    except Exception as e:
        return {"items": [], "lib": libname, "ts": time.time(), "sid": "", "error": str(e)}
    seen, items = set(), []
    for r in rows:
        nm = r["Name"] or os.path.basename(os.path.dirname(emby_host(r["Path"] or ""))) or ""
        if nm in seen:
            continue
        seen.add(nm)
        ts = r["DateCreated"] or 0
        items.append({
            "id": str(r["Id"]), "name": nm, "lib": libname,
            "date": datetime.fromtimestamp(ts).strftime("%Y-%m-%d") if ts else "",
            "poster": "/api/emby/poster?id=%s" % r["Id"],
        })
        if len(items) >= 24:
            break
    _HOME_LIB[libname] = {"t": time.time(), "items": items}
    return {"items": items[:limit], "lib": libname, "ts": _HOME_LIB[libname]["t"], "sid": emby_server_id()}


def home_latest(limit=24):
    """首页轮播：Emby 最近加入的电影（仅已启用 Emby 库，有 Primary 海报，按片名去重）。"""
    limit = max(4, min(int(limit or 24), 40))
    if _HOME_LATEST["v"] is not None and time.time() - _HOME_LATEST["t"] < _HOME_LATEST_TTL:
        v = _HOME_LATEST["v"]
        return {"items": v["items"][:limit], "ts": v["ts"], "sid": v.get("sid", "")}
    elibs = emby_page_libraries()
    lw, lwa = emby_libs_where(elibs)
    if not emby_db_ok():
        return {"items": [], "ts": time.time(), "sid": ""}
    try:
        c = emby_db()
        try:
            rows = c.execute(
                "select Id, Name, Path, DateCreated from MediaItems where type=5 and " + lw +
                " and Images like '%Primary%' order by DateCreated desc limit 400", lwa
            ).fetchall()
        finally:
            c.close()
    except Exception:
        return {"items": [], "ts": time.time(), "sid": ""}
    seen = set()
    items = []
    for r in rows:
        nm = r["Name"] or ""
        if nm in seen:
            continue
        seen.add(nm)
        ts = r["DateCreated"] or 0
        items.append({
            "id": str(r["Id"]),
            "name": nm,
            "lib": lib_of_path(r["Path"] or "", elibs),
            "date": datetime.fromtimestamp(ts).strftime("%Y-%m-%d") if ts else "",
            "poster": "/api/emby/poster?id=%s" % r["Id"],
        })
        if len(items) >= 40:
            break
    full = {"items": items, "ts": time.time(), "sid": emby_server_id()}
    _HOME_LATEST["v"] = full
    _HOME_LATEST["t"] = time.time()
    return {"items": items[:limit], "ts": full["ts"], "sid": full["sid"]}


def emby_playlist(iid, limit=60):
    """同系列（番号前缀相同）列表，供播放页下拉与自动下一页。"""
    if not emby_db_ok():
        return {"items": [], "index": 0, "sid": ""}
    c = emby_db()
    try:
        r = c.execute("select Name, Path from MediaItems where Id = ?", (iid,)).fetchone()
        if not r:
            return {"items": [], "index": 0, "sid": emby_server_id()}
        name, path = r["Name"] or "", r["Path"] or ""
        m = re.match(r"^([A-Za-z0-9]+)-", name)
        libs = emby_page_libraries()
        lib = next((l for l in libs if path.startswith(l["path"].rstrip("/") + "/")), None)
        if m and lib:
            pre = m.group(1) + "-"
            rows = c.execute(
                "select Id, Name from MediaItems where type=5 and Path like ? and Name like ? order by Name limit 300",
                (lib["path"].rstrip("/") + "/%", pre + "%")
            ).fetchall()
            if len(rows) > 1:
                items = [{"id": str(x["Id"]), "name": x["Name"] or ""} for x in rows][:limit]
                idx = next((i for i, x in enumerate(items) if x["id"] == str(iid)), 0)
                return {"items": items, "index": idx, "sid": emby_server_id()}
    finally:
        c.close()
    return {"items": [{"id": str(iid), "name": name}], "index": 0, "sid": emby_server_id()}


def home_mdc_latest(limit=18):
    """首页小轮播：MDCNG 最近刮削完成、有海报文件的任务。"""
    limit = max(4, min(int(limit or 18), 30))
    if _HOME_MDC["v"] is not None and time.time() - _HOME_MDC["t"] < _HOME_MDC_TTL:
        v = _HOME_MDC["v"]
        return {"items": v["items"][:limit], "ts": v["ts"]}
    P = "/av/115open/R+18/待整理/刮削中/刮削目录/"
    items = []
    c = db()
    try:
        rows = c.execute(
            "select id, number, title, image_result, target_path, created_at from task "
            "where status=2 and image_result is not null and image_result != '' "
            "order by id desc limit 300"
        ).fetchall()
    finally:
        c.close()
    for r in rows:
        try:
            p = json.loads(r["image_result"] or "{}").get("poster") or ""
        except Exception:
            continue
        if not p:
            continue
        hp = host_path(p)
        if not hp or not os.path.isfile(hp):
            continue
        lib = ""
        tp = r["target_path"] or ""
        if tp.startswith(P) and len(tp) > len(P):
            lib = "小姐姐" + tp[len(P):len(P) + 1]
        items.append({
            "id": int(r["id"]),
            "number": r["number"] or "",
            "title": r["title"] or "",
            "lib": lib,
            "time": (r["created_at"] or "")[5:16].replace("T", " "),
            "poster": "/img?p=" + urllib.parse.quote(p),
        })
        if len(items) >= 30:
            break
    full = {"items": items, "ts": time.time()}
    _HOME_MDC["v"] = full
    _HOME_MDC["t"] = time.time()
    return {"items": items[:limit], "ts": full["ts"]}


def parse_nfo_folder(folder, stem=None):
    """从目录里的 .nfo 读 plot/genres/title/premiered/year。
    优先与 strm 同名的 nfo；若它 plot 为空，则回退到目录里任意 plot 非空的 nfo。"""
    try:
        fs = sorted(os.listdir(folder))
    except Exception:
        return None
    nfos = [x for x in fs if x.lower().endswith(".nfo")]
    if not nfos:
        return None
    if stem:
        pref = [x for x in nfos if x[:-4] == stem]
        nfos = pref + [x for x in nfos if x not in pref]

    def _clean(s):
        s = s.replace("<![CDATA[", "").replace("]]>", "")
        s = re.sub(r"<[^>]+>", "", s)
        return html.unescape(s).strip()

    def _one(fn):
        out = {"plot": "", "genres": [], "title": "", "premiered": None, "year": None, "file": fn}
        try:
            t = open(os.path.join(folder, fn), "r", encoding="utf-8", errors="replace").read()
        except Exception:
            return out
        m = re.search(r"<plot>(.*?)</plot>", t, re.S)
        if m:
            out["plot"] = _clean(m.group(1))
        out["genres"] = [g.strip() for g in re.findall(r"<genre>([^<]+)</genre>", t) if g.strip()]
        m = re.search(r"<title>(.*?)</title>", t, re.S)
        if m:
            out["title"] = _clean(m.group(1))
        m = re.search(r"<premiered>(\d{4}-\d{2}-\d{2})", t)
        if m:
            out["premiered"] = m.group(1)
        m = re.search(r"<year>(\d{4})</year>", t)
        if m:
            out["year"] = int(m.group(1))
        return out

    best = None
    first = None
    for fn in nfos:
        o = _one(fn)
        if first is None:
            first = o
        if o["plot"]:
            best = o
            break
    out = best or first
    if best and first and first is not best:
        if not out["genres"] and first["genres"]:
            out["genres"] = first["genres"]
        if not out["premiered"] and first["premiered"]:
            out["premiered"] = first["premiered"]
        if not out["year"] and first["year"]:
            out["year"] = first["year"]
    return out


class Handler(BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.0"
    server_version = "mdc-dashboard/3.0"

    def log_message(self, fmt, *args):
        pass

    def _send(self, code, body, ctype="application/json; charset=utf-8"):
        if isinstance(body, str):
            body = body.encode("utf-8")
        try:
            self.send_response(code)
            self.send_header("Content-Type", ctype)
            self.send_header("Content-Length", str(len(body)))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            self.wfile.write(body)
        except Exception:
            pass

    def _emby_progress(self):
        n = int(self.headers.get("Content-Length") or 0)
        try:
            req = json.loads(self.rfile.read(n) or b"{}")
        except Exception:
            return self._send(400, '{"error":"bad request"}')
        iid = str(req.get("id") or "")
        if not re.fullmatch(r"[0-9a-fA-F]{4,64}", iid):
            return self._send(400, '{"error":"bad id"}')
        ticks = int(req.get("ticks") or 0)
        ver = str(req.get("ver") or "")
        try:
            prog_set(iid, ver, 0 if req.get("stopped") else ticks)
        except Exception:
            pass
        if not emby_up():
            return self._send(200, json.dumps({"ok": True, "local": True, "emby": False}))
        body = {"ItemId": iid, "MediaSourceId": str(req.get("msid") or ""),
                "PlaySessionId": str(req.get("session") or ""), "PositionTicks": ticks,
                "CanSeek": True, "IsPaused": bool(req.get("paused")), "IsMuted": False}
        try:
            tok = emby_user_token()
            if req.get("stopped"):
                body["EventName"] = "Stop"
                path = "/Sessions/Playing/Stopped"
            else:
                body["EventName"] = "TimeUpdate"
                path = "/Sessions/Playing/Progress"
            rq = urllib.request.Request(EMBY + path, data=json.dumps(body).encode("utf-8"), method="POST",
                                        headers={"X-Emby-Token": tok, "Content-Type": "application/json"})
            with urllib.request.urlopen(rq, timeout=6) as r:
                code = r.status
            return self._send(200, json.dumps({"ok": True, "local": True, "code": code}))
        except urllib.error.HTTPError as e:
            return self._send(200, json.dumps({"ok": True, "local": True, "code": e.code}, ensure_ascii=False))
        except Exception as e:
            return self._send(200, json.dumps({"ok": True, "local": True, "error": str(e)}, ensure_ascii=False))

    def do_GET(self):
        u = urllib.parse.urlparse(self.path)
        q = urllib.parse.parse_qs(u.query)
        try:
            if u.path in ("/", "/index.html"):
                with open(HTML, "rb") as f:
                    return self._send(200, f.read(), "text/html; charset=utf-8")
            if u.path == "/manifest.webmanifest":
                with open(os.path.join(APP_DIR, "manifest.webmanifest"), "rb") as f:
                    return self._send(200, f.read(), "application/manifest+json; charset=utf-8")
            if u.path == "/sw.js":
                with open(os.path.join(APP_DIR, "sw.js"), "rb") as f:
                    return self._send(200, f.read(), "application/javascript; charset=utf-8")
            if u.path in ("/icon-192.png", "/icon-512.png", "/apple-touch-icon.png"):
                with open(os.path.join(APP_DIR, u.path.lstrip("/")), "rb") as f:
                    return self._send(200, f.read(), "image/png")
            if u.path == "/api/capabilities":
                return self._send(200, json.dumps(features_info(), ensure_ascii=False))
            if u.path == "/api/libs":
                return self._send(200, json.dumps(libs_state(), ensure_ascii=False))
            if u.path == "/api/fs/list":
                return self._send(200, json.dumps(fs_browse((q.get("root") or ["/"])[0]), ensure_ascii=False))
            if u.path == "/api/lib/poster":
                b = lib_poster_bytes((q.get("lib") or [""])[0], (q.get("d") or [""])[0])
                if not b:
                    return self._send(404, '{"error":"no poster"}')
                return self._send(200, b, "image/jpeg")
            if u.path == "/api/home/lib_latest":
                lib = (q.get("lib") or [""])[0]
                return self._send(200, json.dumps(home_lib_latest(lib, (q.get("limit") or ["18"])[0]), ensure_ascii=False))
            if not FEATURES["mdc"] and u.path in MDC_ONLY_ROUTES:
                return self._send(404, json.dumps({"error": "mdc disabled", "code": "mdc_disabled"}, ensure_ascii=False))
            if u.path == "/api/stats":
                return self._send(200, json.dumps(get_stats(), ensure_ascii=False))
            if u.path == "/api/tasks":
                return self._tasks(q)
            if u.path == "/api/ids":
                return self._ids(q)
            if u.path == "/api/overview":
                return self._overview()
            if u.path == "/api/actresses":
                return self._actresses(q)
            if u.path == "/api/logs":
                return self._logs(q)
            if u.path == "/api/config":
                return self._config()
            if u.path == "/api/avatar":
                return self._avatar(q)
            if u.path == "/img":
                return self._img(q)
            if u.path == "/api/home/mdc_latest":
                if not FEATURES["mdc"]:
                    return self._send(200, json.dumps({"items": [], "ts": time.time(), "disabled": True}, ensure_ascii=False))
                return self._send(200, json.dumps(home_mdc_latest((q.get("limit") or ["18"])[0]), ensure_ascii=False))
            if u.path == "/api/home/latest":
                return self._send(200, json.dumps(home_latest((q.get("limit") or ["24"])[0]), ensure_ascii=False))
            if u.path == "/api/mdc/task":
                tid = (q.get("id") or [""])[0]
                if not re.fullmatch(r"\d{1,12}", tid):
                    return self._send(400, '{"error":"bad id"}')
                try:
                    return self._send(200, json.dumps(mdc_task(tid), ensure_ascii=False))
                except urllib.error.HTTPError as e:
                    return self._send(502, json.dumps({"error": "MDC 返回 %s" % e.code}, ensure_ascii=False))
            if u.path in ("/static/artplayer.js", "/static/dplayer.js"):
                fp = os.path.join(os.path.dirname(os.path.abspath(__file__)), "artplayer.js" if u.path.endswith("artplayer.js") else "dplayer.js")
                with open(fp, "rb") as f:
                    return self._send(200, f.read(), "application/javascript; charset=utf-8")
            if u.path == "/api/emby/playlist":
                iid = (q.get("id") or [""])[0]
                if not re.fullmatch(r"[0-9a-fA-F]{4,64}", iid):
                    return self._send(400, '{"error":"bad id"}')
                return self._send(200, json.dumps(emby_playlist(iid), ensure_ascii=False))
            if u.path == "/api/stream":
                iid = (q.get("id") or [""])[0]
                ver = (q.get("ver") or [""])[0]
                if not re.fullmatch(r"[0-9a-fA-F]{4,64}", iid):
                    return self._send(400, '{"error":"bad id"}')
                row = item_row(iid)
                if not row:
                    return self._send(404, '{"error":"item not found"}')
                base_host = _media_host_file(row["Path"] or "")
                host_file = base_host
                if ver:
                    cand = os.path.join(os.path.dirname(base_host), os.path.basename(ver))
                    if os.path.isfile(cand):
                        host_file = cand
                src = _src_for_hostfile(host_file) or ""
                inner = ""
                if src.startswith("/api/emby/media"):
                    inner = (urllib.parse.parse_qs(urllib.parse.urlparse(src).query).get("u") or [""])[0]
                elif src.startswith("http"):
                    inner = src
                pick = (urllib.parse.parse_qs(urllib.parse.urlparse(inner).query).get("pickcode") or [""])[0] if inner else ""
                ua = self.headers.get("User-Agent") or ""
                loc = _ps_cdn_url(pick, ua) if pick else ""
                if not loc and inner and "/api/strm302/" in inner:
                    loc = inner
                if not loc:
                    return self._send(404, '{"error":"no stream"}')
                self.send_response(302)
                self.send_header("Location", loc)
                self.send_header("Cache-Control", "no-store")
                self.send_header("Content-Length", "0")
                self.end_headers()
                return
            if u.path == "/api/emby/play":
                iid = (q.get("id") or [""])[0]
                ver = (q.get("ver") or [""])[0]
                if not re.fullmatch(r"[0-9a-fA-F]{4,64}", iid):
                    return self._send(400, '{"error":"bad id"}')
                try:
                    return self._send(200, json.dumps(emby_play(iid, ver), ensure_ascii=False))
                except ValueError as e:
                    return self._send(404, json.dumps({"error": str(e)}, ensure_ascii=False))
                except urllib.error.HTTPError as e:
                    return self._send(502, json.dumps({"error": "Emby 返回 %s" % e.code}, ensure_ascii=False))
            if u.path == "/api/emby/detail":
                iid = (q.get("id") or [""])[0]
                if not re.fullmatch(r"[0-9a-fA-F]{4,64}", iid):
                    return self._send(400, '{"error":"bad id"}')
                d = emby_detail(iid)
                if d.get("error"):
                    return self._send(404, json.dumps(d, ensure_ascii=False))
                return self._send(200, json.dumps(d, ensure_ascii=False))
            if u.path == "/api/emby/image":
                return self._emby_image(q)
            if u.path == "/api/local/stream":
                return self._local_stream(q)
            if u.path == "/api/emby/media":
                return self._emby_media(q)
            if u.path == "/api/emby/stream":
                iid = (q.get("id") or [""])[0]
                msid = (q.get("msid") or [""])[0]
                if not re.fullmatch(r"[0-9a-fA-F]{4,64}", iid):
                    return self._send(400, '{"error":"bad id"}')
                host = (self.headers.get("Host") or "127.0.0.1:9212").split(":")[0]
                loc = ("http://%s:8096/Videos/%s/stream?Static=true&MediaSourceId=%s&api_key=%s"
                       % (host, iid, urllib.parse.quote(msid), urllib.parse.quote(emby_token())))
                self.send_response(302)
                self.send_header("Location", loc)
                self.send_header("Content-Length", "0")
                self.end_headers()
                return
            if u.path == "/api/emby/overview":
                return self._send(200, json.dumps(emby_overview(force=(q.get("force") or [""])[0] == "1"), ensure_ascii=False))
            if u.path == "/api/lib/play":
                libn = (q.get("lib") or [""])[0].strip()
                rel = (q.get("rel") or [""])[0]
                vf = (q.get("ver") or [""])[0]
                try:
                    return self._send(200, json.dumps(folder_play(libn, rel, vf), ensure_ascii=False))
                except ValueError as e:
                    return self._send(404, json.dumps({"error": str(e)}, ensure_ascii=False))
            if u.path == "/api/lib/detail":
                libn = (q.get("lib") or [""])[0].strip()
                rel = (q.get("rel") or [""])[0]
                d = folder_detail(libn, rel)
                if d.get("error"):
                    return self._send(404, json.dumps(d, ensure_ascii=False))
                return self._send(200, json.dumps(d, ensure_ascii=False))
            if u.path == "/api/lib/file":
                libn = (q.get("lib") or [""])[0].strip()
                rel = (q.get("rel") or [""])[0]
                p = (q.get("p") or [""])[0]
                b = folder_file_bytes(libn, rel, p)
                if not b:
                    return self._send(404, '{"error":"not found"}')
                ct = mimetypes.guess_type(p)[0] or "image/jpeg"
                return self._send(200, b, ct)
            if u.path == "/api/lib/items":
                lib = (q.get("lib") or [""])[0].strip()
                page = self._int(q, "page", 1, 1, 100000)
                size = self._int(q, "size", 60, 1, 60)
                r = folder_library_items(lib, page, size)
                if r is None:
                    return self._send(400, '{"error":"not a folder lib"}')
                return self._send(200, json.dumps(r, ensure_ascii=False))
            if u.path == "/api/emby/items":
                return self._emby_items(q)
            if u.path == "/api/emby/poster":
                return self._emby_poster(q)
            self._send(404, '{"error":"not found"}')
        except Exception as e:
            self._send(500, json.dumps({"error": str(e)}, ensure_ascii=False))

    def do_POST(self):
        u = urllib.parse.urlparse(self.path)
        try:
            if u.path == "/api/libs":
                return self._libs_post()
            if u.path == "/api/features":
                return self._features_post()
            if u.path == "/api/action":
                if not FEATURES["mdc"]:
                    return self._send(409, '{"error":"mdc disabled","code":"mdc_disabled"}')
                return self._action()
            if u.path == "/api/emby/action":
                return self._emby_action()
            if u.path == "/api/emby/progress":
                return self._emby_progress()
            self._send(404, '{"error":"not found"}')
        except Exception as e:
            self._send(500, json.dumps({"error": str(e)}, ensure_ascii=False))

    def _emby_media(self, q):
        """同源媒体代理：strm302 -> 115 CDN 直链，带 Range 透传，解决浏览器 UA 被 CDN 403 的问题。"""
        up = (q.get("u") or [""])[0]
        pu = urllib.parse.urlparse(up)
        if pu.scheme not in ("http", "https"):
            return self._send(400, '{"error":"bad url"}')
        if PROXY_ALLOW and (pu.hostname or "") not in PROXY_ALLOW:
            return self._send(400, '{"error":"host not allowed"}')
        rng = self.headers.get("Range") or ""
        conn = resp = None
        try:
            if "/api/strm302/" in pu.path:
                loc = _strm302_location_cached(up)
                conn, resp = _cdn_open(loc or up, rng)
                if resp.status in (401, 403, 404) and loc:
                    resp.read(); conn.close()
                    loc = _strm302_location_cached(up, force=True)
                    conn, resp = _cdn_open(loc or up, rng)
            else:
                conn, resp = _cdn_open(up, rng)
            ctype = resp.getheader("Content-Type") or "application/octet-stream"
            if ctype in ("application/octet-stream", "binary/octet-stream"):
                ctype = mimetypes.guess_type(pu.path)[0] or "video/mp4"
            self.send_response(resp.status)
            self.send_header("Content-Type", ctype)
            for h in ("Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"):
                v = resp.getheader(h)
                if v:
                    self.send_header(h, v)
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            if self.command == "HEAD":
                return
            try:
                while True:
                    chunk = resp.read(524288)
                    if not chunk:
                        break
                    self.wfile.write(chunk)
            except (BrokenPipeError, ConnectionResetError, OSError):
                pass
        finally:
            try:
                if resp: resp.close()
                if conn: conn.close()
            except Exception:
                pass

    def _int(self, q, key, default, lo, hi):
        try:
            v = int((q.get(key) or [str(default)])[0])
        except Exception:
            v = default
        return max(lo, min(hi, v))

    def _task_where(self, q):
        st = (q.get("status") or ["all"])[0]
        if st not in STATUS_GROUP:
            st = "all"
        f = (q.get("filter") or ["all"])[0]
        if f not in FILTERS:
            f = "all"
        term = (q.get("q") or [""])[0].strip()
        where = [FILTERS[f]]
        args = []
        grp = STATUS_GROUP[st]
        if grp is not None:
            where.append("status in (%s)" % ",".join("?" * len(grp)))
            args += grp
        if term:
            like = "%" + term.replace("%", "").replace("_", "") + "%"
            where.append("(number like ? or title like ? or actors like ? or target_path like ? or source_path like ?)")
            args += [like] * 5
        return " and ".join(where), args

    def _ids(self, q):
        w, args = self._task_where(q)
        limit = self._int(q, "limit", 200, 1, 200)
        c = db()
        try:
            total = c.execute("select count(*) from task where " + w, args).fetchone()[0]
            rows = c.execute("select id from task where " + w + " order by id desc limit ?", args + [limit]).fetchall()
            ids = [r["id"] for r in rows]
        finally:
            c.close()
        self._send(200, json.dumps({"total": total, "ids": ids}, ensure_ascii=False))

    def _tasks(self, q):
        st = (q.get("status") or ["all"])[0]
        if st not in STATUS_GROUP:
            st = "all"
        f = (q.get("filter") or ["all"])[0]
        if f not in FILTERS:
            f = "all"
        term = (q.get("q") or [""])[0].strip()
        page = self._int(q, "page", 1, 1, 100000)
        size = self._int(q, "size", 30, 1, 60)
        w, args = self._task_where(q)
        c = db()
        try:
            total = c.execute("select count(*) from task where " + w, args).fetchone()[0]
            rows = c.execute(
                "select id,number,title,actors,parse_result,image_result,metadata,status,trigger,link_mode,"
                "error_message,target_path,source_path,started_at,end_at,created_at "
                "from task where " + w + " order by id desc limit ? offset ?",
                args + [size, (page - 1) * size],
            ).fetchall()
            items = [row_to_item(r) for r in rows]
        finally:
            c.close()
        self._send(200, json.dumps({"total": total, "page": page, "size": size, "items": items}, ensure_ascii=False))

    def _overview(self):
        st = get_stats()
        c = db()
        try:
            rows = c.execute(
                "select id,number,title,actors,parse_result,image_result,metadata,status,trigger,link_mode,"
                "error_message,target_path,source_path,started_at,end_at,created_at "
                "from task order by id desc limit 10"
            ).fetchall()
            recent = [row_to_item(r) for r in rows]
        finally:
            c.close()
        out = {"stats": st, "disks": disks_info(), "recent": recent}
        self._send(200, json.dumps(out, ensure_ascii=False))

    def _actresses(self, q):
        term = (q.get("q") or [""])[0].strip()
        page = self._int(q, "page", 1, 1, 100000)
        size = self._int(q, "size", 48, 1, 96)
        where = ["visibility = 'active'"]
        args = []
        if term:
            like = "%" + term.replace("%", "").replace("_", "") + "%"
            where.append("(canonical_name like ? or aliases like ?)")
            args += [like, like]
        w = " and ".join(where)
        c = db()
        try:
            total = c.execute("select count(*) from actress_profile where " + w, args).fetchone()[0]
            rows = c.execute(
                "select id, canonical_name, work_count, avatar_path from actress_profile where " + w +
                " order by work_count desc, id asc limit ? offset ?",
                args + [size, (page - 1) * size],
            ).fetchall()
            items = [{
                "id": r["id"], "name": r["canonical_name"], "work_count": r["work_count"],
                "avatar": ("/api/avatar?id=%d" % r["id"]) if r["avatar_path"] else "",
            } for r in rows]
        finally:
            c.close()
        self._send(200, json.dumps({"total": total, "page": page, "size": size, "items": items}, ensure_ascii=False))

    def _logs(self, q):
        lvl = (q.get("level") or ["all"])[0]
        tid = (q.get("task_id") or [""])[0].strip()
        page = self._int(q, "page", 1, 1, 100000)
        size = self._int(q, "size", 50, 1, 200)
        where = ["1=1"]
        args = []
        if lvl in ("Error", "Warn", "Info"):
            where.append("level = ?")
            args.append(lvl)
        if tid:
            try:
                where.append("task_id = ?")
                args.append(int(tid))
            except Exception:
                pass
        w = " and ".join(where)
        c = db()
        try:
            rows = c.execute(
                "select id, task_id, stage, level, message from log where " + w + " order by id desc limit ? offset ?",
                args + [size, (page - 1) * size],
            ).fetchall()
            items = [{"id": r["id"], "task_id": r["task_id"], "stage": r["stage"], "level": r["level"],
                      "message": r["message"]} for r in rows]
            has_more = len(items) == size
        finally:
            c.close()
        self._send(200, json.dumps({"items": items, "page": page, "size": size, "has_more": has_more}, ensure_ascii=False))

    def _config(self):
        if not FEATURES["mdc"]:
            return self._send(200, json.dumps({
                "config": {}, "disks": disks_info(), "db": None,
                "path_map": [{"container": a, "host": b} for a, b in PATH_MAP],
                "mdc": False}, ensure_ascii=False))
        c = db()
        try:
            dbs = {}
            for t in ("task", "log", "actress_profile", "manual_job", "wash_record"):
                try:
                    dbs[t] = c.execute("select count(*) from " + t).fetchone()[0]
                except Exception:
                    pass
            size = 0
            for suf in ("", "-wal", "-shm"):
                try:
                    size += os.path.getsize(DB + suf)
                except Exception:
                    pass
        finally:
            c.close()
        out = {
            "config": load_config(),
            "disks": disks_info(),
            "db": {"size": size, "counts": dbs},
            "path_map": [{"container": a, "host": b} for a, b in PATH_MAP],
        }
        self._send(200, json.dumps(out, ensure_ascii=False))

    def _avatar(self, q):
        try:
            aid = int((q.get("id") or ["0"])[0])
        except Exception:
            return self._send(400, '{"error":"bad id"}')
        c = db()
        try:
            r = c.execute("select avatar_path from actress_profile where id = ?", (aid,)).fetchone()
        finally:
            c.close()
        if not r or not r["avatar_path"]:
            return self._send(404, "not found", "text/plain")
        name = os.path.basename(r["avatar_path"])
        hp = os.path.join(ACTOR_PHOTOS, name)
        if not os.path.isfile(hp):
            return self._send(404, "not found", "text/plain")
        return self._file(hp)

    def _img(self, q):
        p = (q.get("p") or [""])[0]
        hp = host_path(p)
        if not hp or not os.path.isfile(hp):
            return self._send(404, "not found", "text/plain")
        return self._file(hp)

    def _file(self, hp):
        ctype = mimetypes.guess_type(hp)[0] or "application/octet-stream"
        try:
            st = os.stat(hp)
            self.send_response(200)
            self.send_header("Content-Type", ctype)
            self.send_header("Content-Length", str(st.st_size))
            self.send_header("Cache-Control", "max-age=3600")
            self.end_headers()
            with open(hp, "rb") as f:
                while True:
                    b = f.read(256 * 1024)
                    if not b:
                        break
                    self.wfile.write(b)
        except Exception:
            try:
                self.send_response(404)
                self.end_headers()
            except Exception:
                pass

    def _libs_post(self):
        n = int(self.headers.get("Content-Length") or 0)
        if n > 65536:
            return self._send(413, '{"error":"too large"}')
        try:
            req = json.loads(self.rfile.read(n) or b"{}")
        except Exception:
            return self._send(400, '{"error":"bad request"}')
        if "libraries" not in req:
            return self._send(400, '{"error":"missing libraries"}')
        raw = req.get("libraries")
        if not isinstance(raw, list):
            return self._send(400, '{"error":"bad libraries"}')
        out, seen = [], set()
        for x in raw:
            c = _clean_lib(x)
            if not c:
                nm = x.get("name") if isinstance(x, dict) else x
                src = x.get("source") if isinstance(x, dict) else ""
                hint = "（Emby 库路径必须在 115 媒体库 /Media/115/ 下）" if src == "emby" else ""
                return self._send(400, json.dumps({"error": "无效媒体库: %s%s" % (nm, hint)}, ensure_ascii=False))
            if c["name"] in seen:
                return self._send(400, json.dumps({"error": "duplicate name: %s" % c["name"]}, ensure_ascii=False))
            if c["source"] == "folder" and not os.path.isdir(resolve_host_path(c["path"])):
                return self._send(400, json.dumps({"error": "路径不存在: %s" % resolve_host_path(c["path"])}, ensure_ascii=False))
            seen.add(c["name"]); out.append(c)
        if not save_libraries(out):
            return self._send(500, '{"error":"write config failed"}')
        _EMBY_OV["v"] = None
        _HOME_LATEST["v"] = None
        _HOME_LIB.clear()
        _LIB_SCAN.clear()
        return self._send(200, json.dumps(libs_state(), ensure_ascii=False))

    def _features_post(self):
        n = int(self.headers.get("Content-Length") or 0)
        if n > 4096:
            return self._send(413, '{"error":"too large"}')
        try:
            req = json.loads(self.rfile.read(n) or b"{}")
        except Exception:
            return self._send(400, '{"error":"bad request"}')
        cfg = load_mma_config()
        feats = cfg.get("features") if isinstance(cfg.get("features"), dict) else {}
        if "mdc" in req:
            v = req.get("mdc")
            if v is None or v == "auto":
                feats.pop("mdc", None)
            elif isinstance(v, bool):
                feats["mdc"] = v
            else:
                return self._send(400, '{"error":"bad mdc value"}')
            if feats:
                cfg["features"] = feats
            else:
                cfg.pop("features", None)
            if not save_mma_config(cfg):
                return self._send(500, '{"error":"write config failed"}')
        info = resolve_features()
        return self._send(200, json.dumps(info, ensure_ascii=False))

    def _action(self):
        n = int(self.headers.get("Content-Length") or 0)
        if n > 16384:
            return self._send(413, '{"error":"too large"}')
        try:
            req = json.loads(self.rfile.read(n) or b"{}")
            act = str(req.get("action") or "")
            ids = req.get("ids")
            if ids is None and req.get("id") is not None:
                ids = [req.get("id")]
            ids = [int(x) for x in (ids or [])][:200]
        except Exception:
            return self._send(400, '{"error":"bad request"}')
        if not ids:
            return self._send(400, '{"error":"no ids"}')

        if act == "delete":
            out = []
            deleted = 0
            for tid in ids:
                code, text = self._mdc("/api/tasks/%d" % tid, None, method="DELETE")
                try:
                    j = json.loads(text or "{}")
                    n = int(j.get("deleted_task_count") or j.get("total_count") or 0)
                except Exception:
                    n = 0
                deleted += n
                out.append({"id": tid, "code": code, "deleted": n, "body": text[:300]})
            _STATS["t"] = 0.0
            _MDC_DIRS["t"] = 0.0
            bad = [o for o in out if o["code"] >= 400]
            return self._send(200 if not bad else 207,
                              json.dumps({"deleted": deleted, "results": out, "failed": bad}, ensure_ascii=False))

        if act in ("retranslate", "reorganize"):
            path = "/api/tasks/retranslate" if act == "retranslate" else "/api/tasks/reorganize"
            res = self._mdc(path, {"task_ids": ids})
            _STATS["t"] = 0.0
            return self._send(res[0], res[1] or "{}")

        if act in ("restart", "stop"):
            out = []
            for tid in ids:
                path = "/api/tasks/%d/restart" % tid if act == "restart" else "/api/tasks/%d/stop" % tid
                code, text = self._mdc(path, {})
                out.append({"id": tid, "code": code, "body": text[:300]})
            _STATS["t"] = 0.0
            bad = [o for o in out if o["code"] >= 400]
            return self._send(200 if not bad else 207, json.dumps({"results": out, "failed": bad}, ensure_ascii=False))

        return self._send(400, '{"error":"unknown action"}')

    def _mdc(self, path, payload=None, method="POST"):
        data = None
        headers = {}
        if payload is not None:
            data = json.dumps(payload).encode("utf-8")
            headers["Content-Type"] = "application/json"
        r = urllib.request.Request(MDC_API + path, data=data, method=method, headers=headers)
        try:
            with urllib.request.urlopen(r, timeout=30) as resp:
                return resp.status, resp.read().decode("utf-8", "replace")
        except urllib.error.HTTPError as e:
            return e.code, e.read().decode("utf-8", "replace")
        except Exception as e:
            return 502, json.dumps({"error": "MDC 后端不可达: %s" % e}, ensure_ascii=False)

    # ---------------- Emby 接口 ----------------
    def _emby_items(self, q):
        lib = (q.get("lib") or [""])[0].strip()
        f = (q.get("filter") or ["any"])[0]
        if f not in EMBY_FILTERS:
            f = "any"
        term = (q.get("q") or [""])[0].strip()
        page = self._int(q, "page", 1, 1, 100000)
        size = self._int(q, "size", 24, 1, 60)
        ck = (lib, f, term, page, size)
        now = time.time()
        hit = _ITEMS_CACHE.get(ck)
        if hit and now - hit[0] < 120:
            return self._send(200, hit[1])
        if not emby_db_ok():
            return self._send(200, json.dumps({"total": 0, "page": page, "size": size, "items": [], "sid": "",
                                               "error": "未配置 Emby 数据库（library.db）"}, ensure_ascii=False))
        elibs = emby_page_libraries()
        lw, lwa = emby_libs_where(elibs)
        where = ["type=5", lw, EMBY_FILTERS[f]]
        args = list(lwa)
        if lib:
            hit = next((l for l in elibs if l["name"] == lib), None)
            if not hit:
                return self._send(400, '{"error":"bad lib"}')
            where.append("Path like ?")
            args.append(hit["path"].rstrip("/") + "/%")
        if term:
            like = "%" + term.replace("%", "").replace("_", "") + "%"
            where.append("(Name like ? or Path like ?)")
            args += [like, like]
        w = " and ".join(where)
        c = emby_db()
        try:
            total = c.execute("select count(*) from MediaItems where " + w, args).fetchone()[0]
            rows = c.execute(
                "select Id, Name, Path, Images, Overview, ProductionYear, PremiereDate from MediaItems where " + w +
                " order by Name limit ? offset ?", args + [size, (page - 1) * size]
            ).fetchall()
        finally:
            c.close()
        mp = mdc_dir_map() if FEATURES["mdc"] else {}
        items = []
        for r in rows:
            path = r["Path"] or ""
            folder = os.path.dirname(emby_host(path))
            has_nfo = has_poster_file = False
            try:
                fs = os.listdir(folder)
                has_nfo = any(x.lower().endswith(".nfo") for x in fs)
                has_poster_file = any("poster" in x.lower() for x in fs)
            except Exception:
                pass
            m = mp.get(folder)
            items.append({
                "id": r["Id"], "name": r["Name"] or os.path.basename(folder) or "", "path": path, "folder": folder,
                "lib": lib_of_path(path, elibs),
                "has_poster": "Primary" in (r["Images"] or ""),
                "has_overview": bool((r["Overview"] or "").strip()),
                "has_nfo": has_nfo, "has_poster_file": has_poster_file,
                "mdc_id": m[0] if m else None, "mdc_number": m[1] if m else "",
                "poster": "/api/emby/poster?id=%s" % r["Id"],
            })
        payload = json.dumps({"total": total, "page": page, "size": size, "items": items, "sid": emby_server_id()}, ensure_ascii=False)
        _ITEMS_CACHE[ck] = (time.time(), payload)
        if len(_ITEMS_CACHE) > 300:
            for k in sorted(_ITEMS_CACHE, key=lambda k: _ITEMS_CACHE[k][0])[:100]:
                _ITEMS_CACHE.pop(k, None)
        self._send(200, payload)

    def _emby_poster(self, q):
        iid = (q.get("id") or [""])[0]
        if not re.fullmatch(r"[0-9a-fA-F]{4,64}", iid):
            return self._send(400, '{"error":"bad id"}')
        # 1) 本地图片优先（Images 字段里的文件路径），Emby 关了也能出图
        row = item_row(iid)
        if row:
            hp = _images_local(row).get("Primary")
            if hp and os.path.isfile(hp):
                return self._file(hp)
            folder = os.path.dirname(_media_host_file(row["Path"] or ""))
            p = _find_poster(folder, os.listdir(folder)) if folder and os.path.isdir(folder) else ""
            if p and os.path.isfile(p):
                return self._file(p)
        # 2) 兜底：Emby 服务端
        try:
            code, b = emby_api("/Items/%s/Images/Primary" % iid, params={"maxHeight": 420, "quality": 90}, raw=True, timeout=10)
            if b:
                return self._send(200, b, "image/jpeg")
        except Exception:
            pass
        return self._send(404, "not found", "text/plain")

    def _emby_image(self, q):
        iid = (q.get("id") or [""])[0]
        kind = (q.get("kind") or ["backdrop"])[0]
        if not re.fullmatch(r"[0-9a-fA-F]{4,64}", iid):
            return self._send(400, '{"error":"bad id"}')
        row = item_row(iid)
        if row:
            imgs = _images_local(row)
            hp = imgs.get("Backdrop") if kind != "poster" else imgs.get("Primary")
            if not hp:
                folder = os.path.dirname(_media_host_file(row["Path"] or ""))
                hp = _find_art(folder, ("fanart", "backdrop", "thumb") if kind != "poster" else ("poster", "folder", "cover"))
            if hp and os.path.isfile(hp):
                return self._file(hp)
        try:
            code, b = emby_api("/Items/%s/Images/%s" % (iid, "Backdrop" if kind != "poster" else "Primary"),
                               params={"maxHeight": 720, "quality": 85}, raw=True, timeout=10)
            if b:
                return self._send(200, b, "image/jpeg")
        except Exception:
            pass
        return self._send(404, "not found", "text/plain")

    def _local_stream(self, q):
        p = (q.get("p") or [""])[0]
        if not p:
            return self._send(400, '{"error":"bad path"}')
        try:
            hp = os.path.realpath(p)
        except Exception:
            return self._send(400, '{"error":"bad path"}')
        if not _allowed_media_file(hp) or not os.path.isfile(hp):
            return self._send(404, '{"error":"not found"}', "text/plain")
        try:
            size = os.path.getsize(hp)
            ctype = mimetypes.guess_type(hp)[0] or "video/mp4"
            rng = self.headers.get("Range") or ""
            start, end, code = 0, size - 1, 200
            if rng.startswith("bytes="):
                spec = rng[6:].split(",")[0].strip()
                a, _, b = spec.partition("-")
                try:
                    if a == "":
                        start = max(0, size - int(b))
                    else:
                        start = int(a)
                        if b:
                            end = min(size - 1, int(b))
                except Exception:
                    start, end = 0, size - 1
                if start > end or start >= size:
                    self.send_response(416)
                    self.send_header("Content-Range", "bytes */%d" % size)
                    self.send_header("Content-Length", "0")
                    self.end_headers()
                    return
                code = 206
            length = end - start + 1
            self.send_response(code)
            self.send_header("Content-Type", ctype)
            self.send_header("Accept-Ranges", "bytes")
            self.send_header("Content-Length", str(length))
            if code == 206:
                self.send_header("Content-Range", "bytes %d-%d/%d" % (start, end, size))
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            if self.command == "HEAD":
                return
            try:
                with open(hp, "rb") as f:
                    f.seek(start)
                    left = length
                    while left > 0:
                        b = f.read(min(262144, left))
                        if not b:
                            break
                        self.wfile.write(b)
                        left -= len(b)
            except (BrokenPipeError, ConnectionResetError, OSError):
                pass
        except Exception:
            try:
                self.send_response(500)
                self.end_headers()
            except Exception:
                pass

    def _emby_action(self):
        n = int(self.headers.get("Content-Length") or 0)
        if n > 16384:
            return self._send(413, '{"error":"too large"}')
        try:
            req = json.loads(self.rfile.read(n) or b"{}")
            act = str(req.get("action") or "")
            iid = str(req.get("id") or "")
        except Exception:
            return self._send(400, '{"error":"bad request"}')
        if not re.fullmatch(r"[0-9a-fA-F]{4,64}", iid):
            return self._send(400, '{"error":"bad id"}')
        try:
            if act == "refresh":
                code, _ = emby_api(
                    "/Items/%s/Refresh" % iid, method="POST",
                    params={"MetadataRefreshMode": "FullRefresh", "ImageRefreshMode": "FullRefresh",
                            "ReplaceAllMetadata": "false", "ReplaceAllImages": "false", "Recursive": "false"},
                    timeout=60)
                return self._send(200, json.dumps({"ok": True, "code": code}, ensure_ascii=False))

            if act == "nfo_push":
                c = emby_db()
                try:
                    r = c.execute("select Path from MediaItems where Id = ?", (iid,)).fetchone()
                finally:
                    c.close()
                if not r or not r["Path"]:
                    return self._send(404, '{"error":"item not found"}')
                folder = os.path.dirname(emby_host(r["Path"]))
                stem = os.path.splitext(os.path.basename(r["Path"]))[0]
                nfo = parse_nfo_folder(folder, stem=stem)
                if not nfo:
                    return self._send(400, '{"error":"目录里没有 NFO 文件"}')
                changed = []
                if nfo["plot"] or nfo["genres"] or nfo["premiered"] or nfo["year"]:
                    _, users = emby_api("/Users")
                    uid = (users or [{}])[0].get("Id")
                    if not uid:
                        return self._send(502, '{"error":"拿不到 Emby 用户"}')
                    _, dto = emby_api("/Users/%s/Items/%s" % (uid, iid))
                    if nfo["plot"]:
                        dto["Overview"] = nfo["plot"]; changed.append("Overview")
                    if nfo["genres"]:
                        dto["Genres"] = nfo["genres"]
                        dto["GenreItems"] = [{"Name": g} for g in nfo["genres"]]
                        changed.append("Genres")
                    if nfo["premiered"]:
                        dto["PremiereDate"] = nfo["premiered"] + "T00:00:00.0000000Z"; changed.append("PremiereDate")
                    if nfo["year"]:
                        dto["ProductionYear"] = int(nfo["year"]); changed.append("ProductionYear")
                    emby_api("/Items/%s" % iid, method="POST", body=dto, timeout=60)
                return self._send(200, json.dumps({"ok": True, "changed": changed, "nfo": nfo["file"],
                                                   "empty_plot": not bool(nfo["plot"])}, ensure_ascii=False))

            if act == "mdc_restart":
                if not FEATURES["mdc"]:
                    return self._send(400, json.dumps({"error": "MDCNG 未启用"}, ensure_ascii=False))
                c = emby_db()
                try:
                    r = c.execute("select Path from MediaItems where Id = ?", (iid,)).fetchone()
                finally:
                    c.close()
                if not r or not r["Path"]:
                    return self._send(404, '{"error":"item not found"}')
                folder = os.path.dirname(emby_host(r["Path"]))
                m = mdc_dir_map().get(folder)
                if not m:
                    return self._send(404, '{"error":"没有匹配到 MDC 任务"}')
                # 源文件已不在监控目录时，MDC 重刮只会失败
                try:
                    c2 = db()
                    try:
                        r2 = c2.execute("select source_path from task where id = ?", (m[0],)).fetchone()
                    finally:
                        c2.close()
                    src = host_path(r2["source_path"] or "") if r2 else None
                    if not src or not os.path.exists(src):
                        return self._send(409, json.dumps({"error": "源文件已不在 MDCNG 监控目录，MDC 重刮会失败；请改用 Emby 刷新或 NFO 回写"}, ensure_ascii=False))
                except Exception:
                    pass
                code, text = self._mdc("/api/tasks/%d/restart" % m[0], {})
                _STATS["t"] = 0.0
                return self._send(200 if code < 400 else code,
                                  json.dumps({"ok": code < 400, "mdc_id": m[0], "code": code,
                                              "body": text[:300]}, ensure_ascii=False))

            return self._send(400, '{"error":"unknown action"}')
        except urllib.error.HTTPError as e:
            return self._send(502, json.dumps({"error": "Emby 返回 %s" % e.code, "body": e.read().decode("utf-8", "replace")[:300]}, ensure_ascii=False))
        except Exception as e:
            return self._send(500, json.dumps({"error": str(e)}, ensure_ascii=False))


if __name__ == "__main__":
    try:
        os.makedirs(DATA_DIR, exist_ok=True)
    except Exception:
        pass
    info = resolve_features()
    print("[mma] version=%s" % VERSION, flush=True)
    print("[mma] config=%s emby_db=%s (%s) progress=%s" % (
        CONFIG_FILE, EMBY_DB, "ok" if emby_db_ok() else "missing", PROGRESS_FILE), flush=True)
    print("[features] mdc=%s source=%s reason=%s" % (info["mdc"], info["mdc_source"], info["mdc_reason"]), flush=True)
    threading.Thread(target=stats_refresher, daemon=True).start()
    srv = ThreadingHTTPServer((HOST, PORT), Handler)
    print("listening on %s:%d" % (HOST, PORT), flush=True)
    srv.serve_forever()
