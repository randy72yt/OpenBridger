#!/usr/bin/env bash
# ob-agentctl.sh — OpenBridger 合作代理子站半自动编排工具（一期 MVP -> 二期自动化底座）
# 运行位置：独立的代理宿主服务器（严禁在 2C/1.6G 的 ob-prod 主站上混跑！）
# 核心隔离：一站一独立 MySQL 库 + 专属受限 DB 账号 + 独立容器 (AGENT_SITE_MODE=true)

set -euo pipefail

BASE_DIR="${OB_AGENT_BASE_DIR:-/srv/ob-agents}"
SITES_DIR="${BASE_DIR}/sites"
BACKUPS_DIR="${BASE_DIR}/backups"
CADDY_SNIPPETS_DIR="${BASE_DIR}/caddy"
DOCKER_NET="${OB_AGENT_DOCKER_NET:-ob-agent-net}"
MYSQL_CONTAINER="${OB_AGENT_MYSQL_CONTAINER:-ob-agent-mysql}"
MYSQL_ROOT_ENV="${BASE_DIR}/mysql-root.env"
DEFAULT_IMAGE="${OB_AGENT_IMAGE:-openbridger:latest}"
DEFAULT_DOMAIN_BASE="${OB_AGENT_DOMAIN_BASE:-partner.openbridger.com}"
DEFAULT_UPSTREAM_BASE="${OB_AGENT_UPSTREAM_BASE:-https://api.openbridger.com}"

usage() {
  cat <<'EOF'
Usage:
  ob-agentctl.sh init-host
  ob-agentctl.sh create <slug> --site-name "<站名>" --wholesale-key "<sk-...>" [options]
  ob-agentctl.sh suspend <slug>
  ob-agentctl.sh resume <slug>
  ob-agentctl.sh backup [slug|all]
  ob-agentctl.sh status

Create options:
  --site-name "<名称>"         代理品牌站名称（必填）
  --wholesale-key "<sk-...>"   代理在 OpenBridger 主站生成的专属批发 API Key（必填）
  --admin-user "<用户名>"      代理站长后台登录名（默认: admin）
  --logo-url "<https://...>"   代理品牌 Logo（仅限 https PNG/JPG/WebP）
  --wechat "<微信号>"          子站展示的客服微信号
  --email "<邮箱>"             子站展示的客服邮箱
  --domain-base "<后缀>"       子域名后缀（默认: partner.openbridger.com）
  --image "<镜像:tag>"         OpenBridger 镜像（默认: openbridger:latest）
EOF
}

validate_slug() {
  local slug="$1"
  if [[ ! "$slug" =~ ^[a-z0-9]([a-z0-9-]{1,18}[a-z0-9])?$ ]] || [[ "$slug" == *"--"* ]]; then
    echo "ERROR: 非法子域名前缀 '$slug'（需 3-20 位小写字母/数字/单连字符）" >&2
    exit 1
  fi
  case "$slug" in
    www|api|docs|hub|admin|root|auth|login|oauth|pay|billing|status|mail|cdn|static|assets|partner|agent|openbridger|test|dev|staging|prod)
      echo "ERROR: '$slug' 为系统保留子域名" >&2
      exit 1
      ;;
  esac
}

sql_escape() {
  printf "%s" "$1" | sed "s/'/''/g"
}

mysql_exec() {
  # shellcheck disable=SC1090
  source "$MYSQL_ROOT_ENV"
  docker exec -i -e MYSQL_PWD="$MYSQL_ROOT_PASSWORD" "$MYSQL_CONTAINER" \
    mysql --default-character-set=utf8mb4 -uroot "$@"
}

allocate_port() {
  local port
  for port in $(seq 14001 14999); do
    if ! grep -Rqs "^PORT=${port}$" "${SITES_DIR}"/*/site.meta 2>/dev/null; then
      if ! ss -ltn "( sport = :${port} )" 2>/dev/null | grep -q ":${port}"; then
        echo "$port"
        return 0
      fi
    fi
  done
  echo "ERROR: 无可用本地端口 (14001-14999)" >&2
  exit 1
}

cmd_init_host() {
  umask 077
  mkdir -p "$SITES_DIR" "$BACKUPS_DIR" "$CADDY_SNIPPETS_DIR"

  if ! docker network inspect "$DOCKER_NET" >/dev/null 2>&1; then
    docker network create "$DOCKER_NET" >/dev/null
  fi

  if [[ ! -f "$MYSQL_ROOT_ENV" ]]; then
    local root_pw
    root_pw="$(openssl rand -hex 24)"
    printf "MYSQL_ROOT_PASSWORD=%s\n" "$root_pw" > "$MYSQL_ROOT_ENV"
    chmod 600 "$MYSQL_ROOT_ENV"
  fi

  # shellcheck disable=SC1090
  source "$MYSQL_ROOT_ENV"
  if ! docker ps -a --format '{{.Names}}' | grep -qx "$MYSQL_CONTAINER"; then
    docker run -d \
      --name "$MYSQL_CONTAINER" \
      --network "$DOCKER_NET" \
      --restart unless-stopped \
      -e MYSQL_ROOT_PASSWORD="$MYSQL_ROOT_PASSWORD" \
      -v "${BASE_DIR}/mysql-data:/var/lib/mysql" \
      mysql:8.0 \
      --character-set-server=utf8mb4 \
      --collation-server=utf8mb4_unicode_ci \
      --default-authentication-plugin=mysql_native_password >/dev/null
    echo "等待 MySQL 8.0 初始化就绪..."
    for _ in $(seq 1 30); do
      if docker exec -e MYSQL_PWD="$MYSQL_ROOT_PASSWORD" "$MYSQL_CONTAINER" mysqladmin ping -uroot --silent >/dev/null 2>&1; then
        break
      fi
      sleep 2
    done
  fi
  echo "OK: 代理宿主机底座已就绪 (${BASE_DIR})"
}

cmd_create() {
  local slug="${1:-}"
  shift || true
  [[ -n "$slug" ]] || { usage; exit 1; }
  validate_slug "$slug"

  local site_name="" wholesale_key="" admin_user="admin" logo_url="" wechat="" email=""
  local domain_base="$DEFAULT_DOMAIN_BASE" image="$DEFAULT_IMAGE"

  while [[ $# -gt 0 ]]; do
    case "$1" in
      --site-name) site_name="${2:-}"; shift 2 ;;
      --wholesale-key) wholesale_key="${2:-}"; shift 2 ;;
      --admin-user) admin_user="${2:-}"; shift 2 ;;
      --logo-url) logo_url="${2:-}"; shift 2 ;;
      --wechat) wechat="${2:-}"; shift 2 ;;
      --email) email="${2:-}"; shift 2 ;;
      --domain-base) domain_base="${2:-}"; shift 2 ;;
      --image) image="${2:-}"; shift 2 ;;
      *) echo "ERROR: 未知参数 $1" >&2; usage; exit 1 ;;
    esac
  done

  [[ -n "$site_name" && -n "$wholesale_key" ]] || {
    echo "ERROR: 必须同时提供 --site-name 与 --wholesale-key" >&2
    exit 1
  }
  if [[ ! "$admin_user" =~ ^[a-zA-Z0-9_]{3,20}$ ]] || [[ "$admin_user" == "root" ]]; then
    echo "ERROR: --admin-user 需为 3-20 位字母数字下划线，且不能为 root" >&2
    exit 1
  fi
  if [[ -n "$logo_url" ]] && [[ ! "$logo_url" =~ ^https://.+\.(png|jpg|jpeg|webp)$ ]]; then
    echo "ERROR: --logo-url 仅允许 https:// 结尾为 .png/.jpg/.jpeg/.webp 的安全图片链接" >&2
    exit 1
  fi

  local site_dir="${SITES_DIR}/${slug}"
  if [[ -d "$site_dir" ]]; then
    echo "ERROR: 站点 '${slug}' 已存在 (${site_dir})" >&2
    exit 1
  fi

  umask 077
  mkdir -p "${site_dir}/data" "${site_dir}/logs"

  local db_suffix="${slug//-/_}"
  local db_name="ob_site_${db_suffix}"
  local db_user="u_${db_suffix}"
  local db_pass session_secret crypto_secret root_pass owner_pass port fqdn
  db_pass="$(openssl rand -hex 20)"
  session_secret="$(openssl rand -hex 32)"
  crypto_secret="$(openssl rand -hex 32)"
  root_pass="$(openssl rand -base64 24 | tr -dc 'A-Za-z0-9' | head -c 20)"
  owner_pass="$(openssl rand -base64 24 | tr -dc 'A-Za-z0-9' | head -c 16)"
  port="$(allocate_port)"
  fqdn="${slug}.${domain_base}"

  mysql_exec <<SQL
CREATE DATABASE IF NOT EXISTS \`${db_name}\` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER IF NOT EXISTS '${db_user}'@'%' IDENTIFIED BY '${db_pass}';
ALTER USER '${db_user}'@'%' IDENTIFIED BY '${db_pass}';
GRANT ALL PRIVILEGES ON \`${db_name}\`.* TO '${db_user}'@'%';
FLUSH PRIVILEGES;
SQL

  cat > "${site_dir}/app.env" <<EOF
TZ=Asia/Shanghai
AGENT_SITE_MODE=true
MEMORY_CACHE_ENABLED=true
SQL_DSN=${db_user}:${db_pass}@tcp(${MYSQL_CONTAINER}:3306)/${db_name}?charset=utf8mb4&parseTime=True&loc=Local
SQL_MAX_IDLE_CONNS=5
SQL_MAX_OPEN_CONNS=25
SQL_MAX_LIFETIME=60
SESSION_SECRET=${session_secret}
CRYPTO_SECRET=${crypto_secret}
EOF

  cat > "${site_dir}/site.meta" <<EOF
SLUG=${slug}
FQDN=${fqdn}
PORT=${port}
DB_NAME=${db_name}
DB_USER=${db_user}
ADMIN_USER=${admin_user}
IMAGE=${image}
CREATED_AT=$(date +%s)
EOF

  cat > "${site_dir}/credentials.secret" <<EOF
# 平台运维最高权限账号（严禁发给代理；仅用于平台巡检与上游渠道维护）
PLATFORM_ROOT_USER=ops_root
PLATFORM_ROOT_PASS=${root_pass}
EOF
  chmod 600 "${site_dir}/app.env" "${site_dir}/site.meta" "${site_dir}/credentials.secret"

  docker run -d \
    --name "ob-agent-${slug}" \
    --network "$DOCKER_NET" \
    --restart unless-stopped \
    --memory="256m" \
    --cpus="0.5" \
    --env-file "${site_dir}/app.env" \
    -p "127.0.0.1:${port}:3000" \
    -v "${site_dir}/data:/data" \
    -v "${site_dir}/logs:/app/logs" \
    "$image" >/dev/null

  echo "等待子站容器 ob-agent-${slug} (127.0.0.1:${port}) 完成首次迁移..."
  local ready=0
  for _ in $(seq 1 30); do
    if curl -fsS "http://127.0.0.1:${port}/api/status" >/dev/null 2>&1; then
      ready=1
      break
    fi
    sleep 1
  done
  if [[ "$ready" -ne 1 ]]; then
    echo "ERROR: 子站启动超时，请检查 docker logs ob-agent-${slug}" >&2
    exit 1
  fi

  # 1) 初始化系统 Setup（创建平台运维专用 Root 账号）
  curl -fsS -X POST "http://127.0.0.1:${port}/api/setup" \
    -H "Content-Type: application/json" \
    -d "{\"username\":\"ops_root\",\"password\":\"${root_pass}\",\"confirmPassword\":\"${root_pass}\",\"SelfUseModeEnabled\":false,\"DemoSiteEnabled\":false}" >/dev/null

  # 2) 拉取上游主站当前可用模型列表并写入唯一上游 Channel + 站长账号 + 品牌配置
  local models_csv
  models_csv="$(curl -fsS "${DEFAULT_UPSTREAM_BASE}/v1/models" -H "Authorization: Bearer ${wholesale_key}" \
    | python3 -c 'import json,sys; d=json.load(sys.stdin); print(",".join(sorted({m["id"] for m in d.get("data",[]) if m.get("id")})))' 2>/dev/null || echo "gpt-4o-mini,gpt-4o,claude-sonnet-4-5")"
  [[ -n "$models_csv" ]] || models_csv="gpt-4o-mini,gpt-4o"

  local esc_site_name esc_logo esc_wechat esc_email esc_fqdn esc_key esc_models now_ts
  esc_site_name="$(sql_escape "$site_name")"
  esc_logo="$(sql_escape "$logo_url")"
  esc_wechat="$(sql_escape "$wechat")"
  esc_email="$(sql_escape "$email")"
  esc_fqdn="$(sql_escape "https://${fqdn}")"
  esc_key="$(sql_escape "$wholesale_key")"
  esc_models="$(sql_escape "$models_csv")"
  now_ts="$(date +%s)"

  # 通过子站 Root 会话创建代理站长账号（Role=10 Admin），确保密码哈希走统一安全策略
  local cookie_jar
  cookie_jar="$(mktemp)"
  local access_token
  access_token="$(curl -fsS -c "$cookie_jar" -X POST "http://127.0.0.1:${port}/api/user/login" \
    -H "Content-Type: application/json" \
    -d "{\"username\":\"ops_root\",\"password\":\"${root_pass}\"}" \
    | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d.get("data",{}).get("access_token",""))')"

  if [[ -n "$access_token" ]]; then
    curl -fsS -X POST "http://127.0.0.1:${port}/api/user/" \
      -H "Authorization: Bearer ${access_token}" \
      -H "Content-Type: application/json" \
      -d "{\"username\":\"${admin_user}\",\"password\":\"${owner_pass}\",\"display_name\":\"${admin_user}\"}" >/dev/null
    curl -fsS -X POST "http://127.0.0.1:${port}/api/option/payment_compliance" \
      -H "Authorization: Bearer ${access_token}" \
      -H "Content-Type: application/json" \
      -d '{"confirmed":true}' >/dev/null || true
  fi
  rm -f "$cookie_jar"

  mysql_exec "$db_name" <<SQL
UPDATE users SET role = 10, status = 1 WHERE username = '${admin_user}';
INSERT INTO channels (\`type\`, \`key\`, status, name, weight, created_time, base_url, models, \`group\`, priority, auto_ban)
VALUES (1, '${esc_key}', 1, 'OpenBridger Official Upstream', 1, ${now_ts}, '${DEFAULT_UPSTREAM_BASE}', '${esc_models}', 'default,vip,svip', 0, 1);

REPLACE INTO options (\`key\`, \`value\`) VALUES
  ('SystemName', '${esc_site_name}'),
  ('ServerAddress', '${esc_fqdn}'),
  ('QuotaDisplayType', 'CNY'),
  ('RegisterEnabled', 'true'),
  ('PasswordRegisterEnabled', 'true');
SQL

  if [[ -n "$logo_url" ]]; then
    mysql_exec "$db_name" -e "REPLACE INTO options (\`key\`, \`value\`) VALUES ('Logo', '${esc_logo}');"
  fi
  if [[ -n "$wechat" ]]; then
    mysql_exec "$db_name" -e "REPLACE INTO options (\`key\`, \`value\`) VALUES ('contact.wechat_id', '${esc_wechat}');"
  fi
  if [[ -n "$email" ]]; then
    mysql_exec "$db_name" -e "REPLACE INTO options (\`key\`, \`value\`) VALUES ('contact.email', '${esc_email}');"
  fi

  docker restart "ob-agent-${slug}" >/dev/null

  # 写入 Caddy 反向代理片段（若本机使用 Caddy）
  cat > "${CADDY_SNIPPETS_DIR}/${slug}.caddy" <<EOF
${fqdn} {
  encode zstd gzip
  header {
    X-Content-Type-Options "nosniff"
    X-Frame-Options "DENY"
    Referrer-Policy "strict-origin-when-cross-origin"
  }
  reverse_proxy 127.0.0.1:${port}
}
EOF
  if command -v caddy >/dev/null 2>&1 && systemctl is-active --quiet caddy; then
    systemctl reload caddy || true
  fi

  cat <<EOF
============================================================
✅ 代理子站交付完成！
------------------------------------------------------------
访问地址     : https://${fqdn}
本地反代端口 : 127.0.0.1:${port}
独立数据库   : ${db_name}
站长后台账号 : ${admin_user}
站长初始密码 : ${owner_pass}   (仅此一次显示，请发给站长首次登录后立即修改)
运维凭据文件 : ${site_dir}/credentials.secret (平台留存，勿发给代理)
============================================================
EOF
}

cmd_suspend() {
  local slug="${1:-}"
  validate_slug "$slug"
  docker stop "ob-agent-${slug}" >/dev/null
  echo "OK: 已暂停子站容器 ob-agent-${slug}"
}

cmd_resume() {
  local slug="${1:-}"
  validate_slug "$slug"
  docker start "ob-agent-${slug}" >/dev/null
  echo "OK: 已恢复子站容器 ob-agent-${slug}"
}

cmd_backup() {
  local target="${1:-all}"
  # shellcheck disable=SC1090
  source "$MYSQL_ROOT_ENV"
  local ts
  ts="$(date +%Y%m%d-%H%M%S)"
  mkdir -p "${BACKUPS_DIR}/${ts}"

  for meta in "${SITES_DIR}"/*/site.meta; do
    [[ -f "$meta" ]] || continue
    # shellcheck disable=SC1090
    source "$meta"
    if [[ "$target" != "all" && "$target" != "$SLUG" ]]; then
      continue
    fi
    docker exec -e MYSQL_PWD="$MYSQL_ROOT_PASSWORD" "$MYSQL_CONTAINER" \
      mysqldump --single-transaction --quick --default-character-set=utf8mb4 -uroot "$DB_NAME" \
      | gzip -9 > "${BACKUPS_DIR}/${ts}/${DB_NAME}.sql.gz"
    echo "OK: 已备份 ${SLUG} -> ${BACKUPS_DIR}/${ts}/${DB_NAME}.sql.gz"
  done
}

cmd_status() {
  printf "%-18s %-34s %-8s %-20s\n" "SLUG" "FQDN" "PORT" "CONTAINER_STATUS"
  for meta in "${SITES_DIR}"/*/site.meta; do
    [[ -f "$meta" ]] || continue
    # shellcheck disable=SC1090
    source "$meta"
    local st
    st="$(docker inspect -f '{{.State.Status}}' "ob-agent-${SLUG}" 2>/dev/null || echo 'missing')"
    printf "%-18s %-34s %-8s %-20s\n" "$SLUG" "https://${FQDN}" "$PORT" "$st"
  done
}

subcmd="${1:-}"
shift || true
case "$subcmd" in
  init-host) cmd_init_host "$@" ;;
  create)    cmd_create "$@" ;;
  suspend)   cmd_suspend "$@" ;;
  resume)    cmd_resume "$@" ;;
  backup)    cmd_backup "$@" ;;
  status)    cmd_status "$@" ;;
  *)         usage; exit 1 ;;
esac
