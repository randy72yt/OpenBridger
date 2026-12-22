---
name: ob-deploy
description: >-
  Release a new version of OpenBridger to production (ob-prod). Use when the
  user names a git ref / version and asks to ship, deploy, release, or 上线/发版.
  Covers the full loop: frozen backup precheck, Mac-side amd64 image build
  piped to the server, obctl deploy, verification, and rollback paths. Never
  deploy without an explicitly named ref from the user. CI runs are kept
  minimal by policy — do not push to main just to trigger builds.
---

# OpenBridger 发版闭环

## 硬规则（先读）

1. 没有用户明确给出的 git ref + 发版指令 → 只做巡检/备份/文档，禁止 deploy。
2. 密钥永不进对话/git；生产 .env 不动。
3. **尽量减少 CI 触发次数**（用户明确要求）：不在 Mac 上构建的情况下才用 CI（workflow_dispatch 手动触发；ghcr-release.yml 已无 push 触发）。不要为了构建而推送空提交。
4. 生产机 ob-prod（2 vCPU / ~1.6GB）**永不本地编译**。2026-11-10 `obctl build` 打挂服务器，只能强制重启。`obctl build` 默认拒绝；`OBCTL_ALLOW_SERVER_BUILD=YES` 仅 emergency-only。禁止 `docker build` / `go build` / `docker compose build`。`obctl build-status` 只读。

## 流程（主路径：Mac 构建 → 管道传镜像）

1. **前置检查**：`ssh ob-prod '/srv/openbridger/obctl backup-check && /srv/openbridger/obctl status'`（备份新鲜、磁盘 <70%）。
2. **确认目标代码**在运维 Mac 的检出里（Intel x86_64，Docker Desktop）。工作区干净，或显式 ref 且 HEAD 就是该提交。
3. **Mac 构建镜像并传入**（脚本不 deploy，不打印密钥；前端打进镜像，运行容器只挂载 `/data`，不要 rsync `web/dist`）：
   ```bash
   scripts/release-image.sh <git-ref>
   ```
   等价手工步骤：`cd web && NODE_OPTIONS= bun run build`；`TAG=$(git rev-parse --short=9 HEAD)`；`docker buildx build --platform linux/amd64 -f Dockerfile.dev -t openbridger:$TAG --load .`；磁盘 <70% 后 `docker save openbridger:$TAG | gzip | ssh -o BatchMode=yes ob-prod 'gunzip | docker load'`。
4. **冻结备份**（镜像 load 成功之后、切换之前）：`ssh ob-prod '/srv/openbridger/obctl backup'`。
5. **部署**：`ssh ob-prod "/srv/openbridger/obctl deploy $TAG"`，tag 用脚本打印的那一个。L1 本地冒烟失败才自动回滚；L2（经 CF 公网自测）失败只是假失败告警，**不要**据此回滚。
6. **Schema 迁移验证（强制，不可跳过）**：`ssh ob-prod '/srv/openbridger/obctl schema-check'`。
   - 检查 2026-11 三库兼容修复的 5 处列变更（4× char→varchar + subscription_plans.enabled 去 default）是否已由新镜像的 AutoMigrate 完成。
   - **PASS 才算发版完成**；FAIL 时看 `obctl logs app 200 | grep -i migrate` 排查 AutoMigrate 报错，未解决前不得执行后续步骤，必要时 `obctl rollback`。
   - 该命令 FAIL 退出非零，可直接串进自动化。全绿后此项从发版清单移除（约 2026-12 之后可删）。
7. **外网与日志验证**：本机 curl 三域名（`openbridger.com` / `api.openbridger.com/api/status` / `docs.openbridger.com`）`GET` 及 `/api/status` `HEAD` 均 200；`docker inspect repo-openbridger-1` 确认镜像 tag 与 healthy；`obctl logs app 60` 确认启动与近况无异常报错。
8. **当次整理干净（必做，禁止留尾巴）**：
   - **代码远端同步**：将已上线提交 `git push origin main`（当前仓库 push 不触发镜像构建 CI），确保远端与线上镜像一致。
   - **镜像与临时文件收敛**：生产机 `openbridger:*` 旧镜像清理至只留最近 **3** 个；清理本机中间构建 tag 与 `scratch/`、`/tmp` 临时文件。
   - **异地备份闭环**：将步骤 4 的最新冻结备份 `rsync -aL` 拉回 Mac `~/backups/openbridger/`（`latest-mysql.sql.gz` 与 `latest-config.tar.gz`）。
   - **关联变更闭环**：若涉及渠道/策略切换，当次同步迁完 `model_price_policies`、`upstream_model_offers`、渠道自动同步开关与黑名单、`SupplierScope` 核验及上游旧 Key 停用，不留半截状态。
9. **回滚**（异常时）：`ssh ob-prod '/srv/openbridger/obctl rollback'`。

## 备选：CI 构建（仅 Mac 不可用时，手动触发）

GitHub → Actions → Release image to GHCR → Run workflow（或 `gh workflow run ghcr-release.yml -R randy72yt/OpenBridger`）→ 产物 `ghcr.io/randy72yt/openbridger:<短sha>`（**私有包**，fork 仓库无法改 public）→ 服务器需先 `docker login ghcr.io`（read:packages token）→ `obctl pull <短sha>` → deploy。

## 完成后

汇报：结论 → 已执行 → 验证结果（三域名状态码 + **schema-check 结果**）→ 下一步。必要时更新 `~/Downloads/OpenBridger-AI-交接包.md` 的镜像基线。
