# Web 与翻译服务共用镜像

生产切换、备份、验收和回退按[标准升级手册](UPGRADE.md)执行。

从 Multica 仓库根目录构建。准备已包含翻译入口的 Web 基础镜像，将 `WEB_BASE` 设为其完整镜像名，将 `ATP_TRANSLATION_SRC` 设为翻译服务 checkout 的路径。翻译代码取自该仓库已提交的版本。

```sh
translation_rev=$(git -C "$ATP_TRANSLATION_SRC" rev-parse HEAD)
export ATP_WEB_IMAGE="${WEB_BASE}-tr-$(git -C "$ATP_TRANSLATION_SRC" rev-parse --short=9 "$translation_rev")"
(
set -eu
context=$(mktemp -d)
trap 'rm -rf "$context"' EXIT
git -C "$ATP_TRANSLATION_SRC" archive "$translation_rev" | tar -x -C "$context"
docker buildx build --load --platform linux/amd64 \
  --build-arg WEB_BASE="$WEB_BASE" \
  --label cn.atp.translation.revision="$translation_rev" \
  -f deploy/atp/Dockerfile.web -t "$ATP_WEB_IMAGE" "$context"
)
```

在部署主机上准备翻译容器专用的环境文件，将 `ATP_TRANSLATION_ENV_FILE` 设为它的绝对路径。限制文件读取权限。文件中设置：

- `DATABASE_URL` 指向翻译缓存库，或配合 `DATABASE_SCHEMA` 使用已创建的专用 schema。数据库角色需要在目标 schema 中建表和读写缓存。
- `LLM_BASE_URL`、`LLM_API_KEY` 和 `LLM_DEFAULT_MODEL` 指向提供翻译的模型网关和模型。
- `ALLOWED_ORIGINS` 填浏览器访问工作台的完整 origin。

把 `deploy/atp/compose.translation.yml` 追加到现有自托管 Compose 文件列表末尾，并设置 `ATP_WEB_IMAGE` 为合并镜像的完整标签。保留部署现用的持久化覆盖文件和后端镜像设置。Web 与翻译容器各自监听内部端口 3000，只有 Web 使用现有对外入口。对于后端已就绪的部署，用原 Compose 命令执行 `up -d --no-deps frontend translate`。

让站点把 `/api/atp-translate/` 连同原路径转给 Web。如果反向代理已把所有 `/api/` 请求发给后端，为翻译前缀单独指定 Web 上游，并保留 Host 和转发协议头。Web 会把请求转给 Compose 内的 `translate`。

从工作台域名访问 `/api/atp-translate/healthz` 应得到 `{"status":"ok"}`。用已有账号翻译一条任务的标题和正文，并切回原文，以验证工作区鉴权和模型网关。
