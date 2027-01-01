// Deterministic demo dataset. Every page derives its numbers from this file so the
// dashboard, lists and detail pages tell one consistent story. Targets use the
// documentation ranges (192.0.2.0/24, 198.51.100.0/24, *.example.com) on purpose.

const MIN = 60000
const HOUR = 60 * MIN
const DAY = 24 * HOUR

export const ORG = { id: '6a5e2c0d4f0a1b2c3d4e5f60', name: '演示企业安全部', nameEn: 'Demo Security Department' }

// ---------------------------------------------------------------------------
// Workers
// ---------------------------------------------------------------------------
//            name       ip              cpu  mem  disk  done active limit online tools
const WORKER_SEEDS = [
  ['worker-01', '192.0.2.11', 36, 52, 44, 126, 3, 8, true],
  ['worker-02', '192.0.2.12', 18, 41, 37, 97, 2, 6, true],
  ['worker-03', '192.0.2.13', 64, 72, 58, 211, 5, 8, true],
  ['worker-04', '192.0.2.14', 48, 64, 36, 164, 4, 8, true],
  ['worker-05', '192.0.2.15', 26, 29, 52, 106, 2, 6, true],
  ['worker-06', '192.0.2.16', 55, 46, 31, 193, 5, 8, true],
  ['worker-07', '192.0.2.17', 31, 42, 45, 113, 3, 8, true],
  ['worker-08', '192.0.2.18', 0, 0, 61, 98, 0, 6, false]
]
export const TOOL_NAMES = ['nuclei', 'subfinder', 'httpx', 'naabu', 'katana', 'dnsx', 'cdncheck', 'uncover']

export const workers = WORKER_SEEDS.map(([name, ip, cpu, mem, disk, done, active, limit, online], i) => ({
  name,
  ip,
  cpuLoad: online ? cpu : 0,
  memUsed: online ? mem : 0,
  diskUsed: disk,
  taskCount: done,
  runningCount: online ? active : 0,
  concurrency: limit,
  status: online ? 'online' : 'offline',
  healthStatus: !online ? '' : cpu >= 60 || mem >= 70 ? 'overloaded' : cpu >= 45 || mem >= 60 ? 'warning' : 'healthy',
  updateTime: Date.now() - i * 900,
  tools: Object.fromEntries(TOOL_NAMES.map((tool, j) => [tool, !(online === false) && !(i === 4 && j === 6)])),
  cores: 8,
  memoryTotal: 16,
  memoryUsed: online ? Math.round(mem * 1.6) / 10 : 0,
  diskTotal: 200,
  diskFree: (100 - disk) * 2,
  uptimeSeconds: 21 * DAY / 1000 + 10 * 3600 - i * 3600
}))

// ---------------------------------------------------------------------------
// Asset targets
// ---------------------------------------------------------------------------
// [type, value, memo, labels, colorTag, scanStatus, exposure counts: sub, ip, port, site, app, dir, js, risk: high, total]
export const TARGET_SEEDS = [
  ['domain', 'portal.example.com', '客户门户（生产）', ['生产环境', '互联网'], '#f56c6c', 'completed', [64, 18, 96, 42, 37, 860, 214, 9, 41]],
  ['domain', 'api.example.com', '开放 API 网关', ['生产环境', '互联网'], '#f56c6c', 'completed', [12, 6, 38, 14, 11, 172, 48, 6, 23]],
  ['domain', 'console.example.com', '运维控制台', ['生产环境', '内网'], '#e6a23c', 'completed', [8, 4, 22, 9, 8, 96, 31, 3, 12]],
  ['domain', 'gitlab.example.com', '代码托管平台', ['研发', '内网'], '#e6a23c', 'completed', [6, 3, 19, 7, 6, 84, 27, 4, 15]],
  ['domain', 'docs.example.com', '文档站点', ['对外', '互联网'], '#409eff', 'completed', [4, 2, 9, 5, 4, 41, 12, 0, 3]],
  ['domain', 'shop.example.com', '电商平台前端', ['生产环境', '互联网'], '#f56c6c', 'completed', [58, 21, 88, 39, 33, 790, 206, 7, 36]],
  ['domain', 'pay.example.com', '支付回调服务', ['生产环境', '互联网', '核心'], '#f56c6c', 'completed', [9, 4, 16, 8, 7, 52, 19, 5, 18]],
  ['domain', 'staging.example.com', '预发布环境', ['预发', '内网'], '#909399', 'completed', [22, 9, 44, 17, 14, 310, 88, 3, 14]],
  ['domain', 'qa.example.com', '测试环境入口', ['测试', '内网'], '#909399', 'in_progress', [17, 7, 31, 12, 10, 205, 61, 2, 9]],
  ['domain', 'oa.example.com', '办公自动化系统', ['办公', '内网'], '#409eff', 'completed', [5, 2, 14, 6, 5, 38, 11, 1, 6]],
  ['domain', 'vpn.example.com', 'SSL VPN 入口', ['基础设施', '互联网'], '#f56c6c', 'completed', [2, 2, 6, 3, 3, 8, 2, 2, 7]],
  ['domain', 'mail.example.com', '邮件服务', ['基础设施', '互联网'], '#e6a23c', 'completed', [3, 2, 7, 2, 2, 6, 1, 1, 4]],
  ['domain', 'monitor.example.com', '监控与告警平台', ['基础设施', '内网'], '#409eff', 'completed', [4, 2, 12, 5, 5, 29, 9, 1, 5]],
  ['domain', 'sso.example.com', '统一身份认证', ['基础设施', '内网', '核心'], '#f56c6c', 'completed', [6, 3, 11, 6, 5, 24, 8, 2, 9]],
  ['domain', 'cdn.example.com', '静态资源分发', ['基础设施', '互联网'], '#909399', 'completed', [1, 1, 4, 2, 2, 3, 1, 0, 1]],
  ['domain', 'partner.example.com', '供应商协同平台', ['对外', '互联网'], '#e6a23c', 'partial', [19, 8, 36, 15, 12, 244, 70, 4, 19]],
  ['domain', 'dev.example.com', '研发联调环境', ['研发', '内网'], '#909399', 'completed', [31, 12, 58, 24, 19, 402, 121, 3, 16]],
  ['domain', 'iot-gw.example.com', '物联网接入网关', ['生产环境', '内网'], '#e6a23c', 'failed', [3, 2, 9, 3, 3, 14, 4, 1, 5]],
  ['ip', '192.0.2.21', '核心数据库集群', ['生产环境', '内网', '数据库'], '#f56c6c', 'completed', [0, 1, 4, 0, 2, 0, 0, 1, 3]],
  ['ip', '192.0.2.22', '数据库只读副本', ['生产环境', '内网', '数据库'], '#f56c6c', 'completed', [0, 1, 3, 0, 2, 0, 0, 0, 1]],
  ['ip', '192.0.2.23', 'Redis 缓存节点', ['生产环境', '内网'], '#e6a23c', 'completed', [0, 1, 2, 0, 1, 0, 0, 1, 2]],
  ['ip', '192.0.2.24', 'Kafka 消息队列', ['生产环境', '内网'], '#e6a23c', 'completed', [0, 1, 3, 1, 1, 0, 0, 0, 1]],
  ['ip', '192.0.2.25', 'Kubernetes 控制面', ['生产环境', '内网', '核心'], '#f56c6c', 'completed', [0, 1, 6, 2, 3, 0, 0, 1, 4]],
  ['ip', '192.0.2.26', '对象存储节点', ['生产环境', '内网'], '#409eff', 'completed', [0, 1, 3, 1, 1, 0, 0, 0, 1]],
  ['ip', '192.0.2.27', '跳板机（堡垒机）', ['基础设施', '内网'], '#f56c6c', 'completed', [0, 1, 2, 0, 1, 0, 0, 1, 3]],
  ['ip', '192.0.2.28', '日志采集服务器', ['基础设施', '内网'], '#409eff', 'completed', [0, 1, 5, 2, 2, 0, 0, 0, 2]],
  ['ip', '198.51.100.31', '分支机构出口网关', ['分支', '互联网'], '#e6a23c', 'completed', [0, 1, 9, 2, 3, 11, 3, 2, 8]],
  ['ip', '198.51.100.32', '分支办公网段', ['分支', '内网'], '#909399', 'completed', [0, 1, 14, 3, 5, 22, 6, 1, 7]],
  ['ip', '198.51.100.33', '备用链路路由器', ['分支', '内网'], '#909399', 'cancelled', [0, 1, 2, 0, 1, 0, 0, 0, 0]],
  ['ip', '198.51.100.34', '无线控制器', ['分支', '内网'], '#909399', 'pending', [0, 1, 0, 0, 0, 0, 0, 0, 0]],
  ['domain', 'wiki.example.com', '内部知识库', ['办公', '内网'], '#409eff', 'completed', [3, 2, 8, 4, 3, 21, 7, 0, 2]],
  ['domain', 'hr.example.com', '人力资源系统', ['办公', '内网'], '#409eff', 'completed', [4, 2, 9, 4, 4, 26, 8, 1, 4]],
  ['domain', 'crm.example.com', '客户关系管理', ['生产环境', '内网'], '#f56c6c', 'completed', [7, 3, 15, 6, 6, 44, 14, 2, 8]],
  ['domain', 'bi.example.com', '数据分析平台', ['办公', '内网'], '#e6a23c', 'completed', [5, 2, 11, 4, 4, 30, 9, 1, 5]],
  ['domain', 'assets.example.com', '静态资源 CDN 回源', ['基础设施', '互联网'], '#909399', 'completed', [1, 1, 3, 1, 1, 2, 0, 0, 0]],
  ['domain', 'status.example.com', '对外状态页', ['对外', '互联网'], '#909399', 'completed', [1, 1, 3, 1, 1, 2, 0, 0, 0]]
]

// ---------------------------------------------------------------------------
// Task definitions
// ---------------------------------------------------------------------------
export const PHASES = ['子域名扫描', '端口扫描', '端口识别', '指纹识别', '弱口令扫描', '目录扫描', 'JS扫描', '漏洞扫描']
export const PROFILES = ['完整巡检', '快速发现', '仅漏洞验证', 'Web 资产盘点', '端口暴露核查']

// [name, targetValue, status, minutesAgo(created), durationMin, tags, profile, done/total subtasks, assets, vulns]
export const TASK_SEEDS = [
  ['客户门户全面巡检', 'portal.example.com', 'SUCCESS', 42, 38, ['生产环境', '周巡检'], '完整巡检', [12, 12], 1286, 41],
  ['电商平台漏洞验证', 'shop.example.com', 'SUCCESS', 75, 52, ['生产环境', '漏洞验证'], '仅漏洞验证', [8, 8], 2204, 36],
  ['核心数据库端口核查', '192.0.2.21', 'SUCCESS', 130, 9, ['数据库', '端口核查'], '端口暴露核查', [4, 4], 4, 3],
  ['供应商平台例行扫描', 'partner.example.com', 'STARTED', 26, 0, ['对外', '例行'], '完整巡检', [5, 12], 0, 0],
  ['预发布环境资产复核', 'staging.example.com', 'STARTED', 48, 0, ['预发'], 'Web 资产盘点', [9, 12], 0, 0],
  ['研发联调环境巡检', 'dev.example.com', 'STARTED', 65, 0, ['研发'], '完整巡检', [3, 12], 0, 0],
  ['统一身份认证专项', 'sso.example.com', 'SUCCESS', 190, 31, ['核心', '专项'], '完整巡检', [12, 12], 86, 9],
  ['开放 API 网关扫描', 'api.example.com', 'SUCCESS', 310, 24, ['生产环境'], '完整巡检', [12, 12], 412, 23],
  ['VPN 入口暴露面核查', 'vpn.example.com', 'SUCCESS', 420, 12, ['基础设施', '互联网'], '快速发现', [6, 6], 9, 7],
  ['支付回调服务巡检', 'pay.example.com', 'PARTIAL', 1500, 44, ['生产环境', '核心'], '完整巡检', [11, 12], 96, 18],
  ['代码托管平台扫描', 'gitlab.example.com', 'SUCCESS', 1560, 29, ['研发', '内网'], '完整巡检', [12, 12], 318, 15],
  ['分支机构网关核查', '198.51.100.31', 'FAILURE', 1620, 6, ['分支'], '端口暴露核查', [2, 4], 0, 0],
  ['物联网网关扫描', 'iot-gw.example.com', 'FAILURE', 1700, 4, ['生产环境'], '快速发现', [1, 6], 0, 0],
  ['办公系统周巡检', 'oa.example.com', 'SUCCESS', 2000, 21, ['办公', '周巡检'], '完整巡检', [10, 10], 54, 6],
  ['测试环境入口扫描', 'qa.example.com', 'PARTIAL', 2100, 27, ['测试'], '完整巡检', [9, 12], 187, 9],
  ['监控平台资产盘点', 'monitor.example.com', 'SUCCESS', 2600, 17, ['基础设施'], 'Web 资产盘点', [8, 8], 61, 5],
  ['邮件服务安全检查', 'mail.example.com', 'SUCCESS', 2900, 11, ['基础设施'], '完整巡检', [8, 8], 14, 4],
  ['日志服务器扫描', '192.0.2.28', 'STOPPED', 3100, 3, ['基础设施'], '端口暴露核查', [1, 4], 0, 0],
  ['知识库扫描', 'wiki.example.com', 'SUCCESS', 3200, 14, ['办公'], 'Web 资产盘点', [6, 6], 38, 2],
  ['CDN 回源核查', 'assets.example.com', 'SUCCESS', 3400, 6, ['基础设施'], '快速发现', [4, 4], 3, 0],
  ['缓存节点弱口令检查', '192.0.2.23', 'PAUSED', 3600, 0, ['生产环境'], '快速发现', [2, 6], 0, 0],
  ['消息队列扫描', '192.0.2.24', 'PENDING', 3630, 0, ['生产环境'], '端口暴露核查', [0, 4], 0, 0],
  ['对象存储节点核查', '192.0.2.26', 'PENDING', 3700, 0, ['基础设施'], '端口暴露核查', [0, 4], 0, 0],
  ['数据平台巡检', 'bi.example.com', 'SUCCESS', 4100, 19, ['办公'], '完整巡检', [10, 10], 72, 5],
  ['客户关系管理扫描', 'crm.example.com', 'SUCCESS', 4400, 23, ['生产环境'], '完整巡检', [10, 10], 88, 8],
  ['文档站点扫描', 'docs.example.com', 'SUCCESS', 4700, 9, ['对外'], 'Web 资产盘点', [6, 6], 29, 3],
  ['无线控制器入网核查', '198.51.100.34', 'CREATED', 5100, 0, ['分支'], '端口暴露核查', [0, 4], 0, 0],
  ['备用链路设备核查', '198.51.100.33', 'CREATED', 5200, 0, ['分支'], '端口暴露核查', [0, 4], 0, 0]
]

// ---------------------------------------------------------------------------
// Scheduled plans
// ---------------------------------------------------------------------------
// [name, targetValue, cron, enabled, lastRun(min ago), lastStatus, nextRunLabel]
export const CRON_SEEDS = [
  ['生产资产周巡检', 'portal.example.com', '0 2 * * 1', true, 42, 'SUCCESS', '周一 02:00'],
  ['电商周度漏洞验证', 'shop.example.com', '0 3 * * 1', true, 75, 'SUCCESS', '周一 03:00'],
  ['对外平台每日巡检', 'partner.example.com', '0 1 * * *', true, 26, 'STARTED', '明天 01:00'],
  ['预发环境资产复核', 'staging.example.com', '0 4 * * 3', true, 48, 'STARTED', '周三 04:00'],
  ['核心服务每周专项', 'sso.example.com', '0 2 1 * *', true, 190, 'SUCCESS', '每月 1 日 02:00'],
  ['办公系统每周巡检', 'oa.example.com', '0 5 * * 5', true, 2000, 'SUCCESS', '周五 05:00'],
  ['分支设备核查', '198.51.100.31', '0 6 * * 0', false, 1620, 'FAILURE', '已停用']
]

// ---------------------------------------------------------------------------
// Scan templates
// ---------------------------------------------------------------------------
export const TEMPLATE_SEEDS = [
  ['Web 应用完整巡检', '子域名、端口、指纹、目录与漏洞全阶段', ['完整巡检'], PHASES, 128],
  ['互联网暴露面快查', '仅发现与指纹识别，适合日常巡检', ['快速发现'], ['子域名扫描', '端口扫描', '端口识别', '指纹识别'], 342],
  ['漏洞专项验证', '跳过发现阶段，直接对已知资产做漏洞验证', ['漏洞验证'], ['漏洞扫描'], 97],
  ['内网服务端口核查', '聚焦内网 IP 段的端口暴露与弱口令', ['内网'], ['端口扫描', '端口识别', '弱口令扫描'], 211]
]

// ---------------------------------------------------------------------------
// Vulnerability catalog
// ---------------------------------------------------------------------------
// [cve, name, severity, component, tags]
export const VULN_CATALOG = [
  ['CVE-2021-44228', 'Apache Log4j2 远程代码执行', 'critical', 'log4j', ['rce', 'java']],
  ['CVE-2022-22965', 'Spring Framework 远程代码执行（Spring4Shell）', 'critical', 'spring', ['rce', 'java']],
  ['CVE-2023-4966', 'Citrix NetScaler 敏感信息泄露（Citrix Bleed）', 'critical', 'citrix', ['info-leak']],
  ['CVE-2024-3400', 'Palo Alto PAN-OS 命令注入', 'critical', 'pan-os', ['rce', 'network']],
  ['CVE-2024-21762', 'Fortinet FortiOS 越界写入', 'critical', 'fortios', ['rce', 'network']],
  ['CVE-2022-26134', 'Atlassian Confluence OGNL 注入', 'critical', 'confluence', ['rce']],
  ['CVE-2023-22515', 'Atlassian Confluence 权限绕过', 'critical', 'confluence', ['auth-bypass']],
  ['CVE-2021-41773', 'Apache HTTP Server 路径穿越与RCE', 'high', 'apache', ['traversal', 'rce']],
  ['CVE-2023-44487', 'HTTP/2 Rapid Reset 拒绝服务', 'high', 'http2', ['dos']],
  ['CVE-2021-34527', 'Windows Print Spooler 权限提升（PrintNightmare）', 'high', 'windows', ['priv-esc']],
  ['CVE-2022-1388', 'F5 BIG-IP iControl REST 认证绕过', 'high', 'big-ip', ['auth-bypass']],
  ['CVE-2021-26855', 'Microsoft Exchange 服务端请求伪造（ProxyLogon）', 'high', 'exchange', ['ssrf']],
  ['CVE-2024-6387', 'OpenSSH 信号处理竞争条件（regreSSHion）', 'high', 'openssh', ['rce', 'linux']],
  ['CVE-2022-24112', 'Apache APISIX 批量请求 IP 限制绕过', 'high', 'apisix', ['bypass']],
  ['CVE-2014-0160', 'OpenSSL 心脏出血信息泄露', 'high', 'openssl', ['info-leak']],
  ['', '暴露的 .git 目录导致源码泄露', 'high', 'git', ['misconfig', 'exposure']],
  ['', 'Swagger / OpenAPI 文档未授权访问', 'medium', 'swagger', ['misconfig', 'exposure']],
  ['', 'Spring Boot Actuator 端点暴露', 'medium', 'spring-boot', ['misconfig', 'exposure']],
  ['', 'phpinfo 信息泄露', 'medium', 'php', ['info-leak']],
  ['', '目录列表功能开启', 'medium', 'web-server', ['misconfig']],
  ['', 'TLS 1.0 / 1.1 协议仍启用', 'low', 'tls', ['crypto']],
  ['', '使用弱 TLS 加密套件', 'low', 'tls', ['crypto']],
  ['', '缺少 Content-Security-Policy 响应头', 'low', 'headers', ['hardening']],
  ['', '缺少 X-Frame-Options 响应头', 'low', 'headers', ['hardening']],
  ['', 'Cookie 未设置 HttpOnly / Secure 属性', 'low', 'cookie', ['hardening']],
  ['', 'Redis 未授权访问', 'critical', 'redis', ['auth', 'exposure']],
  ['', 'MySQL 弱口令（root/空密码）', 'high', 'mysql', ['weakpass', 'database']],
  ['', 'SSH 弱口令（admin/123456）', 'high', 'ssh', ['weakpass']],
  ['', '检测到默认 404 页面（指纹特征）', 'info', 'web-server', ['fingerprint']],
  ['', 'HTTP Server 版本信息泄露', 'info', 'web-server', ['info-leak']]
]

// Aggregate risk picture. Sums are validated by the dashboard security score.
export const VULN_TOTALS = {
  total: 1286,
  open: 428,
  openCritical: 4, openHigh: 48, openMedium: 138, openLow: 210, openInfo: 28,
  fixed: 712, ignored: 80, accepted: 18, deferred: 10, falsePositive: 38,
  openUnknown: 0,
  week: 96, month: 312
}

export const ASSET_TOTALS = {
  assetTotal: 12864,
  assetNew: 186,
  ipCount: 3218,
  portCount: 9642,
  siteCount: 1874,
  domainCount: 2156,
  dirScans: 1284,
  groups: 7,
  screenshotCount: 3512,
  jsCount: 9741,
  sensitiveInfo: 143,
  sensitiveDir: 37
}

export const TOP_PORTS = [
  ['443', 1874], ['80', 1792], ['22', 812], ['8080', 318], ['8443', 296], ['3306', 188], ['6379', 142], ['25', 96], ['3389', 74], ['21', 58]
]
export const TOP_SERVICES = [
  ['https', 1874], ['http', 1792], ['ssh', 812], ['http-alt', 318], ['mysql', 188], ['redis', 142], ['smtp', 96], ['rdp', 74], ['ftp', 58], ['postgresql', 41]
]
export const TOP_APPS = [
  ['Nginx', 1204], ['jQuery', 986], ['WordPress', 318], ['Apache HTTP Server', 296], ['OpenSSL', 274], ['PHP', 231], ['React', 198], ['Vue.js', 142], ['Let\'s Encrypt', 118], ['Bootstrap', 96]
]

export const ASSET_CATEGORIES = {
  domain: 2156, ip: 3218, site: 1874, port: 9642, app: 1284, icon: 2310, dir: 1284, js: 9741, screenshot: 3512
}

export const LABELS = ['生产环境', '预发', '测试', '研发', '办公', '基础设施', '互联网', '内网', '核心', '对外', '分支', '数据库']
export const TAGS = ['周巡检', '漏洞验证', '端口核查', '例行', '专项']

// ---------------------------------------------------------------------------
// Configuration pages
// ---------------------------------------------------------------------------
export const USERS = [
  ['admin', '管理员', 'admin', 'enable', 0],
  ['zhangwei', '张伟', 'admin', 'enable', -90],
  ['lina', '李娜', 'user', 'enable', -240],
  ['wangfang', '王芳', 'user', 'enable', -1500],
  ['chenjie', '陈杰', 'viewer', 'pending', 0],
  ['liuyang', '刘洋', 'user', 'disable', -7200]
].map(([username, nickname, role, status, lastLoginMin], i) => ({
  id: '6a5e2c0d4f0a1b2c3d4e5f7' + String(i + 1).padStart(2, '0'),
  username,
  nickname,
  role,
  status,
  email: `${username}@example.com`,
  phone: '',
  organizationId: ORG.id,
  organizationName: ORG.name,
  createTime: fmt(Math.abs(lastLoginMin) + 90 * 24 * 60 + i * 600, 'YYYY-MM-DD HH:mm:ss'),
  lastLoginTime: lastLoginMin ? fmt(Math.abs(lastLoginMin), 'YYYY-MM-DD HH:mm:ss') : ''
}))

export const ROLES = [
  { id: '1', name: 'superadmin', label: '超级管理员', description: '拥有全部权限', userCount: 2, isBuiltin: true },
  { id: '2', name: 'admin', label: '管理员', description: '管理扫描配置与节点', userCount: 2, isBuiltin: true },
  { id: '3', name: 'user', label: '普通用户', description: '创建与查看自己的任务', userCount: 2, isBuiltin: true },
  { id: '4', name: 'viewer', label: '只读用户', description: '仅查看报告', userCount: 2, isBuiltin: false }
]

export const DICT_ITEMS = {
  dirscan: ['/admin', '/login', '/backup', '/config', '/console', '/dashboard', '/debug', '/.git', '/api', '/static', '/upload', '/wp-admin', '/phpinfo.php', '/server-status', '/actuator'],
  subdomain: ['www', 'mail', 'api', 'vpn', 'dev', 'staging', 'test', 'portal', 'admin', 'git', 'wiki', 'cdn', 'app', 'm', 'oa'],
  weakpass: ['admin/admin', 'root/123456', 'admin/123456', 'test/test', 'guest/guest', 'ftp/ftp', 'redis/(empty)', 'tomcat/tomcat', 'postgres/postgres', 'administrator/Admin@123']
}

export const PROVIDERS = [
  ['shodan', 'Shodan', true, '已配置'],
  ['fofa', 'FOFA', true, '已配置'],
  ['quake', 'Quake', true, '已配置'],
  ['hunter', 'Hunter', false, ''],
  ['zoomeye', 'ZoomEye', false, ''],
  ['censys', 'Censys', false, '']
]

export const NOTIFY_CHANNELS = [
  { id: '1', name: '钉钉安全群', type: 'dingtalk', enabled: true, status: 'ok', lastTestAt: -120 },
  { id: '2', name: '企业微信机器人', type: 'wecom', enabled: true, status: 'ok', lastTestAt: -1440 },
  { id: '3', name: '邮件通知', type: 'email', enabled: false, status: 'unknown', lastTestAt: null },
  { id: '4', name: '飞书群机器人', type: 'feishu', enabled: true, status: 'failed', lastTestAt: -30 }
]

export const FINGERPRINTS = [
  ['nginx', 'Nginx', 'Web Servers', 1204, true, true],
  ['apache', 'Apache HTTP Server', 'Web Servers', 296, true, true],
  ['wordpress', 'WordPress', 'CMS', 318, true, true],
  ['spring-boot', 'Spring Boot', 'Frameworks', 142, true, true],
  ['tomcat', 'Apache Tomcat', 'Application Servers', 96, true, true],
  ['redis', 'Redis', 'Databases', 142, true, true],
  ['mysql', 'MySQL', 'Databases', 188, true, true],
  ['gitlab', 'GitLab', 'Development', 12, true, true],
  ['jenkins', 'Jenkins', 'CI/CD', 18, true, true],
  ['kibana', 'Kibana', 'Monitoring', 9, false, true],
  ['swagger-ui', 'Swagger UI', 'Documentation', 64, true, true],
  ['confluence', 'Atlassian Confluence', 'Collaboration', 6, true, true]
]

export const CUSTOM_POCS = [
  ['example-portal-default-credentials', '门户默认凭据检测', 'custom', 'high', true, 2],
  ['example-api-unauth-admin', 'API 管理接口未授权访问', 'custom', 'critical', true, 5],
  ['example-static-git-exposure', '静态站点 .git 目录暴露', 'custom', 'high', true, 8],
  ['example-exchange-proxylogon', 'Exchange ProxyLogon 检测', 'custom', 'critical', false, 1]
]

export const NUCLEI_TEMPLATES = VULN_CATALOG.slice(0, 16).map(([cve, name, severity]) => ({
  id: cve ? cve.toLowerCase().replace(/-/g, '_') : 'misc_' + name.length,
  name: cve || name,
  severity,
  author: ['projectdiscovery', 'dhiyaneshgeek', 'dwisiswant0'][name.length % 3],
  tags: ['cve', 'exposure'],
  path: `http/cves/${Date.now() % 2020}/${cve.replace('CVE-', '')}.yaml`,
  enabled: severity !== 'info'
}))

export const AI_MODELS = ['gpt-4o', 'gpt-4o-mini', 'deepseek-chat', 'deepseek-reasoner', 'qwen-plus', 'claude-sonnet']

function fmt(minutesAgo, pattern) {
  const d = new Date(Date.now() - minutesAgo * MIN)
  const p = (n) => String(n).padStart(2, '0')
  return pattern.replace('YYYY', d.getFullYear()).replace('MM', p(d.getMonth() + 1)).replace('DD', p(d.getDate()))
    .replace('HH', p(d.getHours())).replace('mm', p(d.getMinutes())).replace('ss', p(d.getSeconds()))
}
