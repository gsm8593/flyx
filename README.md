# FlyX

[gsm8593/flyx](https://github.com/gsm8593/flyx) 是 FlyX 的独立维护版本。保留上游署名及许可证，见 [NOTICE](NOTICE) 和 [LICENSE](LICENSE)。此提交仅提供源码，不包含生产数据库、历史录制演示或预生成镜像。

## 从源码启动面板

需要 Docker Compose v2。以下以全新 Linux 主机、SQLite、仅本机访问为例。先在仓库根目录构建镜像：

```bash
docker build -f go-backend/Dockerfile -t ghcr.io/gsm8593/flyx-panel-backend:local .
docker build -t ghcr.io/gsm8593/flyx-panel-frontend:local vite-frontend
```

在新的独立部署目录中保存配置，不要把仓库或其他私有文件挂载到面板中：

```bash
(
  set -eu
  umask 077
  mkdir flyx-local
  cp docker-compose-v4.yml flyx-local/docker-compose.yml
  cd flyx-local
  openssl rand -hex 24 > .initial-admin-password
  printf 'FLYX_VERSION=local\nJWT_SECRET=%s\nFRONTEND_PORT=127.0.0.1:6366\nBACKEND_PORT=127.0.0.1:6365\nPANEL_BACKEND_CONTAINER=flyx-local-backend\nPANEL_FRONTEND_CONTAINER=flyx-local-frontend\nFLYX_SQLITE_VOLUME=flyx-local-sqlite\nFLYX_NETWORK=flyx-local-net\n' "$(openssl rand -hex 32)" > .env
  docker compose up -d --pull never backend frontend
)
```

访问 `http://127.0.0.1:6366`，使用 `admin` 和 `flyx-local/.initial-admin-password` 中的值登录，改密后移除密码文件。已有管理员不会被重置。面板挂载 Docker socket，具有宿主机管理权限；仅在可信主机使用。启用外部访问前请配置 HTTPS 和访问控制。

## 安装和更新

发布源为 [GitHub Releases](https://github.com/gsm8593/flyx/releases) 和 `ghcr.io/gsm8593/`。只有目标版本的安装脚本、校验文件、Agent 和镜像均已发布后，在线安装和更新才可用。推送 main 仅运行 CI；版本标签或在 main 手动运行发布工作流才会尝试发布。更新前备份数据库及部署目录，镜像回滚不等同于数据库恢复。
