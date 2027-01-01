[中文](README.md) | English

<div align="center">
  <img src="web/public/logo.svg" width="128" alt="CSCAN" />
</div>

<div align="center">

**CSCAN - Exposure and Attack Surface Scanning Platform**

[![Go](https://img.shields.io/badge/Go-1.27-00ADD8?style=flat-square&logo=go)](https://golang.org)
[![Vue](https://img.shields.io/badge/Vue-3.4-4FC08D?style=flat-square&logo=vue.js)](https://vuejs.org)
[![Fingerprints](https://img.shields.io/badge/Fingerprints-38029-orange)](#highlights)
[![POCs](https://img.shields.io/badge/POCs-13412%2B-red)](#highlights)
[![License](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)
[![Version](https://img.shields.io/badge/Version-6.0-green)](VERSION)

</div>

## Highlights

- **38,029 fingerprints** — A fresh V6.0 installation imported 7,795 Wappalyzer application fingerprints and 30,234 built-in custom rules.
- CSCAN images include [Nuclei Templates](https://github.com/projectdiscovery/nuclei-templates). The total depends on when the image was built and which custom templates you use.
- **Distributed scanning** — Split tasks across multiple workers, prioritize queued tasks, schedule scans, and resume work after a connection drops.
- **Unified asset view** — Manage websites, domains, IP addresses, ports, fingerprints, vulnerabilities, and scan history in one place.
- **External integrations** — ARTEX and other systems connect through a shared endpoint, each with its own permissions. The MCP Center lists available tools, service settings, and request logs.

## Quick start

The [default Compose file](docker-compose.yaml) uses published `latest` images. It does not build images from your working tree. To test local changes, see [Local development and verification](#local-development-and-verification).

### First deployment

```bash
git clone https://github.com/tangxiaofeng7/cscan.git
cd cscan
cp .env.example .env
# Fill in the six required settings in .env as described in .env.example
docker compose up -d
```

Open `https://<host>:7777` and follow the prompts to register the first account. **The first account becomes the super administrator.** Complete registration before granting access to others. The default deployment also exposes port `3000` for the web interface and port `8888` for the API. Restrict access to both ports.

## Screenshots

These screenshots use sample data. Click an image to view it at full size.

| Page | Screenshot |
| --- | --- |
| Dashboard | [<img src=".github/screenshots/en/dashboard.png" width="800" alt="System resources, task trends, and vulnerabilities by severity" />](.github/screenshots/en/dashboard.png) |
| Attack Surface<br>Management | [<img src=".github/screenshots/en/inventory.png" width="800" alt="Asset ownership, service counts, and linked task status" />](.github/screenshots/en/inventory.png) |
| Task records | [<img src=".github/screenshots/en/tasks.png" width="800" alt="Task progress, assessment results, and execution times" />](.github/screenshots/en/tasks.png) |
| Scan Nodes | [<img src=".github/screenshots/en/workers.png" width="800" alt="Worker status, resource usage, and task counts" />](.github/screenshots/en/workers.png) |
| MCP Center | [<img src=".github/screenshots/en/mcp.png" width="800" alt="Integration endpoint, tool groups, and access requirements" />](.github/screenshots/en/mcp.png) |

## Local development and verification

| Environment | Start command |
| --- | --- |
| Windows PowerShell | `./dev.ps1` |
| macOS / Linux | `bash ./dev.sh` |

The scripts start MongoDB and Redis using the [development Compose file](docker-compose.dev.yaml) and run the API, worker, and Vite on your machine. Open `http://localhost:7777` in your browser. Logs are in `log/`.

## License

[MIT](LICENSE)

## Star History

[![CSCAN GitHub star history](https://api.star-history.com/svg?repos=tangxiaofeng7/cscan&type=date&legend=top-left)](https://www.star-history.com/?repos=tangxiaofeng7%2Fcscan&type=date&legend=top-left)
