# 本机 Docker 管理台验收

本地管理员 `local-admin` 新建时使用与系统角色管理一致的 30 条页面权限，含 25 个主菜单、2 个创建入口和 3 个需要指定记录的次级页面。登录后选择左侧「全部」并展开各分组，或按 Ctrl+K 搜索入口。只读用户 `local-viewer` 仅能看到工作台和个人中心。前端、登录处理器、JWT 及角色校验使用仓库现有实现。Web 与这组 API 在非特权容器中运行，根文件系统只读。

此环境使用独立入口和显式接口清单。管理员可修改个人资料字段、外观和注册设置。标注「仅供浏览」的页面只开放本地读取，空库不会导入资产、任务、报告、字典和规则。节点页仅读缓存，日志页不连接宿主机 Docker，MCP 服务显示为关闭。未开放注册新账号、头像上传、改密、创建令牌、外部查询、发送通知、任务执行、调度及工作节点。使用 Asia/Shanghai 时区。切勿将此环境或其中的账号用于生产。

## 首次部署

在仓库根目录用 Windows 上的 PowerShell 7.4 及以上版本运行。需要本机 Docker Desktop 的 Linux amd64 引擎、Docker Compose、Git、tar、Node、Go、浏览器和本地依赖缓存。预先备好 `mongo:6`、`redis:7-alpine` 和 `nginx:alpine` 镜像。脚本通过 `git archive` 归档当前提交，使用离线 npm ci 和 Go 模块缓存构建。未提交的修改不会进入归档。

使用可信的 Windows Node.js 安装。当前锁文件支持 22.x 从 22.22.2 起、24.x 从 24.15.0 起，或 26 及以上的稳定版。部署与浏览器检查按 PATH 顺序查找首个版本信息符合要求的 `node.exe`，再核对其实际版本。部署时优先使用 `npm.cmd` 旁的 `node_modules/npm/bin/npm-cli.js`，找不到时使用所选 Node 旁的同名文件。安装和构建都由所选 Node 执行，安装时严格检查依赖的引擎要求。旧版 Node 或缺少 npm CLI 会在构建镜像前报错。仅检查 HTTP 时无需 Node。

`cscan-local-console` 和 `cscan-local-edge` 使用同一提交号的前 12 位作为版本标签。管理台构建上下文仅包含编译后的二进制和前端静态文件。入口镜像以 `nginx:alpine` 为基础，单独的构建上下文中只有同一份归档里的 [edge.conf](edge.conf)。Nginx 以用户 101 运行，根文件系统只读，使用内存中的 `/tmp` 临时目录，无需挂载 Windows 配置文件或数据卷。更新入口配置后需要提交并重新部署。

仅 Nginx 接收回环地址上的 HTTP 请求，由固定上游将请求转交给管理台。管理台和 Nginx 之间、管理台和数据库之间使用两个独立的内部网络。Nginx 不直接连接数据库。管理台可单独重启。

~~~powershell
pwsh -NoProfile -File docker/console/deploy.ps1
pwsh -NoProfile -File docker/console/check.ps1 -Menus
~~~

默认地址为 http://127.0.0.1:17859/ 。可向部署命令传入 -Port。管理员和普通用户的随机初始凭据保存在 output/cscan-console-local/private/login.json，目录仅供当前 Windows 用户访问。凭据经标准输入交给一次性初始化进程，不进入镜像。请勿分享、提交或打包整个 output 目录。重复部署保留已有账号和角色授权，不能靠重新构建镜像覆盖原有权限。

## 检查与停用

普通 check.ps1 在读取账号文件前核对两个运行中容器的镜像 ID、镜像内的完整提交号、入口权限和挂载情况，再验证登录、权限、读取、回环绑定、网络及错误响应。旧版部署清单缺少 `edgeImage` 时请先重新部署。-Menus 用两个账号检查桌面侧栏、菜单搜索、点击、刷新、越权书签跳转及手机抽屉。登录会更新测试账号的最后登录时间，系统状态检查会写入首装标记。若需完全空白的新库，在独立的 cscan-console-validation 项目上执行全部交互，再部署 cscan-console-local 项目。

~~~powershell
pwsh -NoProfile -File docker/console/deploy.ps1 -Validation
pwsh -NoProfile -File docker/console/check.ps1 -Validation -Menus -ExerciseEditors -RestartConsole
~~~

验证项目使用独立的 17860 端口、凭据目录和卷。-ExerciseEditors 只在验证项目可用。它会在两个管理员浏览器会话中验证邮箱保存与清空、默认标题和注册开关的并发保存，然后核对版本并恢复原值。恢复后保留新版本和写入时间。-RestartConsole 会重启管理台并使旧会话失效，重新登录后检查两项记录的版本与内容。

- output/cscan-console-local/deployment.json 记录部署提交和管理台、入口的镜像 ID，字段分别为 `image` 和 `edgeImage`。构建版本记录在 `buildNode` 和 `buildNpm`。
- output/cscan-console-validation/checks.json 记录独立环境的 HTTP 验收。执行浏览器检查时另有 `browserNode`。
- output/cscan-console-validation/menus/menus.json 和 browser/verify.json 记录浏览器实测。
- /healthz 返回实际提交号及 MongoDB 和 Redis 的连通状态。

~~~powershell
docker compose -f docker/console/compose.yaml ps
docker compose -f docker/console/compose.yaml stop
docker compose -f docker/console/compose.yaml start
~~~

停止与启动保留数据卷。普通部署通过健康检查后为两个镜像更新 `current` 标签，验证项目只使用提交号标签。需要回退时，先暂停写入并确认目标提交支持当前配置记录格式。在独立检出目录中使用原项目对应的凭据和端口，按目标提交的说明重新部署并检查。手动切换 `CONSOLE_TAG` 时，应选择两个镜像均已验收的同一版本，同时更新 `console` 和 `edge` 服务。手动切换不会更新部署清单。
