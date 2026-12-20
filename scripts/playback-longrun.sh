#!/usr/bin/env bash
# 播放器长测脚本：真实拉流 N 秒，同时采样服务健康与内存。
# 用法: scripts/playback-longrun.sh BASE_URL USER PASS ITEM_ID SECONDS
# 例:   scripts/playback-longrun.sh http://127.0.0.1:9216 admin PASS mv_xxx 1800
set -u
BASE="${1:?BASE_URL}"; USER="${2:?USER}"; PASS="${3:?PASS}"; ITEM="${4:?ITEM_ID}"; SECS="${5:-600}"
command -v ffmpeg >/dev/null || { echo "需要 ffmpeg"; exit 2; }
TMP=$(mktemp -d "${TMPDIR:-/tmp}/mma-longrun.XXXXXX")
JAR="$TMP/cookies.txt"
PROG="$TMP/progress.txt"
ERR="$TMP/ffmpeg.err"
SAMPLE="$TMP/samples.log"
trap 'kill ${LOOP_PID:-} 2>/dev/null; rm -rf "$TMP"' EXIT

code=$(curl -sS -o "$TMP/login.json" -w '%{http_code}' -c "$JAR" -X POST "$BASE/api/login" \
  -H 'Content-Type: application/json' --data "{\"user\":\"$USER\",\"pass\":\"$PASS\"}")
if [ "$code" != "200" ]; then echo "登录失败 HTTP $code: $(cat "$TMP/login.json")"; exit 1; fi

code=$(curl -sS -o "$TMP/play.json" -w '%{http_code}' -b "$JAR" "$BASE/api/emby/play?id=$ITEM")
if [ "$code" != "200" ]; then echo "取播放信息失败 HTTP $code: $(head -c 200 "$TMP/play.json")"; exit 1; fi
SRC=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("src",""))' "$TMP/play.json")
NAME=$(python3 -c 'import json,sys; print(json.load(open(sys.argv[1])).get("name",""))' "$TMP/play.json")
[ -n "$SRC" ] || { echo "play 响应没有 src: $(head -c 300 "$TMP/play.json")"; exit 1; }
case "$SRC" in http*) URL="$SRC";; *) URL="$BASE$SRC";; esac
COOKIE=$(python3 - "$JAR" <<'PY'
import sys
for line in open(sys.argv[1]):
    if line.startswith('#HttpOnly_'): line=line[len('#HttpOnly_'):]
    if line.startswith('#') or not line.strip(): continue
    f=line.strip().split('\t')
    if len(f)>=7: print(f[5]+'='+f[6], end='; ')
PY
)
echo "长测开始: item=$ITEM name=$NAME duration=${SECS}s url=$URL"
RSS_PATTERN="${MMA_PROC_PATTERN:-mma-go-standalone}"
(
  while :; do
    hz=$(curl -sS --max-time 5 "$BASE/healthz" 2>/dev/null)
    rss=$(pgrep -f "$RSS_PATTERN" | head -1 | xargs -r -I{} ps -o rss= -p {} 2>/dev/null | tr -d ' ')
    echo "$(date +%H:%M:%S) healthz=${hz:-FAIL} rss_kb=${rss:-NA}" >> "$SAMPLE"
    sleep 10
  done
) &
LOOP_PID=$!

START=$(date +%s)
ffmpeg -hide_banner -nostdin -loglevel error -re -headers "Cookie: $COOKIE" -user_agent "MMA-LongRun/1.0" \
  -i "$URL" -t "$SECS" -f null - -progress "$PROG" -nostats 2>"$ERR"
RC=$?
ELAPSED=$(( $(date +%s) - START ))
kill $LOOP_PID 2>/dev/null; wait $LOOP_PID 2>/dev/null
FRAMES=$(grep '^frame=' "$PROG" | tail -1 | cut -d= -f2)
OUT_MS=$(grep '^out_time_ms=' "$PROG" | tail -1 | cut -d= -f2)
ERRS=$(grep -c . "$ERR")
HZ_FAIL=$(grep -c 'healthz=FAIL' "$SAMPLE")
RSS_MAX=$(awk -F'rss_kb=' '/rss_kb=[0-9]/{split($2,a," "); if(a[1]+0>m)m=a[1]+0} END{print m+0}' "$SAMPLE")
RSS_MIN=$(awk -F'rss_kb=' '/rss_kb=[0-9]/{split($2,a," "); if(!n||a[1]+0<m)m=a[1]+0; n=1} END{print m+0}' "$SAMPLE")
echo "---- 结果 ----"
echo "ffmpeg_rc=$RC elapsed=${ELAPSED}s frames=${FRAMES:-0} out_time_ms=${OUT_MS:-0} stderr_lines=$ERRS"
echo "healthz_fail=$HZ_FAIL samples=$(wc -l < "$SAMPLE") rss_kb_min=$RSS_MIN rss_kb_max=$RSS_MAX"
[ "$ERRS" -gt 0 ] && { echo "---- ffmpeg stderr (前 10 行) ----"; head -10 "$ERR"; }
if [ "$RC" != "0" ] || [ "$HZ_FAIL" != "0" ]; then echo "长测失败"; exit 1; fi
echo "长测通过"
