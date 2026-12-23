#!/usr/bin/env bash
# MMA 发布自动化脚本（v2 / Go + TS）
#
# 用法：
#   scripts/release.sh <version> [--skip-test] [--skip-docker] [--no-push] [--no-tg]
#
#   <version>   例如 1.02.4（不带 v；补位只允许 1 位数字，满 9 进位到 .0）
#
# 前置：
#   1. 在 CHANGELOG.md 写好 `## V<version>` 小节（脚本会把它作为 Release 说明与 TG 摘要）
#   2. 工作区除 CHANGELOG.md 外无未提交改动
#
# 流程：
#   bump internal/config/runtime.go -> go vet/test/build -> docker build
#   -> commit -> tag -> 源码 tarball -> push 分支+tag -> GitHub Release -> TG 群通知
#
# 可用环境变量：
#   GITHUB_REPO=owner/repo         默认 Fanxing-9049/mma-workbench
#   GH_TOKEN_FILE=/path/token      GitHub PAT 文件，默认 /root/.hermes/profiles/bruce2/github_token
#   RELEASE_DIR=/path              tarball 输出目录，默认 /vol1/hermes/releases
#   RELEASE_BOT_DIR=/path          统一发布机器人目录，默认 /vol1/hermes/tools/release_bot
#   HERMES_ENV=/path/.env          默认 /root/.hermes/profiles/bruce2/.env
#   TG_CHAT_ID=...                 默认 -1001752693975（由 release_bot/config.json 固定）

set -euo pipefail

VERSION="${1:-}"
if [ -z "$VERSION" ]; then
  echo "用法: $0 <version> [--skip-test] [--skip-docker] [--no-push] [--no-tg]" >&2
  exit 2
fi
shift
VERSION="${VERSION#v}"

SKIP_TEST=0
SKIP_DOCKER=0
NO_PUSH=0
NO_TG=0
for arg in "$@"; do
  case "$arg" in
    --skip-test) SKIP_TEST=1 ;;
    --skip-docker) SKIP_DOCKER=1 ;;
    --no-push) NO_PUSH=1 ;;
    --no-tg) NO_TG=1 ;;
    *) echo "未知参数: $arg" >&2; exit 2 ;;
  esac
done

if ! [[ "$VERSION" =~ ^[0-9]+\.[0-9]{2}\.[0-9]$ ]]; then
  echo "版本号格式不合法: $VERSION（应为 X.YY.Z，Z 为 1 位数字，例如 1.02.4）" >&2
  exit 2
fi

REPO_DIR="$(git rev-parse --show-toplevel)"
cd "$REPO_DIR"

CONFIG="internal/config/runtime.go"
CHANGELOG="CHANGELOG.md"
GITHUB_REPO="${GITHUB_REPO:-Fanxing-9049/mma-workbench}"
GH_TOKEN_FILE="${GH_TOKEN_FILE:-/root/.hermes/profiles/bruce2/github_token}"
RELEASE_DIR="${RELEASE_DIR:-/vol1/hermes/releases}"
HERMES_ENV="${HERMES_ENV:-/root/.hermes/profiles/bruce2/.env}"
TG_CHAT_ID="${TG_CHAT_ID:--1001752693975}"
TAG="v${VERSION}"
ARCHIVE_NAME="mma-${VERSION}.tar.gz"

CUR="$(grep -oE 'Version:[[:space:]]+"[^"]+"' "$CONFIG" | head -1 | sed -E 's/.*"([^"]+)"/\1/')"
if [ -z "$CUR" ]; then
  echo "无法从 $CONFIG 读取当前版本" >&2
  exit 1
fi
if [ "$(printf '%s\n%s\n' "$CUR" "$VERSION" | sort -V | tail -1)" != "$VERSION" ] || [ "$CUR" = "$VERSION" ]; then
  echo "新版本 $VERSION 必须大于当前版本 $CUR" >&2
  exit 1
fi
if git rev-parse -q --verify "refs/tags/$TAG" >/dev/null; then
  echo "tag $TAG 已存在" >&2
  exit 1
fi

# 工作区只允许 CHANGELOG.md 有未提交改动（脚本自己改 config.go 与提交）
DIRTY="$(git status --porcelain | grep -vE '^(.M|M.|MM|.M) CHANGELOG\.md$' || true)"
if [ -n "$DIRTY" ]; then
  echo "工作区有未提交改动，请先处理（只允许 CHANGELOG.md 有改动）:" >&2
  echo "$DIRTY" >&2
  exit 1
fi

# CHANGELOG 必须有对应小节，并提取为 Release 说明
if ! grep -qE "^## V${VERSION}([^0-9]|$)" "$CHANGELOG"; then
  echo "$CHANGELOG 缺少 '## V${VERSION}' 小节，请先写好再发布" >&2
  exit 1
fi
NOTES_FILE="$(mktemp)"
trap 'rm -f "$NOTES_FILE"' EXIT
awk -v ver="$VERSION" '
  $0 ~ "^## V"ver"([^0-9]|$)" { on=1; next }
  on && /^## V[0-9]/ { exit }
  on { print }
' "$CHANGELOG" | sed -e '/./,$!d' > "$NOTES_FILE"
if [ ! -s "$NOTES_FILE" ]; then
  echo "无法从 $CHANGELOG 提取 V${VERSION} 说明" >&2
  exit 1
fi

echo "==> 版本 ${CUR} -> ${VERSION}"
python3 - "$CONFIG" "$CUR" "$VERSION" <<'PY'
import re, sys
path, old, new = sys.argv[1], sys.argv[2], sys.argv[3]
s = open(path).read()
pat = re.compile(r'(Version:\s+)"' + re.escape(old) + r'"')
new_s, n = pat.subn(lambda m: m.group(1) + '"' + new + '"', s, count=1)
if n != 1:
    raise SystemExit(f"config.go 中未找到 Version: {old!r}")
open(path, "w").write(new_s)
PY

if [ "$SKIP_TEST" = 0 ]; then
  echo "==> go vet / go test / go build"
  CGO_ENABLED=0 go vet ./...
  TMPDIR=/tmp CGO_ENABLED=0 go test -count=1 ./...
  CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o dist/mma ./cmd/mma
else
  echo "==> 跳过测试（--skip-test）"
  CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o dist/mma ./cmd/mma
fi

if [ "$SKIP_DOCKER" = 0 ]; then
  echo "==> docker build mma-workbench-go:${VERSION}"
  docker build -t "mma-workbench-go:${VERSION}" .
else
  echo "==> 跳过 docker build（--skip-docker）"
fi

echo "==> commit / tag"
git add "$CONFIG" "$CHANGELOG"
if ! git diff --cached --quiet; then
  git commit -q -m "release: V${VERSION}"
fi
git tag "$TAG"

echo "==> 源码 tarball"
mkdir -p "$RELEASE_DIR"
git archive --format=tar.gz --prefix="mma-${VERSION}/" "$TAG" -o "${RELEASE_DIR}/${ARCHIVE_NAME}"
ls -la "${RELEASE_DIR}/${ARCHIVE_NAME}"

RELEASE_URL=""
if [ "$NO_PUSH" = 0 ]; then
  if [ ! -f "$GH_TOKEN_FILE" ]; then
    echo "缺少 GitHub token 文件: $GH_TOKEN_FILE" >&2
    exit 1
  fi
  BRANCH="$(git rev-parse --abbrev-ref HEAD)"
  echo "==> push ${BRANCH} + ${TAG}"
  git -c credential.helper="!f() { echo username=x-access-token; echo password=\$(cat '$GH_TOKEN_FILE'); }; f" \
    -c http.postBuffer=524288000 -c http.version=HTTP/1.1 \
    push "https://github.com/${GITHUB_REPO}.git" "$BRANCH" "refs/tags/$TAG"

  echo "==> GitHub Release"
  RELEASE_URL="$(python3 - "$GITHUB_REPO" "$GH_TOKEN_FILE" "$TAG" "$VERSION" "$NOTES_FILE" <<'PY'
import json, sys, urllib.request, urllib.error
repo, token_file, tag, version, notes_file = sys.argv[1:6]
tok = open(token_file).read().strip()
body = open(notes_file).read().strip()
base = f"https://api.github.com/repos/{repo}/releases"
headers = {"Authorization": "Bearer " + tok, "Accept": "application/vnd.github+json", "Content-Type": "application/json"}
payload = {"tag_name": tag, "name": f"V{version}", "body": body, "target_commitish": "refactor/v2"}

def call(method, url, data=None):
    req = urllib.request.Request(url, data=json.dumps(data).encode() if data is not None else None, headers=headers, method=method)
    with urllib.request.urlopen(req) as r:
        return json.load(r)

try:
    rel = call("POST", base, payload)
except urllib.error.HTTPError as e:
    if e.code != 422:
        raise
    rel = call("GET", f"{base}/tags/{tag}")
    rel = call("PATCH", f"{base}/{rel['id']}", {"name": payload["name"], "body": body})
print(rel["html_url"])
PY
)"
  echo "Release: ${RELEASE_URL}"
else
  echo "==> 跳过推送（--no-push）"
fi

if [ "$NO_TG" = 0 ]; then
  RELEASE_BOT_DIR="${RELEASE_BOT_DIR:-/vol1/hermes/tools/release_bot}"
  PUBLISH_PY="$RELEASE_BOT_DIR/publish.py"
  if [ ! -f "$PUBLISH_PY" ]; then
    echo "!! 未找到发布机器人脚本 $PUBLISH_PY，跳过 TG 通知" >&2
  else
    echo "==> TG 群通知（release_bot @fanxingART_bot）"
    TG_NOTES="$(mktemp)"
    python3 - "$NOTES_FILE" "$TG_NOTES" <<'PY'
import html, sys
src, dst = sys.argv[1], sys.argv[2]
lines = [l.strip() for l in open(src, encoding="utf-8") if l.strip()]
bullets = [l for l in lines if l.startswith("- ")]
items = [b[2:].replace("`", "") for b in bullets] if bullets else lines[:6]
out = ["· " + html.escape(x) for x in items[:8]]
open(dst, "w", encoding="utf-8").write("\n".join(out) + "\n")
PY
    python3 "$PUBLISH_PY" \
      --project "MMA" \
      --version "v${VERSION}" \
      --release-url "${RELEASE_URL:-https://github.com/${GITHUB_REPO}/releases/tag/${TAG}}" \
      --notes-file "$TG_NOTES"
    rm -f "$TG_NOTES"
  fi
else
  echo "==> 跳过 TG 通知（--no-tg）"
fi

echo "==> 完成 V${VERSION} (${TAG})"
