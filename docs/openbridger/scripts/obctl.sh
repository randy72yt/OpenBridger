#!/usr/bin/env bash
# obctl — OpenBridger 一键运维 CLI（部署在服务器 /srv/openbridger/obctl）
# 用法: obctl <command> [args]     详见 obctl help
# 设计原则: 每个命令幂等、输出给人看、关键操作前自动预检、失败给明确下一步。
set -u
OB=/srv/openbridger
REPO=$OB/repo
APP_CONTAINER=repo-openbridger-1
COMPOSE_FILE=compose.release.yml
ENVFILE=$OB/.env

c_red()  { printf '\033[31m%s\033[0m\n' "$*"; }
c_grn()  { printf '\033[32m%s\033[0m\n' "$*"; }
c_ylw()  { printf '\033[33m%s\033[0m\n' "$*"; }
hdr()    { printf '\n=== %s ===\n' "$*"; }
die()    { c_red "ERROR: $*"; exit 1; }

compose() { (cd "$REPO" && OPENBRIDGER_IMAGE_TAG="${OBTAG:-$(cur_tag)}" docker compose -f "$COMPOSE_FILE" --env-file "$ENVFILE" "$@"); }

cur_tag() {
  docker inspect "$APP_CONTAINER" --format '{{.Config.Image}}' 2>/dev/null | awk -F: '{print $NF}'
}

http_code() { curl -s -o /dev/null -m 10 -w '%{http_code}' "$1" 2>/dev/null || echo 000; }

app_version() {
  curl -fsS -m 10 http://127.0.0.1:3000/api/status 2>/dev/null \
    | python3 -c "
import json, sys
status = json.load(sys.stdin)
version = (status.get('data') or {}).get('version')
if status.get('success') is not True or not isinstance(version, str) or not version.strip():
    sys.exit(1)
print(version)
" 2>/dev/null || echo "unreachable"
}

cmd_status() {
  hdr "Containers"
  docker ps -a --format 'table {{.Names}}\t{{.Status}}\t{{.Image}}' | grep -E 'NAMES|openbridger'
  hdr "App"
  echo "local /api/status version: $(app_version)   (image tag: $(cur_tag))"
  hdr "Host"
  echo "uptime: $(uptime | sed 's/^ *//')"
  free -m | awk 'NR==1||/Mem|Swap/'
  df -h / /var/lib/docker | awk 'NR==1||/\//'
}

cmd_smoke() {
  local fail=0
  hdr "L1 process"
  local v; v=$(app_version)
  [ "$v" = "unreachable" ] && { c_red "FAIL local /api/status"; fail=1; } || c_grn "OK  local /api/status version=$v"
  for c in "$APP_CONTAINER" openbridger-mysql-1 openbridger-redis-1; do
    docker ps --format '{{.Names}}' | grep -qx "$c" && c_grn "OK  container $c" || { c_red "FAIL container $c not running"; fail=1; }
  done
  hdr "L2 edge (Cloudflare + Nginx + TLS)"
  local l2_warn=0
  for u in https://openbridger.com/api/status https://api.openbridger.com/api/status https://docs.openbridger.com/; do
    local host code; host=$(echo "$u" | awk -F/ '{print $3}')
    if ! getent hosts "$host" >/dev/null 2>&1; then
      c_ylw "WARN $host 本机 DNS 未解析（阿里云内网 DNS 缓存滞后时常见，公网正常则不影响用户）"
      continue
    fi
    code=$(http_code "$u")
    if [ "$code" = 200 ]; then
      c_grn "OK  $code $u"
      continue
    fi
    if [ "$code" = "403" ] || [ "$code" = "429" ]; then
      # Cloudflare Bot Fight 会挑战服务器自己的出口 IP，403 不代表公网用户不可用。
      # 用源站直连区分"CF 层挑战"与"源站真挂了"：源站 200 判 WARN，源站也不健康才判 FAIL。
      local origin
      origin=$(curl -s -o /dev/null -m 8 -w '%{http_code}' \
        --resolve "openbridger.com:443:127.0.0.1" "https://openbridger.com/api/status" 2>/dev/null || echo 000)
      if [ "$origin" = "200" ]; then
        c_ylw "WARN $code $u（CF 挑战服务器出口；源站直连 200，需公网侧复核）"
        l2_warn=1
        continue
      fi
      c_red "FAIL $code $u（源站直连 $origin，源站也不健康）"
      fail=1
      continue
    fi
    c_red "FAIL $code $u"
    fail=1
  done
  [ "$l2_warn" = 1 ] && c_ylw "L2 有 WARN：请用非源站外网复核三域名（deploy 的回滚判定不依赖 L2）"
  [ $fail -eq 0 ] && c_grn "SMOKE PASS" || { c_red "SMOKE FAIL"; return 1; }
}

cmd_diag() {
  cmd_status
  hdr "Edge HTTP"
  for u in https://openbridger.com/api/status https://api.openbridger.com/api/status https://docs.openbridger.com/; do
    local host; host=$(echo "$u" | awk -F/ '{print $3}')
    getent hosts "$host" >/dev/null 2>&1 || { echo "NXDOMAIN  $host（记录未创建）"; continue; }
    echo "$(http_code "$u")  $u"
  done
  hdr "Backup freshness"
  cmd_backup_check || true
  hdr "Monitor last run"
  tail -n 3 "$OB/backups/monitor.log" 2>/dev/null || echo "(no monitor.log)"
  hdr "App errors (last 1h, tail 20)"
  docker logs --since 1h "$APP_CONTAINER" 2>&1 | grep -iE 'error|panic|fatal' | tail -n 20 || echo "(none)"
  hdr "MySQL slow/errors (tail 10)"
  docker logs --since 1h openbridger-mysql-1 2>&1 | grep -iE 'error|crash' | tail -n 10 || echo "(none)"
  c_ylw "提示: diag 只是体检；处置请按 docs/openbridger/ops-handbook.md 应急章节"
}

cmd_backup() {
  hdr "Manual backup"
  bash "$OB/backup.sh" || die "backup.sh failed, see $OB/backups/backup.log"
  tail -n 2 "$OB/backups/backup.log"
  ls -lh "$OB/backups"/latest-* | awk '{print $5, $9}'
  c_grn "BACKUP DONE （Mac 异地副本将在每日 09:30 自动拉取；急用可手动 scp）"
}

cmd_backup_check() {
  local f="$OB/backups/latest-mysql.sql.gz"
  [ -e "$f" ] || { c_red "FAIL 无备份文件 $f"; return 1; }
  local age_h size
  age_h=$(( ( $(date +%s) - $(stat -c %Y -L "$f") ) / 3600 ))
  size=$(du -h -L "$f" | cut -f1)
  if [ "$age_h" -lt 26 ]; then c_grn "OK  latest-mysql 年龄 ${age_h}h, 大小 $size"
  else c_red "FAIL latest-mysql 已 ${age_h}h（>26h），备份可能中断"; return 1; fi
}

cmd_restore() {
  local dump="${1:-}"
  [ -n "$dump" ] || die "用法: obctl restore <dump.sql.gz>   （先 ls -lh $OB/backups/ 选文件）"
  [ -f "$dump" ] || die "文件不存在: $dump"
  [ "${OBCTL_CONFIRM:-}" = "YES" ] || die "危险操作！确认后执行: OBCTL_CONFIRM=YES obctl restore $dump"
  hdr "Restore MySQL from $dump"
  c_ylw "1/4 停应用容器（防写入冲突）"
  docker stop "$APP_CONTAINER" || true
  c_ylw "2/4 灌入 dump"
  zcat "$dump" | docker exec -i openbridger-mysql-1 sh -c 'mysql -uroot -p"$MYSQL_ROOT_PASSWORD" openbridger' \
    || die "灌库失败！应用仍处于停止状态，检查 dump 后重试或换更早备份"
  c_ylw "3/4 起应用"
  docker start "$APP_CONTAINER"; sleep 8
  c_ylw "4/4 冒烟验证"
  cmd_smoke && c_grn "RESTORE DONE" || die "恢复后冒烟未过，立即 obctl diag 排查"
}

cmd_build() {
  # 生产机 2 vCPU / ~1.6GB。2026-11-10 obctl build（Dockerfile.dev 里的 docker build / go build）
  # 打挂 ob-prod，只能强制重启。默认拒绝；OBCTL_ALLOW_SERVER_BUILD=YES 仅限紧急排障。
  if [ "${OBCTL_ALLOW_SERVER_BUILD:-}" != "YES" ]; then
    c_red "ERROR: 生产机禁止编译（obctl build 默认拒绝）。"
    cat <<'EOF' >&2
ob-prod 是 2 vCPU / ~1.6GB。2026-11-10 在这台机器上跑 obctl build（docker build Dockerfile.dev，里面是 go build）打挂服务器，只能强制重启。
不要在 ob-prod 上执行 docker build、go build、docker compose build。build-status 只读，不会开始构建。

在运维 Mac（Intel x86_64，Docker Desktop）上构建并传入镜像：
  scripts/release-image.sh [git-ref]
手工等价步骤：
  1. cd web && NODE_OPTIONS= bun run build
  2. TAG=$(git rev-parse --short=9 HEAD)
     docker buildx build --platform linux/amd64 -f Dockerfile.dev -t openbridger:$TAG --load .
  3. 确认服务器磁盘 <70% 后：
     docker save openbridger:$TAG | gzip | ssh -o BatchMode=yes ob-prod 'gunzip | docker load'
  4. ssh ob-prod '/srv/openbridger/obctl backup'
     ssh ob-prod "/srv/openbridger/obctl deploy $TAG"
前端打进镜像，运行容器只挂载 /data。rsync web/dist 到服务器不会改变正在跑的镜像。

紧急且接受再次打挂整机的风险时才允许（emergency-only）：
  OBCTL_ALLOW_SERVER_BUILD=YES obctl build <git-ref>
EOF
    exit 1
  fi
  c_ylw "EMERGENCY: OBCTL_ALLOW_SERVER_BUILD=YES，将在 ob-prod 上 docker build / go build。2 vCPU / ~1.6GB，2026-11-10 曾因此打挂服务器。仅限紧急排障。"
  local tag="${1:-}"
  [ -n "$tag" ] || die "用法: obctl build <git-ref>   （tag/分支/sha，例如 v0.1.1 或 main）"
  cd "$REPO" || die "repo 不存在"
  hdr "Build $tag（2C4G 串行补丁，nohup 后台）"
  git fetch --tags --quiet || die "git fetch 失败"
  # 服务器 repo 为单分支克隆时,refs/remotes 与本地分支都不会随 --tags 更新;
  # 显式拉取目标 ref 并快进,否则 checkout 到过期提交(2026-10-10 实际踩到:build main 打到 9-26 旧码)
  git fetch --quiet origin "$tag" || die "git fetch $tag 失败"
  git checkout --quiet "$tag" || die "checkout $tag 失败"
  git merge --ff-only "origin/$tag" 2>/dev/null || true
  local short; short=$(git rev-parse --short HEAD)
  cp Dockerfile.dev /tmp/Dockerfile.dev.orig
  sed -i "s|^RUN go build|ENV GOFLAGS=-p=1 GOMAXPROCS=1 GOMEMLIMIT=800MiB\nRUN go build|" Dockerfile.dev
  grep -q GOFLAGS Dockerfile.dev || die "GOFLAGS 补丁未生效"
  c_ylw "开始构建 openbridger:$short（日志 $OB/build.log）"
  # 构建成功后清理 build cache，并只保留最近 3 个 openbridger 镜像（2C/1.6G 小机防内存磁盘吃紧）
  nohup sh -c "cd $REPO && OPENBRIDGER_IMAGE_TAG=$short docker compose -f $COMPOSE_FILE --env-file $ENVFILE build; code=\$?; echo \$code > $OB/build.exit; cp /tmp/Dockerfile.dev.orig $REPO/Dockerfile.dev; if [ \$code -eq 0 ]; then docker builder prune -f >/dev/null 2>&1 || true; docker images --format '{{.Repository}}:{{.Tag}} {{.ID}}' | grep '^openbridger:' | grep -v ' U ' | tail -n +4 | awk '{print \$2}' | xargs -r docker rmi >/dev/null 2>&1 || true; fi" \
    > "$OB/build.log" 2>&1 &
  echo "build pid=$! tag=$short  →  用 obctl build-status 轮询"
}

cmd_build_status() {
  if [ -f "$OB/build.exit" ]; then
    local code; code=$(cat "$OB/build.exit")
    [ "$code" = 0 ] && c_grn "BUILD OK" || c_red "BUILD FAILED (exit=$code)，tail $OB/build.log"
    rm -f "$OB/build.exit"
    docker images | grep openbridger | head -3
  else
    c_ylw "构建中…"; tail -n 3 "$OB/build.log" 2>/dev/null
  fi
}

GHCR_IMAGE="ghcr.io/randy72yt/openbridger"

# 从 GHCR 拉离机（GitHub Actions）构建的镜像并打本地 openbridger:<sha> tag，
# 之后照常 obctl deploy <sha>。生产机不再需要本地编译（2026-11-03 OOM 事故后的根治方案）。
cmd_pull() {
  local ref="${1:-}"
  [ -n "$ref" ] || die "用法: obctl pull <short-sha|分支|tag>   （GHCR 离机构建镜像，github.com/randy72yt/OpenBridger actions 产物）"
  local short="$ref"
  if ! printf '%s' "$ref" | grep -qE '^[0-9a-f]{7,40}$'; then
    (cd "$REPO" && git fetch -q origin "$ref") || die "git fetch $ref 失败"
    short=$(cd "$REPO" && git rev-parse --short FETCH_HEAD)
  fi
  [[ "$short" =~ ^[0-9a-f]{7,40}$ ]] || die "无法解析目标提交"
  lock_release
  hdr "Pull $GHCR_IMAGE:$short"
  docker pull "$GHCR_IMAGE:$short" \
    || die "拉取失败：若 GHCR 包为私有，需在 GitHub → Packages 将 openbridger 设为 public，或在服务器 docker login ghcr.io"
  local source_id existing
  source_id=$(docker image inspect --format '{{.Id}}' "$GHCR_IMAGE:$short") || die "无法读取 GHCR 镜像 ID"
  existing=$(docker image ls --no-trunc --quiet "openbridger:$short") || die "无法核实本地镜像"
  [[ -z "$existing" || "$existing" == "$source_id" ]] || die "同名发布标签已指向不同镜像"
  docker tag "$source_id" "openbridger:$short" || die "无法保存本地镜像标签"
  c_grn "已就绪 openbridger:$short → obctl deploy $short"
}

# L1 本地冒烟：容器三件套 + 本机 /api/status。deploy 以此决定是否自动回滚；
# L2（经 Cloudflare 的公网自测）只作提示，因为源站出口 IP 常被 Bot Fight 拦 403 造成假失败。
smoke_l1() {
  local v; v=$(app_version)
  [ "$v" != "unreachable" ] || return 1
  docker ps --format '{{.Names}}' | grep -qx "$APP_CONTAINER" || return 1
  docker ps --format '{{.Names}}' | grep -qx openbridger-mysql-1 || return 1
  docker ps --format '{{.Names}}' | grep -qx openbridger-redis-1 || return 1
  return 0
}

# Compose uses the canonical image name. Older builds sometimes used the
# repo-openbridger name. Resolve that alias locally before a switch.
release_image_id() {
  local tag="$1" id
  [[ "$tag" =~ ^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,127}$ ]] || return 1
  if ! id=$(docker image inspect --format '{{.Id}}' "openbridger:$tag" 2>/dev/null); then
    id=$(docker image inspect --format '{{.Id}}' "repo-openbridger:$tag" 2>/dev/null) || return 1
    docker tag "$id" "openbridger:$tag" || return 1
  fi
  [[ "$id" =~ ^sha256:[0-9a-f]{64}$ ]] || return 1
  printf '%s\n' "$id"
}

lock_release() {
  exec 9>"$OB/.deploy.lock" || die "无法打开发布锁"
  flock -n 9 || die "另一项发布或回滚正在执行"
}

switch_image() {
  local tag="$1" expected="$2" actual deadline
  actual=$(release_image_id "$tag") || return 1
  [[ "$actual" == "$expected" ]] || { c_red "目标镜像标签已变更: $tag"; return 1; }
  OBTAG="$tag" compose up -d --no-build --pull never || return 1
  deadline=$((SECONDS + 90))
  while (( SECONDS < deadline )); do
    actual=$(docker inspect --format '{{.Image}}' "$APP_CONTAINER" 2>/dev/null) || actual=""
    if [[ "$actual" == "$expected" ]] && smoke_l1; then
      if ! cmd_smoke; then
        smoke_l1 || return 1
        c_ylw "本机健康，公网探测仍需从外网核实"
      fi
      [[ "$(docker inspect --format '{{.Image}}' "$APP_CONTAINER")" == "$expected" ]]
      return $?
    fi
    sleep 2
  done
  c_red "目标 $tag 在等待期内未通过镜像 ID 和本机健康检查"
  return 1
}

cmd_deploy() {
  local tag="${1:-}" prev prev_id="" target_id running old record
  [ -n "$tag" ] || die "用法: obctl deploy <image-tag>"
  lock_release
  target_id=$(release_image_id "$tag") || die "缺少有效本地镜像: $tag"
  running=$(docker container ls -a --format '{{.Names}}') || die "无法读取现有容器"
  prev=""
  if grep -Fxq "$APP_CONTAINER" <<< "$running"; then
    prev=$(cur_tag)
    prev_id=$(release_image_id "$prev") || die "现有镜像标签不可用于回滚: $prev"
    old=$(docker inspect --format '{{.Image}}' "$APP_CONTAINER") || die "无法读取当前镜像 ID"
    [[ "$old" == "$prev_id" ]] || die "运行镜像与本地回滚标签不一致，请先核实"
    if [[ "$prev" != "$tag" ]]; then
      record=$(mktemp "$OB/.prev-release.XXXXXX") || die "无法创建回滚记录"
      printf '%s %s\n' "$prev" "$prev_id" > "$record" && mv -f "$record" "$OB/.prev-release" || die "无法保存回滚记录"
      printf '%s\n' "$prev" > "$OB/.prev-tag" || die "无法保存回滚标签"
    fi
  fi
  hdr "Deploy ${prev:-首次安装} → $tag"
  if ! switch_image "$tag" "$target_id"; then
    [[ -n "$prev" && "$prev" != "$tag" ]] || die "启动或健康检查失败，无本次切换可恢复的上一镜像"
    c_red "部署失败，正在恢复 $prev"
    switch_image "$prev" "$prev_id" || die "回滚失败，请立即 obctl diag"
    c_ylw "已确认上一镜像 $prev 正在运行且 L1 健康"
    return 1
  fi
  c_grn "DEPLOY OK ($tag, $target_id)"
}

cmd_rollback() {
  local tag="${1:-}" expected="" actual_id
  lock_release
  if [[ -z "$tag" && -f "$OB/.prev-release" ]]; then
    read -r tag expected < "$OB/.prev-release" || die "无法读取回滚记录"
    [[ "$expected" =~ ^sha256:[0-9a-f]{64}$ ]] || die "回滚记录缺少有效镜像 ID"
  elif [[ -z "$tag" ]]; then
    tag=$(cat "$OB/.prev-tag" 2>/dev/null)
  fi
  [ -n "$tag" ] || die "无回滚目标"
  actual_id=$(release_image_id "$tag") || die "缺少回滚镜像: $tag"
  [[ -z "$expected" || "$actual_id" == "$expected" ]] || die "回滚标签已指向其他镜像"
  hdr "Rollback → $tag"
  switch_image "$tag" "$actual_id" || die "回滚未通过镜像 ID 和 L1 验证，立即 obctl diag"
  c_grn "ROLLBACK OK ($tag, $actual_id)"
}

cmd_accept() {
  [ -n "${OB_API_KEY:-}" ] || die "需要 OB_API_KEY: OB_API_KEY=sk-... obctl accept"
  OB_BASE=https://openbridger.com bash "$OB/prod-acceptance.sh"
}

cmd_sql() {
  local f="${1:--}"
  hdr "SQL → openbridger"
  if [ "$f" = "-" ]; then
    docker exec -i openbridger-mysql-1 sh -c 'mysql -uroot -p"$MYSQL_ROOT_PASSWORD" --table openbridger'
  else
    [ -f "$f" ] || die "文件不存在: $f（建议本地写好 scp 上传，避免引号地狱）"
    docker exec -i openbridger-mysql-1 sh -c 'mysql -uroot -p"$MYSQL_ROOT_PASSWORD" --table openbridger' < "$f"
  fi
}

cmd_logs() {
  local target="${1:-app}" lines="${2:-100}"
  case "$target" in
    app)   docker logs --tail "$lines" "$APP_CONTAINER" 2>&1 ;;
    mysql) docker logs --tail "$lines" openbridger-mysql-1 2>&1 ;;
    redis) docker logs --tail "$lines" openbridger-redis-1 2>&1 ;;
    nginx) tail -n "$lines" /var/log/nginx/error.log ;;
    *) die "logs [app|mysql|redis|nginx] [lines]" ;;
  esac
}

cmd_alert_test() {
  hdr "Alert test email"
  python3 - <<'PY'
import json, smtplib, ssl, subprocess
from email.mime.text import MIMEText
def run(c): return subprocess.run(c, shell=True, capture_output=True, text=True).stdout.strip()
kv = dict(l.split("\t",1) for l in run("docker exec openbridger-mysql-1 sh -c 'mysql -uroot -p\"$MYSQL_ROOT_PASSWORD\" -N openbridger -e \"SELECT \\`key\\`,\\`value\\` FROM options WHERE \\`key\\` IN (\\\"SMTPServer\\\",\\\"SMTPPort\\\",\\\"SMTPAccount\\\",\\\"SMTPToken\\\",\\\"SMTPFrom\\\")\"' 2>/dev/null").splitlines() if "\t" in l)
to = open("/srv/openbridger/alert-email.txt").read().strip()
msg = MIMEText("obctl alert-test: 告警链路正常。\nTime: " + run("date -Iseconds"), "plain", "utf-8")
msg["Subject"] = "[OpenBridger TEST] alert pipeline ok"
msg["From"] = kv.get("SMTPFrom", to); msg["To"] = to
with smtplib.SMTP_SSL(kv["SMTPServer"], int(kv.get("SMTPPort",465)), context=ssl.create_default_context(), timeout=20) as s:
    s.login(kv["SMTPAccount"], kv["SMTPToken"]); s.send_message(msg)
print("sent to", to)
PY
  c_grn "测试邮件已发出，收件箱（含垃圾邮件）确认到达即链路正常"
}

cmd_restart() {
  local target="${1:-app}"
  hdr "Restart $target"
  case "$target" in
    app)   docker restart "$APP_CONTAINER" ;;
    all)   docker restart openbridger-mysql-1 openbridger-redis-1; sleep 5; docker restart "$APP_CONTAINER" ;;
    *) die "restart [app|all]（mysql/redis 单独重启: docker restart <容器>）" ;;
  esac
  sleep 10
  cmd_smoke && c_grn "RESTART OK" || die "重启后冒烟未过，立即 obctl diag"
}

cmd_help() {
  cat <<'EOF'
obctl — OpenBridger 一键运维
  status                    容器/应用版本/主机资源总览
  restart [app|all]         重启应用（all=含 MySQL/Redis），自带冒烟验证
  diag                      全量体检（status + 边缘 + 备份 + 最近错误日志）
  smoke                     L1 进程层 + L2 边缘层快速冒烟
  backup                    立即执行一次完整备份（MySQL+Redis+配置）
  backup-check              校验最新备份新鲜度（<26h）与大小
  restore <dump.sql.gz>     从备份恢复 MySQL（需 OBCTL_CONFIRM=YES）
  build <git-ref>           默认拒绝。生产机禁止 docker/go build。发版用 Mac scripts/release-image.sh。紧急排障（emergency-only）：OBCTL_ALLOW_SERVER_BUILD=YES obctl build <git-ref>
  pull <sha|分支>            从 GHCR 拉离机构建镜像（Mac 不可用时的备选；生产机零编译）
  build-status              只读查看上次构建日志（不会开始构建）
  deploy <image-tag>        切换镜像 + 冒烟，失败自动回滚
  rollback [image-tag]      回滚（默认上一次 deploy 前的 tag）
  accept                    L3 验收（需 OB_API_KEY=sk-...）
  sql <file|->              安全执行 SQL 文件或 stdin（免引号地狱）
  logs [app|mysql|redis|nginx] [lines]
  alert-test                发一封测试告警邮件验证告警链路
完整方案见 docs/openbridger/ops-handbook.md
EOF
}

if [[ "${BASH_SOURCE[0]}" != "$0" ]]; then return 0; fi

case "${1:-help}" in
  status) cmd_status ;; restart) shift; cmd_restart "$@" ;; diag) cmd_diag ;; smoke) cmd_smoke ;;
  backup) cmd_backup ;; backup-check) cmd_backup_check ;; restore) shift; cmd_restore "$@" ;;
  build) shift; cmd_build "$@" ;; build-status) cmd_build_status ;;
  pull) shift; cmd_pull "$@" ;;
  deploy) shift; cmd_deploy "$@" ;; rollback) shift; cmd_rollback "$@" ;;
  accept) cmd_accept ;; sql) shift; cmd_sql "$@" ;; logs) shift; cmd_logs "$@" ;;
  alert-test) cmd_alert_test ;; help|--help|-h) cmd_help ;;
  *) die "未知命令: $1（obctl help 查看）" ;;
esac
