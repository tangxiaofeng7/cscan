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

本地调试：在 `web` 目录运行 `node demo/console.mjs --dev`（端口 7778）。

## 旧版独立演示（仅本地）

以下介绍 `build.mjs` 构建的独立演示页，它与线上部署无关。

## 本地验证

从仓库根目录运行以下命令。已有依赖时可以跳过安装。

```sh
cd web
npm ci --include=dev --ignore-scripts --no-audit --no-fund --registry=https://registry.npmjs.org --replace-registry-host=always
node demo/build.mjs
python -m http.server 51642 --bind 127.0.0.1 --directory demo/dist
```

打开 [本地工作台](http://127.0.0.1:51642/)。可点击风险指标卡，创建示例任务并查看报告，或模拟暂停节点后返回工作台核对在线数。

构建会执行 [check.mjs](check.mjs)，核对产物清单、版本号、静态资源引用、常见网络调用和页面内容安全策略。页面使用 `connect-src 'none'`，不发起任何网络请求。

## 跟随界面更新

工作台直接导入正式前端的品牌字标、资源面板、仪表、指标卡、数字动画、趋势图和风险环图。版本号、标志和工作台中英文文案也取自仓库。其他页面使用 `demo/src` 的演示组件，正式页面改版时需要同步更新这些组件。

新增共享组件时，在 [build.mjs](build.mjs) 中登记展示组件，使用 [model.js](src/model.js) 或 [examples.js](src/examples.js) 提供本地数据。保持正式应用的入口、登录状态、API 客户端和后台服务与演示隔离。
