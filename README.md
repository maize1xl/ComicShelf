# ComicShelf

ComicShelf 是面向个人、家庭和小型团队的自托管漫画管理与在线阅读系统。后端使用 Go，数据库使用 PostgreSQL，前端使用 Vue 3，提供漫画书架、浏览器阅读、多用户授权、个人阅读记录及可选的外部集成。

[单文件部署](docker-compose.yml) · [Docker Hub](https://hub.docker.com/r/maize1xl/comicshelf) · [正式版本与更新记录](https://github.com/maize1xl/ComicShelf/releases) · [问题反馈](https://github.com/maize1xl/ComicShelf/issues)

**当前开发版 v0.15.2 · 与 v0.15.1 共用 PostgreSQL 结构版本 30。** `latest` 指向最近一次成功发布的镜像。部署前请核对 Release 中的版本和镜像摘要。项目参考 Komga 的架构思路独立开发，仍处于 v1.0 之前的开发阶段。

## v0.15.2 开发版部署与使用

升级前备份 PostgreSQL。首次启动会迁移至结构 30，回退至 v0.15.0 时需要恢复升级前的数据库。保留原数据库、密钥及容器内漫画路径，漫画挂载保持 `:ro`。

- **群晖权限** 默认使用 `10001:10001`。推荐只设置 Compose `user` 为有权读取共享目录的实际 UID 和 GID，例如 `user: "1026:100"`，删除 `PUID` 和 `PGID`。非 root 启动时，环境变量如有填写须与实际身份一致。
- **入口切换身份** 按 `docker-compose.yml` 示例同时启用 `user: "0:0"` 和 `cap_add: [SETUID, SETGID]`。从 v0.15.2 起，root 启动时未填或留空的 `PUID`、`PGID` 分别默认 `10001`。可填写 `0` 至 `2147483647` 的十进制整数，不能带前导零或空格。`PGID=0` 使用 root 组，`PUID=0` 会以 root 运行并输出警告。升级前检查旧配置，避免意外启用 root。
- **目录权限** 补充组使用 `group_add`。入口按最终身份检查 `/app/data` 写入与 `/media` 读取和遍历权限，异常时输出警告。自定义挂载及子目录请另行检查 DSM ACL。程序不会更改目录所有者或权限。
- **扫描任务 → 扫描性能与恢复** 默认快速扫描，先解析页数和基础元数据，发布书架后异步补哈希。哈希补齐前移动文件可能无法关联原记录。标准模式增量校验，深度模式重新计算哈希并逐页试读，渲染失败也会标为待复核。重复数为目录内相同非空摘要的额外副本数，建议用深度扫描核对。
- 默认并发 1 个目录，每批 32 个来源、目标 1024 MiB。哈希读取默认每进程合计 50 MiB/s，0 表示不限速。阅读降载开启时，正文请求后 20 秒内降低校验速度。目录枚举、格式解析及逐页试读不受哈希限速约束。容量含复用来源，剩余时间按来源估算。
- **暂停** 保留已存批次，重启后仍暂停。继续会重新枚举并检查变动。中断或目录离线默认等待 30 秒再试，含首次最多 3 次。取消后需手动重试。扫描状态通知面向系统管理员和有目录权限的资源管理员。
- **第三方阅读器** 可独立开关 Komga、OPDS 1.2 和 OPDS 2.0，复制地址、配置对外域名、管理用户权限及查看最近访问。共享 OPDS 页面在任一版本开启时可用。原文件下载开关仍受旧令牌入口和下载权限限制。客户端按账号、协议、User-Agent 和可选 `X-Device-ID` 归组，同款设备可能合并。注销撤销 Komga 会话，保存密码的客户端可重连。需要持续限制时禁用对应客户端或账号的第三方访问。

## v0.15.0 更新重点

- **管理漫画目录**。按目录开启实时监听或定时扫描。文件缺失时可隐藏卷册，恢复后重新关联。目录离线时保留原索引。
- **追更与补缺**。在作品详情选择版本，查看新卷提醒、缺卷和合集覆盖范围。个人追更需要确认下载。管理员可设置每日次数、容量、并发数和下载间隔。
- **识别与翻译**。管理员可在阅读器中发起整卷本地 OCR，读者可检索正文和查看译文。翻译会把识别出的文字发送至所选模型。可选外部 OCR 仅提取字母和数字，默认关闭。
- **阅读与通知**。书架标记新增和更新，阅读器可预加载下一卷。用户可按需配置微信、Telegram、企业微信应用、企业微信群机器人、Bark 或 Webhook。
- **部署与加速**。数据库、Redis 和目录映射直接填写在 Compose 文件中。静态资源和漫画正文 CDN 可独立开启，正文加速需部署边缘脚本并逐次校验访问权限。

**从旧版升级**时，请先备份数据库及 `/app/data`，将原连接信息和代理设置填入新模板，保留原项目名与存储卷。新模板直接使用 YAML 中的值。

## 功能概览

- **漫画书架**：大封面、搜索、筛选、分页、作品详情、版本与卷册管理；支持额外保存中文译名，中文优先展示，原名保留并参与搜索。
- **在线阅读**：单页、双页、连续阅读、左右阅读方向、键盘与触摸操作、全屏、自动翻页、页码跳转和跨卷阅读。默认等比适应宽度，小图可放大，长页可滚动。
- **个人中心**：继续阅读、已读卷册、收藏、书单、书签、阅读历史、近 30 天阅读活动和默认阅读偏好。记录支持单条及当前页批量删除，不删除漫画文件。
- **资源管理**：服务端目录选择器、只读扫描、异常查看、持久化扫描任务、取消与重试；每个资源目录可独立配置计划扫描。
- **用户与权限**：系统管理员、资源管理员、读者三种角色，按资源目录授权；个人头像、密码和会话管理。
- **外观**：桌面可收起侧栏、手机抽屉、深浅色主题；登录后全屏背景、自定义背景图片、透明度调整与实时预览。
- **单点登录**：标准 OIDC、外部身份映射和可选自动跳转；未配置时使用本地登录。
- **开放接口** 支持 REST API、OpenAPI、MCP 和 OPDS，个人访问令牌可限定权限与资源范围。开发分支另支持 Komga 和 OPDS 阅读器用本地账号密码直连。
- **可选 PT 模块**：多个 RSS/Torznab 站点独立配置，连接一个共用 qBittorrent 下载器，支持候选预览、下载状态和路径映射。默认关闭。
- **运维**：健康检查、运行诊断、安全审计、图片缓存管理、独立加密数据库备份与空库恢复工具。

### 源文件保护

ComicShelf 不修改、重命名、重打包、移动或删除漫画源文件。扫描和阅读只读访问源目录；元数据、账号、进度、头像和背景写入 PostgreSQL，生成的图片及缓存写入独立 `data/` 目录。Docker 配置进一步将漫画目录挂载为只读。

### 支持的格式

| 格式       | 支持范围                                                   |
| ---------- | ---------------------------------------------------------- |
| ZIP / CBZ  | 包内多级目录、自然排序、中文及日文路径处理                 |
| RAR / CBR  | RAR4、RAR5                                                 |
| 7Z / CB7   | Copy、LZMA、LZMA2；固实压缩和内存使用受限                  |
| 图片文件夹 | JPEG、PNG、WebP、GIF、AVIF、BMP                            |
| PDF        | 页面识别和渲染                                             |
| EPUB       | 基础文字与图片阅读、定位记录；不保证复杂出版物排版完全一致 |

加密包、分卷包、部分压缩算法、损坏文件和超过解码预算的文件可能无法读取。超大图受内存保护限制；支持某种格式不等于所有文件都能解码。暂不自动拆分卷内章节。

## 快速开始：Docker Compose

### 环境要求

- 支持 Compose v2 和 BuildKit 的 Docker 环境。
- PostgreSQL 17：可使用 Compose 自带数据库，也可连接外部数据库。
- 一个已经存在、容器用户可读取的漫画目录。应用默认以 UID/GID `10001:10001` 运行；请保证目录可遍历、文件可读。
- 首次初始化密钥至少 16 字节；建议使用 `openssl rand -hex 32` 生成。

使用已发布镜像和外部数据库时，只需下载 [docker-compose.yml](docker-compose.yml)。如需从源码构建，先在 Linux 或 macOS 终端获取仓库。

```bash
git clone https://github.com/maize1xl/ComicShelf.git
cd ComicShelf
```

### 漫画目录映射

直接在所用的 Compose 文件（`compose.yaml`、`compose.external.yaml` 或 `compose.image.yaml`；也可按需命名为 `docker-compose.yml`）中设置目录挂载，无需漫画路径环境变量：

```yaml
volumes:
  - media_cache:/app/data
  - type: bind
    source: /srv/comics # 改为宿主机上已存在的漫画目录
    target: /media
    read_only: true
    bind:
      create_host_path: false
```

启动后，在页面 **资源库 → 添加目录** 中选择容器内的 `/media` 或其子目录。页面只能访问已挂载进容器的目录。需要多个宿主机目录时，可复制上述 `type: bind` 挂载项，使用不同的容器目标路径（例如 `/media/library-a`、`/media/library-b`），然后分别在页面添加。保留只读挂载；修改挂载后重新执行 `docker compose up -d`（使用其他文件名时添加对应 `-f` 参数）。

### 单文件部署，直接填写 PostgreSQL 和 Redis

已有外部 PostgreSQL 时，将 [docker-compose.yml](docker-compose.yml) 下载到部署目录。直接编辑其中的 `environment` 和漫画目录 `source`，所有参数均在这一份文件中填写。模板使用已发布的 `latest` 镜像，也可将 `image` 改为指定的已发布版本。此模板不创建数据库或 Redis 服务。

- 填写 `DB_POSTGRESQL_HOST`、`DB_POSTGRESQL_PORT`、`DB_POSTGRESQL_DATABASE`、`DB_POSTGRESQL_USERNAME` 和 `DB_POSTGRESQL_PASSWORD`。主机地址应在容器内可达。密码中的 `$` 写成 `$$`。
- 首次启动填写 `COMICSHELF_SETUP_KEY`，使用至少 16 字节的随机密钥。请限制配置文件的读取权限，避免提交或分享含凭据的副本。
- 默认 `CACHE_BACKEND_TYPE: "memory"`，Redis 地址留空即可。启用外部 Redis 时，将以下两行替换到原位置。密码中的 `@`、`#`、`$` 等字符分别写成 `%40`、`%23`、`%24`。

```yaml
      CACHE_BACKEND_TYPE: "redis"
      CACHE_BACKEND_URL: "redis://:PASSWORD@redis.example.com:6379/1"
```

在配置文件所在目录执行以下命令。显式指定文件可以避免仓库中的 `compose.yaml` 被优先加载。

```bash
docker compose -f docker-compose.yml config --quiet
docker compose -f docker-compose.yml up -d
```

**旧部署升级前**，请把原来的数据库、缓存、镜像标签和代理配置填入所选 Compose 文件。新模板直接读取文件中的值，原有同名环境变量不会覆盖这些值。保留原部署目录、项目名和持久卷，避免误连空库。需要在 Git 工作区配置时，可复制为已忽略的 `docker-compose.local.yml` 并用 `-f docker-compose.local.yml` 启动。

### 方式一：源码构建，使用自带 PostgreSQL

在 `compose.yaml` 中填写 `POSTGRES_PASSWORD` 和首次启动用的 `COMICSHELF_SETUP_KEY`。保留 `&pg_user`、`&pg_database` 和 `&pg_password`，只修改锚点后的引号内容。应用会复用同一组账号、库名和密码。已有 PostgreSQL 数据卷的密码不会随模板修改而自动变更。

```bash
docker compose up -d --build
docker compose ps
docker compose logs --tail=100 comicshelf
```

浏览器打开 **http://127.0.0.1:8080/**。此方案会创建 PostgreSQL 服务、数据库持久卷 `pgdata` 和图片缓存卷 `media_cache`，数据库端口不暴露给宿主机。

### 方式二：源码构建，连接外部 PostgreSQL

首次部署时提前创建数据库和专用账号，赋予连接、建表及迁移所需权限。直接在 `compose.external.yaml` 的 `environment` 中填写数据库、缓存和初始化密钥，参数与单文件部署相同。

```bash
docker compose -f compose.external.yaml up -d --build
```

应用启动时自动执行数据库迁移，不需要手动执行 SQL。分项配置默认沿用 pgx 的 `prefer` TLS 模式；需要强制 TLS/证书验证时，可在应用进程环境（Docker 中为 `environment`）设置标准 `PGSSLMODE=verify-full` 并挂载证书，或继续使用带 TLS 选项的旧连接 URL（此时不同时设置新 DB 参数）。生产环境应按实际证书配置选择验证方式。

v0.15.0 仅支持 PostgreSQL。MySQL 支持暂缓，后续版本待定。设置 `DB_TYPE=mysql` 会导致启动失败，不会触发 PostgreSQL 数据迁移。

### 方式三：拉取 Docker Hub 镜像，连接外部 PostgreSQL

仓库提供 [compose.image.yaml](compose.image.yaml)，无需本机构建。镜像支持 Linux AMD64 和 ARM64；标签可用状态以 [GitHub Releases](https://github.com/maize1xl/ComicShelf/releases) 和 Docker Hub 为准。以下新数据库参数与 Redis 配置需使用 **v0.13.0 或更新版本**，旧版镜像不识别这些参数。

沿用 `compose.image.yaml` 的部署可直接在该文件中填写镜像 `image`、数据库、缓存、初始化密钥和漫画目录，配置与 `docker-compose.yml` 一致。

```bash
docker compose -f compose.image.yaml pull
docker compose -f compose.image.yaml up -d
docker compose -f compose.image.yaml ps
docker compose -f compose.image.yaml logs --tail=100 comicshelf
```

也可先单独拉取镜像：

```bash
docker pull maize1xl/comicshelf:latest
```

镜像标签列表：[Docker Hub · maize1xl/comicshelf](https://hub.docker.com/r/maize1xl/comicshelf/tags)。镜像仍需 PostgreSQL 和漫画目录等运行配置，完整启动请使用上面的 Compose 方式。

Docker 会根据主机架构选择 `linux/amd64` 或 `linux/arm64` 镜像。长期部署建议固定版本标签；`latest` 会随后续手动发布更新。

### 网络、路径与持久化

- 三份 Compose 文件默认仅绑定宿主机 `127.0.0.1:8080`。本机访问无需额外配置；局域网访问需按需调整端口映射。公网访问建议通过 HTTPS 反向代理。
- 宿主机漫画目录挂载到容器 **`/media`**，在页面目录选择器中选择 `/media`，不是宿主机路径。
- PostgreSQL 保存用户及业务数据；`/app/data` 保存可重建缓存；漫画源文件仍由宿主机管理。
- 不要使用 `docker compose down -v` 作为普通重启或升级方式，它会删除 Compose 管理的持久卷。
- 反向代理需要转发 `Host`、`X-Forwarded-Proto` 等头，并支持 SSE 长连接。`COMICSHELF_TRUSTED_PROXIES` 只填写实际受信任代理 IP，逗号分隔，不支持通配符/CIDR。
- 计划扫描和 PT 调度只在 ComicShelf 服务运行期间执行。

## 首次使用

1. 打开首页，填写初始化密钥，创建第一位管理员。管理员密码至少 6 个字符，最多 72 字节；建议使用高强度密码。
2. 进入 **资源库**，创建资源库并通过服务端目录选择器选择漫画目录，启动扫描。
3. 在 **扫描任务** 查看状态和异常；扫描完成后进入 **漫画书架** 搜索、查看作品并阅读。
4. 在资源目录卡片展开 **扫描设置**。每个目录可以独立启用实时监听和定时同步，升级不改变已有定时计划。监听启动、重新连接及文件变化后会合并事件并提交只读扫描。定时同步支持 15 分钟至 7 天，停机期间错过的计划只补一次。NAS 或容器挂载可能不传递文件事件，建议同时开启定时同步。扫描任务中可查看触发来源。
   扫描成功后默认隐藏缺失漫画，管理员可复核清理或设置保留时间。目录为空、离线或扫描失败时保留原索引。
5. 进入 **用户与授权** 创建账号、设置角色并分配资源范围。
6. 在 **个人中心** 管理收藏、书单、书签、历史和阅读偏好；在 **我的账号** 修改头像、密码或管理会话。
7. 在 **系统设置 → 页面背景** 上传自定义背景或调整透明度。透明度越高背景越淡，默认 65%；拖动即时预览，点击“保存背景”后持久生效，其他用户刷新后应用。

初始化完成后可从启动配置中移除 `COMICSHELF_SETUP_KEY`。升级使用原数据库时不需要重新创建管理员。

### 查看资源库扫描日志（源码修复版，v0.15.0 镜像未包含）

系统管理员可点击顶栏消息旁的 **实时日志** 查看最近 300 条事件。面板每 2 秒增量刷新，支持暂停、分类、级别及搜索。**历史与导出** 按时间范围查询 PostgreSQL 中的系统、扫描、登录、阅读、Komga、OPDS、PT、AI、OCR 和通知事件。每页 300 条，JSON 导出最近匹配的 1 万条。默认保留 14 天，可设为 1 至 90 天，启动及每小时清理。只记录路由模板、状态、内部编号和选定统计。异步写入遇到故障或过载可能丢失记录，面板显示本进程未存入数量。

在 Compose 项目目录运行 `docker compose logs --since 10m -f comicshelf`，然后在资源库发起扫描。若容器名为 `comicshelf`，也可运行 `docker logs --since 10m -f comicshelf`。用后台 **扫描任务** 中的任务编号匹配日志里的 `task_id`。手动重复提交时，`created=false` 表示沿用已有任务。

- 开始日志包含目录编号、触发方式和尝试次数。扫描期间约每 10 秒输出检查的文件数、已解析的来源数和耗时。短任务可能直接显示解析完成和最终结果。
- **资源库**和**扫描任务**卡片定期刷新进度。统计目录时显示已检查文件数，解析时按已处理来源数占总来源数的比例显示百分比，最后单独显示提交索引阶段。每个图片目录算一个来源，百分比不代表剩余时间。完成日志的 `result` 包含页数、复用数和待复核数等统计。
- 失败时查看 `note`。权限不足时检查运行用户的目录遍历和读取权限，目录不存在时检查只读挂载。未发现支持的文件时保留上次索引。扫描日志不列出漫画文件名、路径或任务租约凭据。

### 大型资源库分批扫描

快速模式将完整哈希推迟到后台。标准和深度模式会在提交前读取新来源计算哈希，可能与阅读、做种争用磁盘。服务端默认串行扫描，可设置为同时扫描 1 至 4 个目录。默认每批最多 32 个来源，按原文件体积以 1 GiB 为分批目标。超大压缩包或图片目录单独一批，单个来源内部不拆分。目录清单仍在内存中，文件极多时建议按子目录分别添加。

每批解析完成后将索引暂存到 PostgreSQL。中断重试时重新枚举目录，按路径、大小、修改时间等信息复核已保存结果。主动取消后需手动重试，未保存的批次需重新处理。只有整次扫描成功才更新书架并清理该目录的暂存数据。扫描无固定总时长限制，连续 30 分钟没有文件、来源、已保存数量或哈希读取量变化时会请求中止。索引最终提交另有 10 分钟的租约限制。

### OIDC、API、MCP 与 OPDS

- 在 **单点登录** 配置身份提供商，并按页面提供的回调地址完成身份映射。当前不按邮箱自动合并账号；自动创建账号需要显式启用。
- 在 **MCP 与开放接口** 启用所需模块，创建具有最小权限与资源范围的个人访问令牌。API、MCP 和外部写入开关默认关闭。
- REST API 前缀：`/api/v1`；MCP 入口：`/mcp`，使用 Streamable HTTP。
- 原 OPDS 1.2 入口 `/api/v1/opds` 继续接受 Bearer 或以个人令牌作为 Basic 密码。令牌方式需启用开放 API，浏览需 `library:read`，原文件下载另需 `download:read`。开发分支也接受本地账号密码，返回在线阅读目录。
- 管理配置和个人头像/背景接口不向 Bearer 令牌开放。以页面说明和实际接口权限为准。

### 用 OPDS 阅读器连接（开发分支，v0.15.0 镜像尚未包含）

在阅读器中添加网络书库，按支持的协议选择完整地址。使用 ComicShelf 本地用户名和密码，不需要创建访问令牌或开启令牌 API。Basic 凭据仅经过编码，请使用 HTTPS，反向代理需保留 `/opds` 下的路径和 `Authorization` 请求头。

| 客户端支持 | 目录地址 | 在线阅读方式 |
| --- | --- | --- |
| OPDS 1.2 Atom | `https://你的域名/opds/v1.2/catalog` | PSE 1.2，逐页加载 JPEG |
| OPDS 2.0 JSON | `https://你的域名/opds/v2/catalog` | Readium Divina 漫画清单 |

**Koharia** 选择「添加 Komga 服务器」，服务器地址填 `https://你的域名/komga`，选择账号密码并使用 ComicShelf 本地账号。无需手填 `/api`。首次配置建议只填一个可访问的地址。内外网双地址必须指向同一 ComicShelf 进程、同一账号，两者都保留 `/komga`。反向代理应转发 Authorization 请求头和 GET、PATCH、DELETE 方法。smanga 连接需要它自己的服务端接口，不能直接填写 ComicShelf 的 OPDS 地址。

可按授权目录、作品、卷册浏览，或打开全部漫画和关键词搜索。在线阅读范围同 Komga，包含图片目录。不会重新打包、移动或修改源文件。只支持下载的客户端请使用上面的旧令牌入口，账号直连不授予原文件下载权限。

网页、Komga 和 OPDS 共用单卷进度。PSE 的 `lastRead` 从 1 起算，取图页码从 0 起算。获取图片不会写入进度。支持 OPDS Progression 扩展的客户端可通过目录中的进度链接 GET 和 PUT 页码或阅读比例，旧时间戳返回 409。普通 OPDS 客户端和离线下载不会自动回传进度。

### 用 Komga 阅读器连接（开发分支，v0.15.0 镜像尚未包含）

1. 在支持自定义基础路径的阅读器中添加 **Komga** 服务器。地址填 `https://你的域名/komga`，保留 `/komga`，客户端会追加 `/api/v1` 或 `/api/v2`。反向代理需保留路径和 `Authorization` 请求头。
2. 使用 ComicShelf 现有本地用户名和密码，无需个人令牌。仅绑定外部登录、尚未设置本地密码的账号无法通过 Basic 登录。Basic 凭据只经过编码，请使用 HTTPS。仅在可信内网测试时可填 `http://群晖IP:25601/komga`。
3. 普通读者只能看到已授权目录。没有作品时先检查目录授权及扫描结果。兼容会话仅在当前进程内有效，重启后可重新登录。

本阶段支持书库、作品与卷册列表、常用搜索和分页、封面、逐页 WebP 阅读、继续阅读和单卷进度双向同步。标记未读会清除当前账号的对应卷册进度，保留阅读历史。支持图片目录、ZIP/CBZ、RAR/CBR、7Z 和 PDF 中已成功索引的漫画页。EPUB 章节仍用网页阅读器打开。

兼容范围限于阅读所需接口，未开放原文件下载、文件修改或 Komga 管理操作。客户端需支持 WebP 和基础路径，部分高级搜索条件及客户端专用扩展尚未覆盖。

### 全局搜索和作品分级

全局搜索支持中文译名、原名、别名和作者，兼容简繁及全半角。日文作品需先录入对应别名。正文语言在作品详情按版本确认。PT 关闭或没有可用来源时只查本地。PT 筛选作用于本次返回的资源，语言标签来自资源标题，不能代替正文核对。

管理员在 **系统管理 → AI 识别** 填写 OpenAI 兼容接口基础地址、模型名和 SearXNG 检索地址（需启用 JSON 响应）。开启前请确认允许向这些服务发送作品名称、作者及别名。默认关闭，识别结果默认人工复核。可单独选择检查新增作品，以及在作品名、作者和明确分级证据匹配时自动将未分级作品标为成人。分级标签本身不提供访问隔离，请继续按资源库授权。

### 补缺与合集优先
作品详情按版本分开计算从 1 到已知最高整数编号的缺卷和缺话。明确标注的连续合集按区间覆盖，番外、小数话和无编号单册不参与推断。损坏或已丢失的来源不计入可读覆盖。缺口是推断结果，不能证明出版情况。旧索引保留原分组，错误编号需在目录中复核。

追更卡片中点击「查找已有候选」可从当前启用的订阅及站点搜索记录中匹配，最多返回 100 条。点击「实时搜索补缺」会向可用的 Torznab 站点发送当前展示名，再匹配本地记录。下载前核对语言、版本、范围和来源，确认后下载完整资源。相同用户已申请的覆盖范围会从补缺候选中排除。

作品详情可选择「优先显示合集」。同一版本、同一编号类型下，只有可读合集的平均页数不低于已覆盖的可读单册均值时才建议折叠。未知页数保留原卷。页数无法证明画质或内容完整，仅改变本人作品详情列表。编辑时展示全部，随时可以恢复，不移动文件、不影响做种、进度或书签。

### 下载限制
管理员在「PT 与订阅 → 模块与下载器」设置统一规则。默认各项为 0，即不限。读者与资源管理员按账号独立核算每日申请次数、每日 MiB、并发数和最短申请间隔。系统管理员及管理员自动订阅免限。每日按北京时间零点重置，并发含待提交、已提交和状态不确定的任务。容量按申请时站点声明的完整大小计算，启用容量限制时拒绝大小未知的资源。不同用户共享同一任务时分别记账，重复申请、预览不重复计费，超限返回 429 并记入审计。

### 书架与阅读器

书架对最近 7 天内扫描入库和内容更新的作品显示角标。接近卷尾时，阅读器低优先级预取下一卷的续读页或首页。节省流量模式或 2G 网络不预取，预取不写入阅读进度。

在阅读设置中展开「正文识别与翻译」。管理员可对图片目录、漫画压缩包或 PDF 发起整卷识别，支持简繁中文、英文、日文及竖排日文。Node 运行环境使用 `cmd/media` 随附的 Tesseract 语言包，本地运行前执行 `npm ci --prefix cmd/media`。任务逐页执行，取消后保留已处理页面。有权阅读的账号可以查看原文、译文并在本卷中查找文字，检索最多返回 50 条。图片质量、竖排布局和分镜会影响文字和阅读顺序。

翻译需单独选择目标语言，并由管理员确认将各页识别文字发给 AI 设置中保存的模型，可能产生费用。分级开关独立控制分级，不会自动触发翻译。模型配置变更后需重新确认。结果按来源和媒体版本分开存储，不覆盖原图。EPUB 暂不使用图片 OCR。

### 外部 OCR（可选）

管理员在「AI 识别 → 外部 OCR」填写完整的 `/captcha/base64` 地址。启用外部 OCR、允许成人漫画调用外部 OCR 两个开关默认都关闭。总开关关闭时禁止所有外部识别。开启后，非成人作品可用，成人作品还需单独放行，未分级作品不可用。分级依赖作品元数据，请先核对。每页发送前复核权限和配置，撤销许可后不会继续发送后续页面。已发出的请求无法撤回。

管理员在阅读器中选择「外部 OCR · 仅字母数字」并确认后才提交整卷处理。服务接收逐页 JPEG 图片，可能转发至百度并产生费用，请仅使用可信服务。该接口只返回字母和数字，结果与本地正文分开保存。中文、日文和完整英文正文请继续使用本地识别。翻译授权与外部 OCR 分开管理。

### 漫画正文 CDN（默认关闭）

将仓库根目录 `page-edge.mjs` 作为模块型 Worker 部署到本站 HTTPS 域名的 `/api/v1/sources/*/pages/*` 路由，运行环境须支持 `caches.open` 和同域 `fetch` 回源。只使用受信任的边缘服务，边缘能够接触会话和漫画图片。禁止对 `/api/*` 另加共享缓存规则，保留 Cookie、ETag、If-None-Match 和自定义响应头，关闭查询串日志。随后在系统设置中打开漫画正文 CDN，保存并重新打开卷册。无需填写静态资源域名。

签名绑定会话、来源和内容版本，有效期 10 分钟。每次请求都由源站重新检查账号和资源库权限。仅在源站确认签名并返回匹配的 304 时，脚本才会使用内部缓存的 WebP。查看 `X-ComicShelf-Edge` 的 `miss` 和 `hit` 验证效果。过期后阅读器回退到普通鉴权路径，重新打开卷册获取新签名。关闭开关会使旧签名失效，`/?cdn=off` 可绕过加速。EPUB 插图、封面和下载不参与。

### 静态资源 CDN

在系统设置配置专用 HTTPS 静态域名，默认关闭。先让 CDN 回源 `/assets/`，保留跨域头和内容原样，禁止脚本二次压缩改写。版本化资源缓存一年，入口脚本与样式使用 SHA-384 完整性校验。配置错误可从 `/?cdn=off#page/settings` 回到本站资源。不要将 `/api/` 或登录页面加入 CDN 共享缓存。此配置不会代办服务商域名、证书和回源设置。

### 个人消息通知
在「消息通知 → 消息推送设置」配置个人渠道。PT 关闭后仍能接收新作品、作品更新和管理范围内的扫描异常。微信使用第三方 [Server酱 Turbo](https://sct.ftqq.com/sendkey)，绑定微信后填写 SCT 开头的 SendKey。Telegram 使用 [Bot API](https://core.telegram.org/bots/api#sendmessage)，通过 @BotFather 创建机器人，先向机器人发送 /start，再填写 Bot Token 和 Chat ID。服务器需要能通过 HTTPS 访问相应平台。保存后可点击「发送测试」，核实接收方后勾选「启用推送」并保存。

其余四种渠道也在同一面板配置。修改凭据时填写完整，全部留空可保留原有配置。

| 渠道 | 配置及接收范围 |
| --- | --- |
| 企业微信应用 | 填写 CorpID、AgentId、应用 Secret 和一个接收成员 UserID。核对应用可见范围和可信 IP，不支持全员广播。 |
| 企业微信群机器人 | 填写企业微信官方机器人 Webhook 完整地址或 Key。发送测试也会通知整个群。 |
| Bark | 填写设备密钥。默认使用 `https://api.day.app`，也可填写自建服务基础地址，自动追加 `/push`。 |
| 通用 Webhook | 填写完整接收地址，可选 Bearer 令牌。POST JSON 字段为 `source`、`event`、`title`、`message`。事件为 `test`、`library.new`、`library.update`、`scan.issue`、`follow`、`pt.download`、`pt.import.indexed` 或 `pt.import.issue`，HTTP 2xx 视为接受。 |

自建 Bark 与 Webhook 只允许公网 HTTPS 443 端口，直连且不跟随重定向。六个渠道默认关闭，可分别选择新作品、作品更新、扫描异常（限有权管理目录的用户）、追更、下载完成和入库结果。渠道只收到固定事件摘要，不包含漫画名、文件路径或 PT 凭据。仅推送新事件，不补发历史通知。PT 关闭时仅暂停追更与下载相关推送。账号停用后暂停全部推送。停用、解绑、更换凭据或更改事件选择会作废原有待发通知。限流或服务端暂时异常时最多重试两次，网络结果不明时请到站内核对。凭据加密依赖持久化的 `data/integration.key`。渠道接受请求不保证终端收到消息。

### 作品追更
管理员开启 PT 并启用 RSS 或 Torznab 订阅后，读者可在作品详情选择一个本地版本，点击「开启追更」。收藏不会自动开启追更。到「个人中心 → 我的追更」查看每部作品最近 50 条匹配、暂停、恢复或取消。取消会清除本作追更候选，保留通知、下载任务和漫画文件。

追更随订阅刷新运行，仅处理首次入库且通过订阅规则的候选，不额外轮询站点。按原名、中文名或别名匹配，按选定版本可读卷册的最高卷号和话号分别判断，合集取范围上限，番外单独比较。新订阅资源也会自动匹配已有编号间的缺口。明确语言冲突时跳过，未知语言、同名作品、合集和版本请在申请前人工核对。个人追更只提醒，管理员原有订阅规则仍可独立自动下载。

### 可选 PT 集成

管理员维护站点、订阅、规则及下载器。登录用户可以搜索并确认下载，仅查看自己申请的任务，阅读权限仍按资源库授权。订阅默认需确认，开启自动下载前请先预览规则。无法识别语言时需人工确认。

CookieCloud 默认关闭，在 **PT 管理 → CookieCloud** 中选择允许同步的 HTTPS 站点。配置变更后先保存，再测试。允许列表仅匹配相同主机，存在同步数据并不代表站点已验证登录。关闭 PT 会停止同步。

AI 密钥与 CookieCloud 配置使用独立密钥文件 `data/integration.key`。容器部署时请持久化 `/app/data`，另行安全备份密钥并限制访问。仅恢复数据库无法解密这些设置。不要将密钥文件上传到仓库。

在 **PT与订阅** 开启总开关，再配置站点订阅和 qBittorrent。每个站点的凭据、周期、启停、关键词和入库映射独立。下载器目录与 ComicShelf 读取目录不同（例如 Linux 下载器配合 Windows 服务）时，必须设置正确的路径映射。

关闭 PT 会保留配置和历史，不终止外部下载或做种，不影响普通扫描与阅读。请勿将 RSS passkey、下载器密码或访问令牌提交到仓库。

## 从源码运行

构建依赖：**Go 1.27.5**（以 `go.mod` 为准）、**Node.js 22**、npm、PostgreSQL 17。图片处理依赖 Sharp/libvips、PDF.js 和原生 canvas 模块，运行服务时仍需要 Node.js 与 `cmd/media` 依赖；Go 可执行文件并非完全脱离媒体依赖的单文件发行包。

```bash
npm ci --prefix web
npm run build --prefix web
npm ci --prefix cmd/media --include=optional
go build -tags nomsgpack -trimpath -o bin/comicshelf ./cmd/server
go build -trimpath -o bin/comicshelf-ops ./cmd/ops

export DB_TYPE=postgresql
export DB_POSTGRESQL_HOST=127.0.0.1
export DB_POSTGRESQL_PORT=5432
export DB_POSTGRESQL_DATABASE=comicshelf
export DB_POSTGRESQL_USERNAME=comicshelf
export DB_POSTGRESQL_PASSWORD='REPLACE_WITH_DATABASE_PASSWORD'
export COMICSHELF_SETUP_KEY='REPLACE_WITH_RANDOM_SETUP_KEY'
export COMICSHELF_ADDR='127.0.0.1:8080'
./bin/comicshelf
```

请在仓库根目录启动，保持 `cmd/media` 可访问。前端构建结果通过 `go:embed` 嵌入后端，所以**必须先构建前端，再编译 Go**。修改前端后也需要重新编译后端。

Windows PowerShell 使用 `.exe` 输出和 `$env:` 设置环境变量，例如：

```powershell
go build -tags nomsgpack -o bin/comicshelf.exe ./cmd/server
$env:DB_TYPE = 'postgresql'
$env:DB_POSTGRESQL_HOST = '127.0.0.1'
$env:DB_POSTGRESQL_PORT = '5432'
$env:DB_POSTGRESQL_DATABASE = 'comicshelf'
$env:DB_POSTGRESQL_USERNAME = 'comicshelf'
$env:DB_POSTGRESQL_PASSWORD = 'REPLACE_WITH_DATABASE_PASSWORD'
$env:COMICSHELF_SETUP_KEY = 'REPLACE_WITH_RANDOM_SETUP_KEY'
.\bin\comicshelf.exe
```

仓库中的 `dev.py` 是早期 Windows 本地辅助脚本，测试模式依赖未随仓库提交的本机工具目录；新环境请使用上述标准构建命令及下方测试命令。

### 启动配置

| 环境变量                     | 用途                                               |
| ---------------------------- | -------------------------------------------------- |
| `DB_TYPE` | 数据库类型，默认 `postgresql` |
| `DB_POSTGRESQL_HOST` | PostgreSQL 主机名/IP，默认 `localhost` |
| `DB_POSTGRESQL_PORT` | PostgreSQL 端口，默认 `5432` |
| `DB_POSTGRESQL_DATABASE` | 数据库名，默认 `comicshelf` |
| `DB_POSTGRESQL_USERNAME` | 用户名，默认 `comicshelf` |
| `DB_POSTGRESQL_PASSWORD` | 数据库密码，必填，不需要 URL 编码 |
| `CACHE_BACKEND_TYPE` | `memory`（默认）或 `redis` |
| `CACHE_BACKEND_URL` | Redis 模式必填，例如 `redis://:YOUR_PASSWORD@redis:6379/1`，也支持 `rediss://` TLS |
| `COMICSHELF_DATABASE_URL` | 旧部署兼容项，仅未配置新 DB 参数时使用；可保留原连接串与 TLS 选项 |
| `COMICSHELF_SETUP_KEY`       | 未初始化时必填，至少 16 字节                       |
| `COMICSHELF_ADDR`            | 源码运行默认 `127.0.0.1:8080`；容器内为 `:8080`    |
| `COMICSHELF_TRUSTED_PROXIES` | 可选，受信任反向代理 IP 列表                       |

站点名称、外观、缓存容量、权限、OIDC、API/MCP 和 PT 等日常设置通过页面保存。数据库连接和缓存后端属于启动配置，修改后需重建容器；新 DB 参数优先于旧连接 URL，避免不同来源的账号或密码混用。

### 可选 Redis 缓存

默认使用本机内存。使用外部 Redis 时，直接修改 Compose 文件 `environment` 下的两项。

```yaml
      CACHE_BACKEND_TYPE: "redis"
      CACHE_BACKEND_URL: "redis://:YOUR_PASSWORD@redis:6379/1"
```

`redis` 主机名需要能在应用所在的 Docker 网络解析；Redis URL 内的密码特殊字符需 URL 编码。Redis 作为共享图片缓存层，保留本机内存和磁盘缓存，鉴权仍由应用完成。连接失败时短超时回退并暂停重试 30 秒，不阻断阅读。Redis 图片条目最多 8 MiB、保留 24 小时，较大的图片走本机缓存；Redis 实例的总容量与淘汰策略由 Redis 管理员配置。

管理员可在运行诊断查看数据库连接池、缓存后端、命中率、Redis 状态与内存、扫描队列和媒体引擎；可手动刷新或开启每 30 秒自动刷新。Redis 实例指标与本应用指标分别标明，页面不显示密码。清理缓存只使 ComicShelf 缓存失效，不执行 `FLUSHDB`，旧 Redis 条目由 TTL 回收。

## 升级与运维

源码构建部署先获取新代码，再使用原 Compose 文件执行 `up -d --build`。镜像部署修改版本标签后执行 `pull` 和 `up -d`。保留原数据库及卷，应用启动自动增量迁移；数据库结构高于程序版本时会拒绝旧版启动，不应直接用旧程序降级。

```bash
curl -f http://127.0.0.1:8080/live
curl -f http://127.0.0.1:8080/health
./bin/comicshelf --version
./bin/comicshelf --healthcheck
```

`/live` 用于存活检查，`/health` 同时检查数据库可用性。管理员可在 **运行诊断** 查看媒体处理等组件状态。

### 数据库备份与恢复

`comicshelf-ops` 使用原生 PostgreSQL 工具导出、加密和恢复数据库，需要与数据库匹配的 `pg_dump` / `pg_restore`（已验证 PostgreSQL 17）。备份密钥为 **64 个十六进制字符**，应单独妥善保存；丢失密钥无法恢复。

```bash
export COMICSHELF_BACKUP_KEY='REPLACE_WITH_64_HEX_CHARACTERS'
# 使用已经配置的 DB_TYPE / DB_POSTGRESQL_*（或兼容的旧连接 URL），输出文件必须尚不存在。
./bin/comicshelf-ops backup --output ./comicshelf-backup.enc --pg-bin /usr/lib/postgresql/17/bin
./bin/comicshelf-ops verify --input ./comicshelf-backup.enc

# 只恢复到事先创建的独立空数据库，不覆盖正在使用的数据库。
export COMICSHELF_RESTORE_DATABASE_URL='postgres://comicshelf:URL_ENCODED_PASSWORD@127.0.0.1:5432/comicshelf_restore?sslmode=disable'
./bin/comicshelf-ops restore --input ./comicshelf-backup.enc --confirm-empty --pg-bin /usr/lib/postgresql/17/bin
```

备份包含账号、配置、阅读记录、头像和背景，不包含漫画源文件；源文件应另行备份。恢复会临时解密到系统临时目录，完成后清理；请保证足够空间及适当访问权限。`verify` 校验密钥和文件完整性，不能替代实际恢复演练。

Dockerfile 另提供 `operations` 目标：`docker build --target operations -t comicshelf-ops .`。该目标包含 PostgreSQL 17 客户端；默认应用镜像不包含备份工具。

## 测试与镜像发布

在完成前端构建及媒体依赖安装后运行：

```bash
go test ./...
go vet ./...
```

设置 `COMICSHELF_TEST_URL` 可运行 PostgreSQL 集成测试，测试会创建、删除独立 schema。**使用专用测试数据库及具备创建 schema 权限的账号，不要指向生产数据库。** 未设置时数据库集成用例会跳过。`COMICSHELF_TEST_REDIS_URL` 用于独立、可丢弃的 Redis 测试库；测试会写入缓存并切换 ComicShelf 缓存代次，不要指向正在使用的 Redis 逻辑库。CI 会创建 PostgreSQL 和 Redis 服务运行两类集成测试。

[GitHub Actions 工作流](.github/workflows/docker.yml) 对 PR 只执行测试和双架构构建。合并到 `main` 后会重新测试，当前主线提交中的新版本通过检查后自动发布。

1. 在 Docker Hub 准备 `comicshelf` 仓库与具有推送权限的访问令牌。
2. 在 GitHub 仓库 **Settings → Secrets and variables → Actions** 中添加 `DOCKERHUB_USERNAME`、`DOCKERHUB_TOKEN` 两个 Secrets。用户名是用于登录的账号，令牌不能写入源码或工作流明文。
3. 默认使用小写的 GitHub 仓库所有者作为 Docker Hub 命名空间。如需指定其他用户或组织，可设置仓库变量 `DOCKERHUB_NAMESPACE`。版本来自 `web/package.json`。
4. 推送 `main` 后，测试与双架构验证通过才会推送 `<namespace>/comicshelf:<版本>` 和 `latest`。推送成功后自动创建指向构建提交的 Git 标签和 [GitHub Release](https://github.com/maize1xl/ComicShelf/releases)，记录镜像摘要和拉取命令。带预发布后缀的版本会标为 prerelease。
5. 如需手动运行，选择 **Actions → Test and Docker image → Run workflow**，选择 `main` 并勾选 `publish`，可选填命名空间。未勾选时仅测试和构建。
6. 已有 Git 版本标签或 Docker Hub 版本镜像时只构建，不覆盖版本或 `latest`。如推送成功后同步 Release 失败，请在原运行中选择 **Re-run failed jobs** 仅重试失败任务。查询版本信息失败时停止发布。

`main` 通过分支保护管理：修改走 Pull Request，合并前需通过 `test` 和 `image` 检查并与最新主分支保持同步，解决所有评审讨论；禁止强推和删除，管理员同样遵守。单人维护不强制额外审批。

在 [Actions 运行记录](https://github.com/maize1xl/ComicShelf/actions) 中查看 `test`、`smoke` 和 `image`。`test` 校验 Compose 模板、前端、Go 服务和边缘缓存逻辑。`smoke` 分别启动 AMD64 与 ARM64 容器，检查新库初始化、健康接口、首页资源和离线 OCR 语言包加载。两种架构通过后才会进入 `image` 构建。

部署后请按实际环境验证 OIDC 登录、OPDS 客户端、PT 下载路径映射、通知投递和 CDN 回源权限。

## 目录结构

```text
cmd/server/       Go HTTP 服务、阅读器、权限、集成与测试
cmd/media/        Node.js 图片、PDF 处理程序
cmd/ops/          加密备份与空库恢复工具
internal/db/     数据访问层
internal/scanner/ 只读格式扫描与元数据识别
migrations/      PostgreSQL 增量迁移
web/             Vue 3 / TypeScript 前端
.github/workflows/ 自动测试与 Docker 镜像构建发布
```

详细设计和阶段记录见 [项目设计规范](ComicShelf-项目设计规范.md)。仓库暂未添加开源许可证；公开可见不代表已授予任意再分发或商用许可。
