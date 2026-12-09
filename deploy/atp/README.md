# ATP Web 与翻译服务的打包和发布

本页适用于 Web 与翻译容器共用镜像的发布。后端和数据库升级见[标准升级手册](UPGRADE.md)。

## 打包

在装有 Docker Buildx 的构建机上，从 Multica 仓库根目录运行。设置翻译服务 checkout 的路径，并指定两份源码的提交和产物目录。产物目录的父目录须已存在，脚本会创建产物目录并构建 `linux/amd64` 镜像。

```sh
export ATP_TRANSLATION_SRC=/path/to/translation-checkout
deploy/atp/build-web.sh "$MULTICA_REV" "$TRANSLATION_REV" "$BUNDLE_DIR"
```

产物目录包含镜像归档 `web.tar.gz`、记录标签和镜像 ID 的 `IMAGE`，以及 `SHA256SUMS`。隔离演练与生产使用同一份产物。Docker Hub 不可用时，可用 `ATP_NODE_IMAGE` 指定同一 Node 基础镜像在可信镜像源中的完整摘要引用。先核对摘要，再构建。

## 同步官方稳定版并打包

在构建机上准备一个专用 Git checkout，将公司 fork 配置为 `origin`，将官方仓库配置为 `upstream`。检出 `main`，设置 Git 提交身份，并确认构建账号能推送 `origin/atp/main`。指定已审批的翻译服务提交。构建机需要 Git、Docker Buildx、`shasum` 和已登录的 `gh`，用 `gh` 查询官方 Release。

```sh
export ATP_RELEASE_REPO=/path/to/build-checkout
export ATP_RELEASE_DIR=/path/to/private-artifacts
export ATP_TRANSLATION_SRC=/path/to/translation-checkout
export ATP_TRANSLATION_REF='approved-translation-commit'
bash deploy/atp/sync-release.sh
```

脚本读取官方最新稳定 Release，快进专用 checkout 的 `main`，再从 `origin/atp/main` 创建临时合并候选。发生冲突时，脚本以状态码 3 退出，并列出冲突文件。检查和镜像构建都通过后，脚本推送候选提交，将后端和 Web 镜像归档写入 `ATP_RELEASE_DIR` 下的版本子目录。同版本已有完整记录时跳过。用 `shasum -a 256 -c SHA256SUMS` 校验归档。

Multica 可以定时调用该脚本。将归档目录放在构建账号控制的持久存储内。需要手动切换线上时，使用下文的 Web 切换入口或[标准升级手册](UPGRADE.md)。

## 部署准备

在部署主机上准备翻译容器专用的环境文件，将 `ATP_TRANSLATION_ENV_FILE` 设为它的绝对路径。限制文件读取权限。文件中设置：

- `DATABASE_URL` 指向翻译缓存库，或配合 `DATABASE_SCHEMA` 使用已创建的专用 schema。数据库角色需要在目标 schema 中建表和读写缓存。
- `LLM_BASE_URL`、`LLM_API_KEY` 和 `LLM_DEFAULT_MODEL` 指向提供翻译的模型网关和模型。
- `ALLOWED_ORIGINS` 填浏览器访问工作台的完整 origin。

首次接入时，把 `deploy/atp/compose.translation.yml` 追加到现有自托管 Compose 文件列表末尾，并将 `ATP_WEB_IMAGE` 设为合并镜像的完整标签。用现有的持久化覆盖文件和后端镜像启动部署。Web 与翻译容器各自在内部监听端口 3000，Web 使用现有对外入口。

让站点把 `/api/atp-translate/` 连同原路径转给 Web。如果反向代理已把所有 `/api/` 请求发给后端，为翻译前缀单独指定 Web 上游，并保留 Host 和转发协议头。Web 会把请求转给 Compose 内的 `translate`。

## 演练与发布

在隔离环境执行一次切换，用合成数据在浏览器检查聊天原文和任务翻译。演练通过后，把同一份产物和 `release-web.sh` 复制到生产主机。从现用 `compose.sh` 所在的部署目录显式执行发布。

```sh
cd "$DEPLOY_DIR"
bash "$RELEASE_SCRIPT" "$BUNDLE_DIR" "$WEB_ORIGIN"
```

`WEB_ORIGIN` 是访问工作台的完整来源地址，包含协议及所需端口。部署主机需要 Docker Compose、`curl`、Python 3 和 `flock`。现用 `compose.sh` 中应有一处当前合并镜像的完整标签，并按同一个 Compose 项目管理 `frontend`、`translate`、`backend` 和 `postgres`。

脚本校验归档和镜像，备份 Compose 入口，再替换 Web 和翻译容器。登录页、本机与对外翻译健康检查和后端就绪通过后，脚本更新日常启动入口。切换失败会尝试恢复旧镜像并检查恢复结果。发布记录和旧入口保存在部署目录的 `backups/atp-web-*`。
