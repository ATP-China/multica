# Multica 自托管生产升级手册

Web 与翻译容器共用镜像的前端发布见 [ATP Web 与翻译服务的打包和发布](README.md)。

适用于 Docker Compose 部署、PostgreSQL 数据库和本地附件目录。操作顺序是先在隔离环境用候选镜像演练，再把**同一组镜像**用于生产。维护窗口以工作台、API 和数据库迁移全部恢复为结束点。启用 ATP 翻译时，另做一次真实翻译验收。

## 1. 准备版本和部署文件

- 记录当前与目标的后端版本、Web 源码提交、前后端镜像引用、架构和镜像 ID。官方版本使用固定发布标签。ATP 版本从选定的官方基线合入 `atp/main`，记录该提交；合并 Web 镜像再记录 `cn.atp.translation.revision`。打包文件单独更新时，打包提交与应用提交可以不同。
- 在停服前取得候选镜像，并保留本机可用的旧镜像。镜像仓库可用时按 digest 拉取；只有本地构建时，可用 `docker image save` 导出、校验归档后传输，在目标主机 `docker image load`。比较源端、演练端和生产端同一架构的镜像 ID。
- 从部署入口确认 Compose 项目名、现用文件顺序、环境文件、数据库名、附件挂载源和当前反向代理路由。将新版基础 Compose、持久化覆盖和 ATP 覆盖预置到候选目录，保留旧入口可用。核对候选解析后的镜像、端口、挂载和网络。ECS 上已有持久化覆盖时必须一并加载。
- 使用合并镜像时，`frontend` 和 `translate` 都指向同一完整镜像引用，`backend` 使用配套后端镜像。翻译前缀 `/api/atp-translate/` 必须带原路径到达 Web。若站点为 Nginx，先校验配置，通过后再按窗口安排重载。[构建与路由说明](README.md)

下文假设在部署目录使用 Bash，`current`、`candidate` 是两套 Compose 命令。按现场文件替换示例，两个入口应解析为**同一个生产项目**，并使用相同的部署目录和生产环境文件。已有其他覆盖文件时按现场顺序加入。纯官方部署可省略翻译覆盖及后文的 `translate` 服务。

```bash
set -euo pipefail
umask 077
current=(./compose.sh)
: "${PROJECT:?现用 Compose 项目名}" "${RELEASE_DIR:?候选发布目录的绝对路径}"
candidate=(docker compose --project-directory "$PWD" -p "$PROJECT"
  -f "$RELEASE_DIR/docker-compose.selfhost.yml"
  -f "$RELEASE_DIR/compose.persistence.yml"
  -f "$RELEASE_DIR/compose.translation.yml")
"${current[@]}" ps
"${candidate[@]}" config --quiet
"${candidate[@]}" config --images
```

### ATP 翻译的 OpenAI 密钥

1. 通过现有秘密管理或加密传输，把翻译专用的模型配置放入部署账号控制的目录。目录权限 `0700`，文件权限 `0600`。模型地址、密钥和模型名分别使用 `LLM_BASE_URL`、`LLM_API_KEY`、`LLM_DEFAULT_MODEL`。确认网关与密钥是同一组。
2. 在同一份**候选运行时文件**加入部署环境的 `DATABASE_URL`、`DATABASE_SCHEMA` 和 `ALLOWED_ORIGINS`。预先准备好库、schema 和角色权限。保留上一版受保护的配置，供回退使用。翻译账号只需使用自己的缓存库或 schema。
3. 将 `ATP_TRANSLATION_ENV_FILE` 指向该文件在目标主机上的绝对路径，设置 `ATP_WEB_IMAGE` 后再执行候选 Compose 检查。Compose 只向 `translate` 注入模型配置。完整的 `docker compose config` 会展开密钥，发布记录使用 `config --quiet` 和 `config --images`。镜像构建参数、归档清单和工单只记录密钥版本或引用。

若模型配置与数据库配置分别交付，可在目标主机的受保护目录生成版本化运行时文件。`MODEL_ENV` 只含模型设置；`SITE_ENV` 只含目标环境的数据库与允许来源。两份都采用 Compose 的 env 文件格式。

```bash
: "${PRIVATE_DIR:?受保护配置目录的绝对路径}" "${MODEL_ENV:?模型配置文件}" "${SITE_ENV:?站点配置文件}"
install -d -m 700 "$PRIVATE_DIR"
ATP_TRANSLATION_ENV_FILE=$(mktemp "$PRIVATE_DIR/translate-XXXXXXXX")
{ cat "$MODEL_ENV"; printf '\n'; cat "$SITE_ENV"; } > "$ATP_TRANSLATION_ENV_FILE"
chmod 600 "$ATP_TRANSLATION_ENV_FILE"
export ATP_TRANSLATION_ENV_FILE
```

### 飞书收件箱通知

飞书收件箱私聊和事项建群共用一个 Bot 和工作区。为该飞书应用授权「以应用的身份发消息」（`im:message:send_as_bot`）和「获取用户 user ID」（`contact:user.employee_id:readonly`），并确认收件人在应用的可用范围内。[事项建群配置](#启用事项飞书群)

在传给 Compose `--env-file` 的文件中设置 `MULTICA_FEISHU_INBOX_NOTIFICATIONS=true`，然后重建 `backend` 容器。开关默认为 `false`。`MULTICA_APP_URL` 指定通知链接使用的工作台地址。

让两个测试账号通过飞书工作台登录。给其中一人发一条会进入收件箱的评论，确认只有该账号收到飞书私聊。若飞书发送失败，在后端日志中按 `inbox_id` 查找原因，站内通知仍可查看。

停用时将开关设为 `false`，再重建 `backend`。启用官方的同类能力前，先停用此开关。

## 2. 隔离演练

使用独立 Compose 项目、网络、端口、数据库、附件目录、翻译缓存和测试运行端。用合成账号创建任务、上传可校验的附件。测试运行端仅连接演练服务。

1. 从当前版启动，备份数据库和附件。派发一个跨越切换窗口的长任务，记录 run ID、attempt、日志序号和运行端进程。
2. 用候选镜像替换应用容器。探针从切换前开始采集，遇到连接重置仍继续采样。分别记下网页、版本接口、数据库与迁移就绪的时间。若窗口目标为 60 秒，用演练实测判断，生产数据库规模会影响迁移时间。
3. 验证同一 run、同一 attempt 完成，日志连续，原附件可下载且校验值一致。ATP 版另用普通工作区成员验证翻译标题、正文和切回原文；停掉翻译容器后登录页仍可打开，重启后翻译恢复。
4. 将升级前的备份还原到另一份独立数据库和附件目录，用旧镜像读回任务与附件。记录恢复耗时。候选启动失败、迁移未完成、任务重复执行或旧版无法读回时，先修复并重演。

## 3. 生产切换

**开始条件**：维护窗口已确认，候选镜像已在主机上，演练通过，备份盘可写且空间足够。记录 PostgreSQL、运行端和共享该数据库实例的其他服务的容器 ID 或进程启动时间。

1. 暂停新任务入口和定时派发，核对队列。对仍有任务的生产系统，优先等待完成或顺延窗口。隔离演练的任务连续性结果不能替代本次生产队列检查。

```bash
"${current[@]}" exec -T postgres sh -ec 'psql -X -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB"' <<'SQL'
SELECT status, count(*) FROM agent_task_queue
WHERE status IN ('queued', 'dispatched', 'running') GROUP BY status;
SQL
```

2. 进入维护状态，开始计时，阻止外部写入。停现用的 `frontend`、`backend`；已部署翻译时一并停 `translate`，其他能写同一业务库或附件的服务也先静默。保持 PostgreSQL、运行端及无关服务运行。

```bash
apps=(frontend backend)
current_services=$("${current[@]}" config --services)
if grep -Fxq translate <<< "$current_services"; then
  apps+=(translate)
fi
"${current[@]}" stop "${apps[@]}"
```

3. 在停写状态备份。下例的 `BACKUP_ROOT` 应为备份盘上的现存目录，`UPLOADS_DIR` 应为核实后的宿主机附件目录。同步保存现用 Compose 文件、启动入口、路由配置、镜像 ID 和密钥引用。另库的翻译缓存按其备份策略处理。

```bash
: "${BACKUP_ROOT:?备份目录}" "${UPLOADS_DIR:?已核实的附件目录}"
backup=$(mktemp -d "$BACKUP_ROOT/multica-XXXXXXXX")
"${current[@]}" exec -T postgres sh -ec 'pg_dump -Fc -U "$POSTGRES_USER" -d "$POSTGRES_DB"' > "$backup/database.dump"
"${current[@]}" exec -T postgres pg_restore --list < "$backup/database.dump" > "$backup/database.toc"
tar -czf "$backup/uploads.tgz" -C "$UPLOADS_DIR" .
(cd "$backup" && tar -tzf uploads.tgz > uploads.list && sha256sum database.dump uploads.tgz > SHA256SUMS && sha256sum -c SHA256SUMS)
```

4. 校验通过后，用候选入口启动应用。若备份失败，保持旧配置，用当前入口恢复旧应用并结束本次切换。ATP 版运行以下命令，官方版只列出 `backend frontend`。后端容器启动时自行执行迁移。

```bash
"${candidate[@]}" up -d --no-deps --pull never backend frontend translate
"${candidate[@]}" ps
```

## 4. 验收与开放写入

先从主机本地，再从实际工作台域名检查。外部入口保持维护状态时，给验收客户端保留受控访问。

| 检查 | 通过条件 |
| --- | --- |
| 工作台、API 和数据库 | `/login` 返回 200 且有登录页面；`/api/config` 的 `server_version` 与候选后端一致；`/readyz` 的 `checks.db`、`checks.migrations` 均为 `ok`。记录最后一项恢复时间。 |
| 业务数据和运行端 | 用已有账号打开原工作区、原任务和已知附件。运行端心跳恢复，队列无异常重派，共享 PostgreSQL 与无关服务的身份、启动时间符合预期。 |
| ATP 翻译 | `/api/atp-translate/healthz` 返回 `{"status":"ok"}`；普通成员翻译一条**此前未翻译过**的演示任务，标题和正文均有译文且能切回原文。新内容可检验本次 OpenAI 配置，缓存命中只能证明读缓存。若本次关闭 SSO，确认 `/auth/oidc/status` 返回 `enabled: false`。 |

通过后，把日常启动入口指向已验收的候选文件组合，再用该入口执行 `config --images` 和 `ps` 读回核对。解除维护、恢复任务派发，观察首个任务和运行端心跳。记录版本、镜像 ID、备份位置、切换时间、验收结果与回退点。

## 5. 回退与恢复

| 现场情况 | 操作 |
| --- | --- |
| 候选未启动、数据库尚未改变 | 恢复原 Compose、路由和旧镜像引用，使用原入口启动原应用，复做基础及业务验收。 |
| 只有翻译失败 | 若翻译是本次演示目标，暂缓宣布发布成功。保持工作台可用，核对翻译路由、缓存库、模型配置和配额，修复后只重建 `translate` 并用新内容重测。回退 Web 时同时恢复匹配的路由与服务配置。 |
| 已迁移或迁移状态不明 | 保持停写，停止候选应用，保留现场数据库、附件和日志。除非已在同一迁移状态验证旧版兼容，否则进入数据恢复流程。 |

**数据恢复**：先校验 `SHA256SUMS`。将 `database.dump` 用 `pg_restore --exit-on-error` 导入新建的空业务库，将 `uploads.tgz` 解至新目录并恢复应用所需属主和权限。用旧应用配置指向这对恢复副本，校验任务、附件和运行端后再开放流量。共享 PostgreSQL 实例中的其他数据库保持原状。若候选已接收新写入，先保存这些数据并确认补录或重放方案；直接恢复旧快照会丢失备份点之后的修改。

下例在原 PostgreSQL 容器中新建恢复库。为 `RESTORE_DB` 指定未使用的名称，`RESTORE_PARENT` 指向足够容纳附件的持久磁盘。先建库，名称已存在时即停止。

```bash
: "${RESTORE_DB:?新的恢复库名}" "${RESTORE_PARENT:?持久磁盘上的恢复目录}"
(cd "$backup" && sha256sum -c SHA256SUMS)
"${current[@]}" exec -T postgres sh -ec 'createdb -U "$POSTGRES_USER" "$1"' sh "$RESTORE_DB"
"${current[@]}" exec -T postgres sh -ec 'pg_restore --exit-on-error -U "$POSTGRES_USER" -d "$1"' sh "$RESTORE_DB" < "$backup/database.dump"
restored_uploads=$(mktemp -d "$RESTORE_PARENT/uploads-XXXXXXXX")
tar -xzf "$backup/uploads.tgz" -C "$restored_uploads"
```

## 启用事项飞书群

1. 在隔离环境确认飞书工作台登录应用能返回 `user_id`。为登录应用启用「获取用户 user ID」权限 `contact:user.employee_id:readonly`。
2. 在同一飞书租户选用一个已安装到目标工作区的企业自建飞书 Bot。确认它具备「创建群」权限 `im:chat:create`、读取 `user_id` 及发送群消息的权限。将安装记录的 UUID 设置为后端的 `ATP_FEISHU_GROUP_INSTALLATION_ID`。后端用 `OIDC_FEISHU_TENANT_KEY` 校验两边的租户。
3. 用两个测试账号从飞书工作台登录，再在事项右栏点击**创建飞书群**。核对群成员和事项链接。用一个仍未通过飞书登录的订阅者验证跳过提示。再次点击**打开飞书群**，核对打开的是同一个群。

若页面显示**核对飞书群**，管理员先按事项编号核对飞书群和后端日志。确认群已创建后，把该事项 `metadata` 中的 `atp.feishu_group` 从 `pending` 修复为核实过的 `chat_id`。确认未创建后，才清除该占位。数据修复时同时递增该事项的 `revision`，然后刷新事项验证。
