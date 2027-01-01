# CSCAN 纯前端演示

[在线演示](https://cscan-site.txf7.cn/) 打开后直接进入工作台。任务、资产、报告、定时计划、节点和 MCP 页面使用内存中的示例数据。新建任务只播放预设进度，完成后可预览和下载示例报告。刷新页面会重置数据，语言、主题和间距偏好保留在当前浏览器。

## Vercel 发布

项目 `cscan-site` 连接 `tangxiaofeng7/cscan`。Vercel 在收到 `main` 的推送后构建演示，成功后自动更新生产域名。首次推送须包含 `web/demo/` 和 `web/vercel.json`。

| 项目设置 | 值 |
| --- | --- |
| Root Directory | `web` |
| Include files outside the Root Directory | 开启，构建需要仓库根目录的 `VERSION` 和 `LICENSE` |
| Framework Preset | Other |
| Node.js | 24.x |
| Install Command | 由 [vercel.json](../vercel.json) 设置，使用现有 `package-lock.json` |
| Build Command | `node demo/build.mjs` |
| Output Directory | `demo/dist` |

无需后端地址、数据库或密钥。Vercel 只发布演示构建目录。普通应用仍通过 `npm run build` 输出到 `web/dist`，两个构建入口相互独立。

## 本地验证

从仓库根目录运行以下命令。已有依赖时可以跳过安装。

```sh
cd web
npm ci --include=dev --ignore-scripts --no-audit --no-fund --registry=https://registry.npmjs.org --replace-registry-host=always
node demo/build.mjs
python -m http.server 51642 --bind 127.0.0.1 --directory demo/dist
```

打开 [本地工作台](http://127.0.0.1:51642/)。可点击风险指标卡，创建示例任务并查看报告，或模拟暂停节点后返回工作台核对在线数。

构建会执行 [check.mjs](check.mjs)，核对产物清单、版本号、静态资源引用、常见网络调用和两处内容安全策略。页面和响应头均使用 `connect-src 'none'`。线上部署显示 Ready 后，在同一提交的 `web` 目录运行以下命令，检查生产域名的响应头并逐字节比对静态文件。

```sh
node demo/check.mjs https://cscan-site.txf7.cn/
```

如需回退，在 Vercel 的 Deployments 中选择上一次正常的生产部署执行回滚。修复后再恢复生产域名的自动分配。

## 跟随界面更新

工作台直接导入正式前端的品牌字标、资源面板、仪表、指标卡、数字动画、趋势图和风险环图。版本号、标志和工作台中英文文案也取自仓库。其他页面使用 `demo/src` 的演示组件，正式页面改版时需要同步更新这些组件。

新增共享组件时，在 [build.mjs](build.mjs) 中登记展示组件，使用 [model.js](src/model.js) 或 [examples.js](src/examples.js) 提供本地数据。保持正式应用的入口、登录状态、API 客户端和后台服务与演示隔离。
