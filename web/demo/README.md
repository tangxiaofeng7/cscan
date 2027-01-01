# CSCAN 演示环境

线上演示（Vercel 项目 `cscan-site`）部署的是**正式控制台**（`web/src`），由 [console.mjs](console.mjs) 复用正式的 `vite.config.js` 构建到 `web/dist`。构建时一个 Vite 插件把 [server/](server/) 注入为浏览器内的后端：`src/api/request.js` 的 axios adapter 被替换为 `demo/server/index.js`，`window.fetch` 对 `/api/v1/` 的调用走同一张路由表。正式前端源码不做任何修改，部署产物是纯静态文件，不需要也不连接后端。

- 任意用户名和密码均可登录。登录身份固定为管理员（`role: admin`、`isAdmin: true`），用户名编码在 token 中，刷新后保持登录。
- [server/seed.js](server/seed.js) 是唯一的演示数据源：8 个节点、36 个资产目标、28 个任务、1286 条漏洞、7 个定时计划等。工作台、列表和详情的数字都从这份数据推导，满足前端的校验不变量。
- 运行中的任务按真实时钟推进进度，`/task/logs` 按进度合成日志。用户新建、启动、暂停、归档等变更写入 `sessionStorage`，刷新不丢失，关闭标签页后恢复初始数据。
- 响应形状对照 `api/internal/types/types.go` 与各页面的严格校验（24 位十六进制 id 和 revision、掩码密钥等）。

| 项目设置 | 值 |
| --- | --- |
| Root Directory | `web` |
| Include files outside the Root Directory | 开启，构建需要仓库根目录的 `VERSION` |
| Framework Preset | Other |
| Node.js | 24.x |
| Install Command | 由 [vercel.json](../vercel.json) 设置，使用现有 `package-lock.json` |
| Build Command | `node demo/console.mjs` |
| Output Directory | `dist` |

[vercel.json](../vercel.json) 为 history 路由提供 `index.html` 回退，CSP 设置 `connect-src 'none'`，因此演示环境在浏览器层面无法访问任何后端；`/api/` 与 `/static/` 仍保留 502 规则作为兜底。

## 本地调试

在 `web` 目录运行以下命令。已有依赖时可以跳过安装。

```sh
npm ci --include=dev --ignore-scripts --no-audit --no-fund --registry=https://registry.npmjs.org --replace-registry-host=always
node demo/console.mjs --dev
```

打开 <http://localhost:7778/>，任意账号密码登录。去掉 `--dev` 则与 Vercel 相同，构建生产产物到 `web/dist`。

## 目录

| 文件 | 作用 |
| --- | --- |
| [console.mjs](console.mjs) | 加载正式 `vite.config.js`，追加注入插件；`--dev` 启动开发服务器 |
| [server/index.js](server/index.js) | axios adapter、`window.fetch` 补丁、统一分发与鉴权守卫 |
| [server/routes/](server/) | 按领域划分的接口：认证、任务与定时计划、资产与漏洞与报告、配置页与工作台 |
| [server/state.js](server/state.js) | 内存数据库、任务按时间推进、日志合成、统计推导、会话持久化 |
| [server/seed.js](server/seed.js) | 演示数据源，改数据只改这里 |
| [server/util.js](server/util.js) | 24 位十六进制 id、分页、时间格式、响应包裹 |
| [server/shims/tech.js](server/shims/tech.js) | 技术栈图标地址返回空串，避免 `<img>` 请求后端 |

新增页面或接口时，在对应的 `routes/*.js` 补处理器；未匹配的路径会在控制台输出 `[cscan-demo] no handler for`，并返回 `{ code: 0 }` 兜底。
