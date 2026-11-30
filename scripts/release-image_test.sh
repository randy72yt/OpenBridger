#!/usr/bin/env bash
# 回归：obctl build 默认拒绝；release-image.sh 的 git/磁盘闸门。不连生产，不构建镜像。
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/.." && pwd)
OBCTL=$ROOT/docs/openbridger/scripts/obctl.sh
REL=$ROOT/scripts/release-image.sh

fail() {
  printf 'FAIL: %s\n' "$*" >&2
  exit 1
}

assert_grep() {
  local haystack="$1" needle="$2"
  printf '%s\n' "$haystack" | grep -q -- "$needle" || fail "缺少「$needle」。输出: $haystack"
}

assert_absent() {
  local haystack="$1" needle="$2"
  if printf '%s\n' "$haystack" | grep -q -- "$needle"; then
    fail "不应出现「$needle」。输出: $haystack"
  fi
}

out=$(bash "$OBCTL" build main 2>&1) && fail "obctl build 默认应非 0"
assert_grep "$out" "生产机禁止编译"
assert_grep "$out" "scripts/release-image.sh"
assert_grep "$out" "OBCTL_ALLOW_SERVER_BUILD=YES"
assert_absent "$out" "build pid="

out=$(OBCTL_ALLOW_SERVER_BUILD=yes bash "$OBCTL" build main 2>&1) && fail "小写 yes 仍应拒绝"
assert_grep "$out" "生产机禁止编译"
assert_absent "$out" "build pid="

out=$(OBCTL_ALLOW_SERVER_BUILD=1 bash "$OBCTL" build main 2>&1) && fail "OBCTL_ALLOW_SERVER_BUILD=1 仍应拒绝"
assert_grep "$out" "生产机禁止编译"
assert_absent "$out" "build pid="

out=$(OBCTL_ALLOW_SERVER_BUILD=YES bash "$OBCTL" build 2>&1) && fail "紧急开口无参数应走用法错误"
assert_grep "$out" "用法: obctl build"
assert_grep "$out" "EMERGENCY"
assert_absent "$out" "生产机禁止编译"
assert_absent "$out" "build pid="

out=$(bash "$OBCTL" help 2>&1)
assert_grep "$out" "OBCTL_ALLOW_SERVER_BUILD=YES"
assert_grep "$out" "scripts/release-image.sh"
assert_grep "$out" "build-status"
assert_grep "$out" "不会开始构建"

out=$(bash "$OBCTL" build-status 2>&1 || true)
assert_absent "$out" "生产机禁止编译"
assert_absent "$out" "build pid="
assert_absent "$out" "docker build"
assert_absent "$out" "go build"

out=$(bash "$REL" --help 2>&1)
assert_grep "$out" "linux/amd64"
assert_grep "$out" "70%"
assert_grep "$out" "不执行 obctl deploy"
assert_absent "$out" "SESSION_SECRET"
assert_absent "$out" "SQL_DSN"

out=$(bash "$REL" a b 2>&1) && fail "多余参数应拒绝"
assert_grep "$out" "用法:"

out=$(bash "$REL" --nope 2>&1) && fail "未知参数应拒绝"
assert_grep "$out" "未知参数"

# Path is absolute so the test can be run from any cwd. shellcheck cannot follow it.
# shellcheck disable=SC1090,SC1091
source "$REL"

sample=$(printf '%s\n' \
  'Filesystem 1024-blocks Used Available Capacity Mounted on' \
  '/dev/vda1 100 69 31 69% /' \
  '/dev/vdb 100 10 90 10% /var/lib/docker')
disk_out=$(printf '%s\n' "$sample" | disk_within_limit 70)
assert_grep "$disk_out" "/ 69"
assert_grep "$disk_out" "/var/lib/docker 10"

over=$(printf '%s\n' \
  'Filesystem 1024-blocks Used Available Capacity Mounted on' \
  '/dev/vda1 100 70 30 70% /')
err=$(printf '%s\n' "$over" | disk_within_limit 70 2>&1) && fail "70% 应拒绝"
assert_grep "$err" "70%"

err=$(printf '%s\n' 'Filesystem 1024-blocks Used Available Capacity Mounted on' | disk_within_limit 70 2>&1) && fail "空 df 应拒绝"
assert_grep "$err" "没有数据行"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
git -C "$tmp" init -q -b main
git -C "$tmp" config user.email test@example.com
git -C "$tmp" config user.name test
printf 'a\n' > "$tmp/file"
git -C "$tmp" add file
git -C "$tmp" commit -q -m init
first=$(git -C "$tmp" rev-parse HEAD)
printf 'b\n' >> "$tmp/file"
git -C "$tmp" add file
git -C "$tmp" commit -q -m second

tag=$(cd "$tmp" && gate_git_ref)
case "$tag" in
  [0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f][0-9a-f]*) ;;
  *) fail "干净仓库的 tag 非法: $tag" ;;
esac
tag2=$(cd "$tmp" && gate_git_ref HEAD)
[ "$tag" = "$tag2" ] || fail "显式 HEAD 应得到同一 tag"

err=$(cd "$tmp" && gate_git_ref "$first" 2>&1) && fail "HEAD 与 ref 不一致应拒绝"
assert_grep "$err" "不是"

printf 'dirty\n' >> "$tmp/file"
err=$(cd "$tmp" && gate_git_ref 2>&1) && fail "脏工作区无 ref 应拒绝"
assert_grep "$err" "不干净"
err=$(cd "$tmp" && gate_git_ref HEAD 2>&1) && fail "脏工作区加 ref 应拒绝"
assert_grep "$err" "不干净"

remote_calls=$(grep -n 'remote_ssh' "$REL")
assert_grep "$remote_calls" 'remote_ssh "$load_command"'
assert_absent "$remote_calls" "deploy"
assert_absent "$remote_calls" "compose"

# Stage a real compressed byte stream into a fixture daemon. The remote shell
# executes the same check-and-load code, with only its lock path relocated.
(
  tag=123456789
  image_id="sha256:$(printf '%064d' 1)"
  other_id="sha256:$(printf '%064d' 2)"
  stage_root="$tmp/stage"
  mkdir "$stage_root"
  docker() {
    case "$1 $2" in
      'save openbridger:123456789') echo "$image_id" ;;
      'image ls') if [ -f "$stage_root/id" ]; then cat "$stage_root/id"; fi ;;
      'load ') cat > "$stage_root/id"; echo loaded >> "$stage_root/actions" ;;
      'image inspect') echo "${INSPECT_ID:-$(cat "$stage_root/id")} linux/amd64" ;;
      *) return 1 ;;
    esac
  }
  flock() { return 0; }
  export -f docker flock
  export stage_root image_id
  remote_ssh() {
    local command="$1"
    if [[ "$command" == *'flock -n 9'* ]]; then
      if [[ -n "${RACE_ID:-}" ]]; then echo "$RACE_ID" > "$stage_root/id"; fi
      command=${command//\/srv\/openbridger\/\.deploy.lock/$stage_root\/lock}
    fi
    bash -c "$command"
  }
  (stage_image "$tag" "$image_id") >/dev/null || fail "传入镜像失败"
  (stage_image "$tag" "$image_id") >/dev/null || fail "同一镜像无法重复核验"
  [[ "$(cat "$stage_root/actions")" == loaded ]] || fail "重复上传镜像"
  export INSPECT_ID="$other_id"
  (stage_image "$tag" "$image_id") >/dev/null 2>&1 && fail "服务器镜像 ID 错误仍通过"
  unset INSPECT_ID
  echo "$other_id" > "$stage_root/id"
  (stage_image "$tag" "$image_id") >/dev/null 2>&1 && fail "覆盖已有同名镜像"
  rm "$stage_root/id"
  (RACE_ID="$other_id" stage_image "$tag" "$image_id") >/dev/null 2>&1 && fail "覆盖并发加载的镜像"
  [[ "$(cat "$stage_root/id")" == "$other_id" ]] || fail "并发加载的镜像已被修改"
)

# Exercise the actual deploy/rollback functions against an isolated Docker
# command fixture. Distinct image IDs deliberately share a health version.
(
  source "$OBCTL"
  OB="$tmp/ops"
  mkdir -p "$OB"
  old_id="sha256:$(printf '%064d' 1)"
  new_id="sha256:$(printf '%064d' 2)"
  wrong_id="sha256:$(printf '%064d' 3)"
  fixture_reset() {
    printf '%s\n' old > "$OB/tag"
    printf '%s\n' "$old_id" > "$OB/id"
    printf '%s\n' "$old_id" > "$OB/old-image"
    : > "$OB/calls"
    rm -f "$OB/.prev-tag" "$OB/.prev-release"
  }
  flock() { [[ "${LOCK_BUSY:-0}" == 0 ]]; }
  sleep() { SECONDS=$((SECONDS + 91)); }
  cmd_smoke() { return 0; }
  docker() {
    case "$1 $2" in
      'image inspect')
        case "${!#}" in
          openbridger:old) cat "$OB/old-image" ;;
          openbridger:new) printf '%s\n' "$new_id" ;;
          *) return 1 ;;
        esac ;;
      'container ls') echo "$APP_CONTAINER" ;;
      'inspect --format') cat "$OB/id" ;;
      "inspect $APP_CONTAINER") printf 'openbridger:%s\n' "$(cat "$OB/tag")" ;;
      'ps --format') printf '%s\n' "$APP_CONTAINER" openbridger-mysql-1 openbridger-redis-1 ;;
      *) return 1 ;;
    esac
  }
  compose() {
    [[ "$*" == 'up -d --no-build --pull never' ]] || return 1
    echo "$OBTAG" >> "$OB/calls"
    echo "$OBTAG" > "$OB/tag"
    case "$OBTAG" in
      new) printf '%s\n' "$new_id" > "$OB/id"
           case "${FAULT:-}" in partial) return 1 ;; wrong) echo "$wrong_id" > "$OB/id" ;; esac ;;
      old) echo "$old_id" > "$OB/id" ;;
      *) return 1 ;;
    esac
  }
  STATUS_BODY='{"success":true,"data":{"version":"0.1.5"}}'
  curl() { printf '%s\n' "$STATUS_BODY"; }
  fixture_reset
  (cmd_deploy new) >/dev/null || fail "部署有效候选失败"
  (cmd_deploy new) >/dev/null || fail "相同候选重复部署失败"
  [[ "$(cat "$OB/.prev-release")" == "old $old_id" ]] || fail "覆盖了回滚目标"
  (cmd_rollback) >/dev/null || fail "默认回滚失败"
  [[ "$(cat "$OB/id")" == "$old_id" ]] || fail "未恢复上一镜像"
  for FAULT in partial wrong; do
    fixture_reset
    (cmd_deploy new) >/dev/null && fail "$FAULT 被判定成功"
    [[ "$(cat "$OB/calls")" == $'new\nold' && "$(cat "$OB/id")" == "$old_id" ]] || fail "$FAULT 未恢复原镜像"
  done
  unset FAULT
  fixture_reset
  (cmd_deploy new) >/dev/null
  echo "$wrong_id" > "$OB/old-image"
  (cmd_rollback) >/dev/null && fail "接受了已替换的回滚镜像"
  [[ "$(cat "$OB/id")" == "$new_id" ]] || fail "回滚标签检查改变了运行镜像"
  fixture_reset
  (LOCK_BUSY=1 cmd_deploy new) >/dev/null && fail "并发发布未被阻止"
  [[ ! -s "$OB/calls" ]] || fail "发布锁未生效"
  STATUS_BODY='{"success":false,"data":{"version":"0.1.5"}}'
  [[ "$(app_version)" == unreachable ]] || fail "业务失败状态被判定健康"
)
printf 'ok\n'
