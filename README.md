中文 | [English](README_EN.md)

<div align="center">
  <img src="web/public/logo.svg" width="128" alt="CSCAN" />
</div>

<div align="center">

**CSCAN - 暴露面/攻击面扫描平台**

[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go)](https://golang.org)
[![Vue](https://img.shields.io/badge/Vue-3.4-4FC08D?style=flat-square&logo=vue.js)](https://vuejs.org)
[![Fingerprints](https://img.shields.io/badge/%E6%8C%87%E7%BA%B9-38029-orange)](#平台亮点)
[![POCs](https://img.shields.io/badge/POC-13412%2B-red)](#平台亮点)
[![License](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Version](https://img.shields.io/badge/Version-6.0-green)](VERSION)

</div>

## 平台亮点

- **38,029 条指纹**　V6.0 全新安装时导入了 7,795 个 Wappalyzer 应用指纹和 30,234 条内置自定义规则。
- 镜像集成 [Nuclei Templates](https://github.com/projectdiscovery/nuclei-templates)，实际数量随镜像构建时间和自定义模板变化。
- **分布式扫描**　支持多 Worker、优先级队列、任务分片、定时任务和断线恢复。
- **完整资产视图**　统一管理站点、域名、IP、端口、指纹、漏洞和扫描历史。
- **外部系统集成**　提供统一接入地址、工具说明、服务设置及调用记录，供外部系统和 ARTEX 按各自授权接入。

## 快速开始

[默认 Compose](docker-compose.yaml) 使用已发布的 `latest` 镜像，不会构建当前工作区。要验证本地改动，请看[本地开发与验证](#本地开发与验证)。

### 首次部署

```bash
git clone https://github.com/tangxiaofeng7/cscan.git
cd cscan
cp .env.example .env
# 按 .env.example 的说明填写 .env 中的 6 个必填项
docker compose up -d
```

打开 `https://<主机地址>:7777`，按引导注册首个账号。**首个账号会成为超级管理员**，请在开放访问前完成注册。默认部署还映射了 Web 的 3000 端口和 API 的 8888 端口，请限制访问范围。

## 截图

以下截图使用示例数据，点击图片可查看原图。

| 页面 | 截图 |
| --- | --- |
| 工作台 | [<img src=".github/screenshots/zh/dashboard.png" width="800" alt="系统资源、任务执行趋势和漏洞等级分布" />](.github/screenshots/zh/dashboard.png) |
| 攻击面管理 | [<img src=".github/screenshots/zh/inventory.png" width="800" alt="资产归属、服务数量和关联任务状态" />](.github/screenshots/zh/inventory.png) |
| 任务记录 | [<img src=".github/screenshots/zh/tasks.png" width="800" alt="任务进度、评估结论和执行时间" />](.github/screenshots/zh/tasks.png) |
| 扫描节点 | [<img src=".github/screenshots/zh/workers.png" width="800" alt="各 Worker 的运行状态、资源占用和任务数" />](.github/screenshots/zh/workers.png) |
| MCP 中心 | [<img src=".github/screenshots/zh/mcp.png" width="800" alt="外部系统接入地址、工具分组和使用权限" />](.github/screenshots/zh/mcp.png) |

## 本地开发与验证

| 环境 | 启动命令 |
| --- | --- |
| Windows PowerShell | `./dev.ps1` |
| macOS / Linux | `bash ./dev.sh` |

脚本通过 [开发环境 Compose](docker-compose.dev.yaml) 启动 MongoDB 和 Redis，在本机运行 API、Worker 和 Vite。访问 `http://localhost:7777`，日志位于 `log/`。

## License

[MIT](LICENSE)

## Star History

[![CSCAN Star 增长趋势](https://api.star-history.com/svg?repos=tangxiaofeng7/cscan&type=date&legend=top-left)](https://www.star-history.com/?repos=tangxiaofeng7%2Fcscan&type=date&legend=top-left)
