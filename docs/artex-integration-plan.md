# cscan MCP 对外接入与 ARTEX 联调

## 范围

cscan V6.0 常规构建在 `POST /api/mcp` 提供 [14 组 56 项工具](mcp-catalog.md)。每个部署使用一个固定地址。外部系统和 ARTEX 持各自的专用密钥主动发起请求。cscan 只提供服务端，不保存外部平台的账号、连接配置和同步计划。

**ARTEX 资产同步**　按项目同步获授权组织内的手动导入记录，按任务同步其中明确关联该任务的记录。Linux Docker 支持各自有独立网卡和 IP 的容器通过内部桥接网络同步。同步资产明细与企业范围需要内核直连的本地网络。存在默认路由、经网关转发的路由或路由信息不完整时，项目和任务摘要、统计仍可用，`get_project` 返回 `assetExport=false`，`list_assets` 和 `get_asset_detail` 拒绝读取。非 Linux 进程仅支持原来的回环环境。资产同步不传递扫描结果或任务配置，本地联调只保存任务草稿。

**攻击面查询**　[攻击面管理](mcp-catalog.md#攻击面管理)的五项工具独立授权，可在普通网络读取已保存的业务原值。已有凭据若获相应授权，升级后同样可以读取原值。建议升级前核对接入方的权限，并关闭代理和客户端的响应正文日志。

## MCP 中心

在部署配置中设置 `CSCAN_MCP_PUBLIC_URL=https://cscan.example.com/api/mcp`，将示例域名替换为使用方实际可达的 HTTPS 网关。代理需保留路径、MCP 请求头和响应内容，禁用敏感头及请求正文日志。该配置只用于公示地址，不会自动配置证书、开放端口或验证连通性。未配置或地址无效时，页面禁用复制。仅供本机验收的构建没有 MCP 服务。

内置管理员需获授「MCP 中心」菜单权限。页面沿用 `/settings-mcp`。首次打开只请求 `POST /api/v1/mcp/config/get`。

| 入口 | 用途 |
| --- | --- |
| 对外接入 | 核实服务状态，复制地址和不含真实密钥的接入说明。前往个人中心签发授权。 |
| 服务能力 | 搜索业务分组和工具名，展开查看用途及限制。页面显示平台可提供的范围，实际授权以使用方的 `tools/list` 为准。 |
| 服务设置 | 仅超级管理员可操作。可全选可用工具、按组选择或只选择搜索匹配项。通过 `config/save` 携带当前修订号保存总开关和允许的工具。停用会阻断新旧地址。取消资产列表会同时取消服务详情。 |
| 调用记录 | 通过 `audit/list` 按需查询。普通管理员查看本人记录，超级管理员查看全局。可按时间、操作和结果筛选。记录保留 90 天。直接连接 IP 可能是网关地址。 |

管理接口只接受符合权限的登录会话。没有保存过配置时默认允许首批九项工具。已保存的空列表表示全部关闭，损坏配置拒绝访问。工具清单变更时，新增工具需要单独开放和授权。

在服务设置中选择攻击面管理下的服务、目录、JS、敏感信息或漏洞工具。服务查询必填 `projectId`，其余四项还需同一组织下的 `taskId`。清单返回地址、路径、提取原文等业务字段。把清单记录的 `id` 作为 `recordId` 传给同一工具可查单条详情，包括已保存的报文或漏洞证据。这些查询无需开放 ARTEX 资产同步使用的 `list_assets` 或 `get_asset_detail`。

## 在页面录入

1. 登录 cscan，进入「组织管理 → 新建组织」。输入名称，在「业务应用」中每行填写一个应用显示名。各组织独立登记，最多 100 项，每项最多 64 个字符。全半角、大小写和空格归一化后不能重复。技术指纹 `asset.app` 不参与应用登记。
2. 进入「创建任务」，选择所属组织，填写任务名称和两行 HTTPS 地址。一行使用域名，另一行使用 IPv4 和服务端口。提交后选择「存为草稿」，在任务列表检查状态为「待启动」。页面创建时传递 `saveAsDraft`，保存草稿不派发任务。
3. 进入「攻击面管理 → 手动添加资产」，选择组织、该组织的任务和业务应用，填写两行。第一行用空格分隔域名网址与已知 IPv4，第二行填写 IP 服务网址及其端口。这里的关联仅表示用户登记的对应关系，不执行 DNS 查询。未提供地址的行不会按组织、批次或任务推测关联。手动导入只创建新记录，已有主机与端口组合会跳过，不会覆盖原归属。不选归属字段时沿用原导入流程。可在组织管理点击「核对归属」查看地址、唯一归属、冲突和缺失数量。
4. 从「MCP 中心」复制地址。在「个人中心 → API Token → MCP 专用凭据」点击「新建 MCP 凭据」，填写名称、选择有效期、勾选组织和工具。组织可全选匹配项，最多 100 个。工具可全选、按组选择或全选搜索匹配项。核对预览中组织名称、ID、工具与到期时间后签发。完整密钥只显示一次。
5. 在 ARTEX 的 HTTP MCP 配置中填写地址，将专用密钥放入自定义头 `X-API-Key`。如需资产同步，单独签发一枚密钥，在「资产同步 → ScopeSentry」中填写地址和 API Key。选择项目和任务用到 `list_projects_data`、`list_tasks`，导入明细需要 `list_assets`，按项目创建企业还需要 `get_project`。工具发现成功后仍需核对实际业务结果。

组织管理的归属核对覆盖所有组织。当前地址的所有记录都指向一个启用组织时才计为唯一归属。无效或缺失的组织 ID 优先计为缺失，停用组织的地址也按缺失处理。其他涉及多个组织的地址计入冲突。后两类均不自动分配。IP 列表在当前筛选范围内判断归属，按组织筛选不能证明全局独占。

## 接口和权限

两类凭据共用每个账号 10 个有效凭据的配额。可选 7、30、90 天、自定义未来时间或永久有效。MCP 凭据固定授权 1 至 100 个启用组织及明确选择的工具。外部使用方无需登录控制台。普通 API Token 不能访问 MCP，MCP 密钥不能访问常规业务和管理接口。

| 个人中心接口 | MCP 用途 |
| --- | --- |
| `POST /api/v1/user/token/preview` | 提交 `kind=mcp`、`name`、`orgIds`、`mcpTools`、`expiresType` 和 `expiresAt`。返回组织、工具和策略修订号。 |
| `POST /api/v1/user/token/issue` | 复用上一步参数及绝对到期时间，增加 `reviewedRevision`。后端重新核验授权。策略冲突返回业务码 409，需重新复核。 |
| `POST /api/v1/user/token/list` | 按 `kind=mcp`、名称或前缀分页查询本人凭据。仅超级管理员可以选择 `allOwners=true`。 |
| `POST /api/v1/user/token/setStatus` | 提交 `kind=mcp`、`id`、`revision` 及 `status`。仅持有人可恢复有效凭据。超级管理员可紧急停用他人的凭据。 |

外部调用使用 [MCP Streamable HTTP](https://modelcontextprotocol.io/specification/2025-06-18/basic/transports) 和 [官方 Go SDK](https://github.com/modelcontextprotocol/go-sdk/tree/v1.9.1)。每个请求通过 `X-API-Key` 验证。拒绝 URL 查询参数和浏览器 Origin。组织取签发范围与仍启用组织的交集。工具发现与调用均受平台设置、凭据授权、持有人当前业务权限和运行环境限制。即使接收方保留了工具缓存，撤权后也不能继续调用。

**升级与轮换**　升级前备份凭据和服务配置。首次启动记录旧密钥的组织与工具上限。原服务密钥仍只能访问 `/api/mcp/<serviceId>`，并继续受原服务状态与范围限制。原独立密钥沿用 `/api/mcp`。保留旧 HTTP 路径和方法，仅对历史类型生效。完成后端升级后再向使用方签发新密钥。修改授权范围时，先签新密钥并核实使用方的一次业务结果，再停用旧密钥。更换密码会撤销全部原有凭据。

迁移时将授权快照写入 `mcp_grant`，并单独记录 `mcp_grant_frozen`。新版凭据在签发时一并写入这两个字段。已冻结的快照丢失后，重启不会按当前策略重新授权。权限无法核实的凭据在个人中心标为「需更换」，无法调用或恢复。持有人可停用它以释放额度，再按实际需要重新签发。

### ScopeSentry 兼容范围

对照 [ScopeSentry 工具注册源码](https://github.com/Autumn-27/ScopeSentry/blob/d770b7a137ec2de15816fea4bd561f49cf486db2/internal/mcp/tools.go)，cscan 的九项基础工具包含八项同名读取接口和自有的 `get_inventory_summary`。这些接口沿用 cscan 的组织授权和字段限制。调用方通过 `tools/list` 查看当前可用工具。基础项目、任务、资产列表的 `pageIndex` 从 1 开始，未传 `pageSize` 时每页 20 条，最多 500 条。

| 工具 | 行为 |
| --- | --- |
| `list_projects` | 返回 `list` 中的 cscan 标签组，`children[].value` 为组织 ID，`children[].label` 是带 ID 的显示名。 |
| `list_projects_data` | 展示授权组织及其资产记录数。可用 `search` 搜索名称。只有一个标签，`result.All` 和 `result.cscan` 是同一页的两个视图，`tag` 中的计数为分页前总数。 |
| `list_tasks` | 按名称搜索，返回 `list` 和分页前的 `total`。使用带完整任务 ID 的名称区分同名任务。 |
| `get_task` | 输入任务 `id`，返回与任务列表一致的名称、组织 ID、状态、进度和 UTC 时间。保留接收方使用的 `creatTime` 字段，不提供任务目标、配置和执行结果。 |
| `get_inventory_summary` | 必填 `id` 为组织 ID。按组织统计资产、主任务、去重 IP 和登记应用。可选 `taskId` 为该组织的主任务主键，传入时仅统计此任务关联的记录和去重 IP，应用只计已登记且与记录关联的不同应用。以手工关联为准，已取消关联的服务不计入任务。没有手工关联字段的旧记录兼容主任务编号、业务 UUID 和子任务编号，归属有歧义时拒绝查询。空任务返回零条资产、零个地址和零个应用。只在省略 `taskId` 时返回整个组织的统计。显式 `null`、空字符串、跨组织或不存在的任务 ID 均被拒绝。 |
| `get_project` | 元数据位于 `project` 字段。仅在允许 `list_assets` 且通过网络和明细校验后提供范围及企业名称。其余情况返回 `assetExport=false`，不附带地址清单。 |
| `count_assets` | 返回 `total`。按 `asset` 统计服务记录，按 `app`、`subdomain`、`RootDomain`、`IPAsset` 分别统计已关联应用、完整域名、根域名、IP 的去重数量。空项目或空任务返回 0。 |
| `list_assets` | 手动导入的服务（`asset`）、完整域名（`subdomain`）、应用（`app`）列表。返回 `list` 和分页前的 `total`。服务按资产 ID 排序，域名和应用去重排序。 |
| `get_asset_detail` | 传入 `asset_type=asset`，把服务的 `sourceId` 作为 `id`。重新校验网络、组织和项目归属，只提供列表中同一服务的字段。 |

`count_assets` 与 `list_assets` 均需指定一个筛选条件。选择项目时将单个组织 ID 放入 `filter.project` 数组。选择任务时将 `list_tasks` 返回的完整 `name` 放入 `filter.task` 数组。缺少筛选、混用条件、无授权、归属冲突或超出单次核对上限（5000 条导入记录）时查询失败，不会扩大范围或返回截断的计数。普通 Docker 默认桥接网络可查询计数，原值明细仍执行上文的网络校验。

手动导入记录按其直接归属的顶层资产判断归档状态。归档后，服务从同步列表、分类计数和详情中移除，恢复后沿用原记录 ID。仍在册的域名保留各自明确登记的 IP 绑定。`get_inventory_summary` 和项目的 `AssetCount` 统计库内记录，包含保留的归档记录和其他来源，可能高于可同步的服务数。

以上九项为基础工具。另有 32 项组织与任务查询、10 项平台概况查询、3 项本人作业查询和 2 项本人检索与分片预估，均需另行开放和授权。常规网络最多 54 项，满足明细条件的隔离环境最多 56 项。平台概况仅限超级管理员授权，批量选择后仍须额外确认，调整平台工具后须重新确认。本人作业、外部检索和分片预估要求签发人具备相应菜单权限。登录、凭据签发、平台管理和内部通信保留各自的接口与鉴权。外部接入没有任意 API 转发功能。

### 核对平台接口覆盖范围

在标准构建的仓库根目录运行 `go test -count=1 -v -run '^TestMCPRouteCoverage$' ./api/internal/handler`，按注册路由和普通令牌权限目录核对工具映射。若需导出制表符分隔的清单，将环境变量 `CSCAN_MCP_COVERAGE_FILE` 设为尚不存在的绝对文件路径。测试不会覆盖已有文件。清单按方法和路径列出映射结果及原因，仅供内部离线核对。101 个候选入口中，96 个为 42 项受限查询提供数据，另外 5 个对应[本人作业、外部检索和分片预估](mcp-catalog.md#本人作业)。

本人作业使用控制台返回的 UUID。`get_fingerprint_batch_progress` 和 `get_fingerprint_batch_result` 只接受 `taskId`，`get_validation_result` 只接受 `taskId` 或 `batchId` 中的一项。返回 `scope=owner`，`data` 与控制台原接口一致：指纹批次含验证目标和命中指纹，验证结果含每条规则的级别、匹配地址、详情和输出。多选组织不影响归属。服务和相应工具开启后，仅在提交成功时记录归属，最长保留 24 小时，查询不续期。指纹批次依赖原 API 进程，验证回执读取原 Redis 状态。

`search_external_assets` 使用平台已配置的 FOFA、Hunter 或 Quake 账号检索外部资产，接受 `platform`、`query` 和可选分页，默认第 1 页 50 条、最多 100 条，返回原接口的 `code`、`msg`、`total` 和 `list`。`preview_task_chunks` 接受 `target`、可选 `config` 对象和分片参数，只做本地计算，返回目标数、分片数、预估耗时和内存，不创建任务。两项均返回 `scope=owner`，不使用 `projectId`。

### IP 计数和归属核对

cscan 将逐行登记的关系存入原生 `asset.ip.ipv4`，使用 `business_task_id` 关联 `maintask._id` 的十六进制值，核对两者的 `org_id`。仅旧记录缺少该字段时才回退到 `taskId`。新字段为空表示未选择任务。项目允许无任务的记录。任务选择使用完整任务标签，避免同名任务混用。

ARTEX 的 IP 同步计数取自域名携带的地址关联。每个域名下相同的地址只传一次。独立 IP 服务可以入库，但无域名关联时不会增加该计数。不同域名共享同一 IP 时，页面显示的关联次数可能大于去重后的 IP 资产总数。

在内部网络中，[资产明细](../api/internal/mcpbridge/ownership.go)直接使用 cscan 保存的 `host`、`ip.ipv4[].ip` 和业务应用名称。每条服务的 `sourceId` 对应 cscan 资产 ID。MCP 不根据地址段、域名后缀或特殊用途登记表决定是否替换资产值。已移除脱敏标识、映射密钥和 IP 列表的 `addressRef`。旧环境中已经同步的副本不会自动迁移。

域名服务的 URL 由已保存的协议、完整主机名和端口组成。原有导入页面只保存主机和服务，URL 路径、查询字符串不在同步字段中。企业范围中的根域复用[原有顶层资产分组](../internal/model/asset_target_helper.go)，分组单独用于企业归属，域名明细及绑定始终使用完整域名。ARTEX 会将域名键转为小写。验收使用小写域名，并逐字符核对输入和回读值。

[网络检查](../api/internal/mcpbridge/transport_linux.go)在每次读取企业范围或明细时核对 cscan 自身网络命名空间中的路由。它不检查被同步的资产地址，也不查询其 DNS。Docker 验收另外检查接收端的网络、两端实际地址和发布端口。权限与传输条件独立核对，停用组织或撤销授权后不能再读取对应的记录。

本地验收独立使用浏览器表单提交的 IPv4、完整域名、绑定、服务协议和端口作为预期值。先从 cscan 的资产、IP 和组织列表回读，再逐页核对两个维度的 MCP 结果和原版 ARTEX 的实际记录。所有预期值都来自本次录入，不把同步返回的别名当成正确答案。

ARTEX 的应用匹配使用 ICP 字段。cscan 传递的 `CSCAN-ICP-<组织ID>` 是内部关联键，不代表真实备案号。应用必须仍在所属组织的登记表内。跨组织同名应用、共享或归属缺失的 IP 不能作为自动归属依据。每页都重新核对授权。撤销授权后不能继续读取，已导入的副本由接收方管理。

## 验收方法

ARTEX 联调在[日常 CI](../tools/ci/README.md)之外独立运行。本地可使用内部网络中的测试替身核对登录、授权范围和撤销行为。原版 ARTEX 联调的具体版本、网络和结果以同一次运行生成的报告为准。

| 核对项 | 方法 |
| --- | --- |
| 版本 | 使用当前工作树编译的 cscan API 和 Web。联调前后分别核对本地 ARTEX 文件与容器内实际运行程序的 SHA-256。 |
| 工具发现 | [原版 ARTEX 发现检查](../web/e2e/mcp-artex.mjs)分别核对三份授权的工具名和描述，依次为 3 项基础工具、47 项扩展工具和单独的 5 项本人工具。凭据停用后，刷新发现必须失败。 |
| 新增能力 | [两种网络下的验收](../web/e2e/mcp-insights.mjs)从页面开放工具、确认平台权限并签发凭据。核对旧授权不扩大、跨组织拒绝、作业参数、无归属编号拒绝、审计与策略恢复。容器内不创建作业。成功回读由下方 TLS 测试单独核验。 |
| 空库与输入 | [容器测试](../api/internal/mcpbridge/docker_test.go)初始化测试账号，确认 cscan 的组织、资产、任务与 ARTEX 企业均为空。[浏览器录入](../web/e2e/mcp-entry.mjs)每轮随机生成组织和应用名称、私网 IPv4、端口及不同层级的域名，经过原有页面创建组织、保存草稿和导入资产。没有样例文件导入或预置资产 ID。 |
| 原生关联 | 只读核对两个组织、两个未启动的任务和四条 `source=import` 资产。逐条检查组织 ID、任务主键、业务应用登记及域名记录中的 IPv4 和对应 IP 主机记录，确认不存在派发记录和执行任务。 |
| 任务选择 | 两个组织使用相同的随机任务名。只勾选其中一个任务，确认仅该任务的 IP 和应用入库，最初没有企业 ID。 |
| 企业归属 | 按项目同步后按组织名及完整 ID 查找企业。核对 cscan 与 ARTEX 的原始 IP、完整域名、端口、协议、绑定关系、应用和组织关联键，验证最初导入的 IP 与应用在原记录上补齐企业 ID。 |
| 重复性 | [原版页面验收](../web/e2e/mcp-lab.mjs)核对四轮实际提交的维度、选中项和资产类型。每轮回读两端，按类型和原值逐条比较资产 ID 和企业 ID，核对撤权与重新连接。每轮同时断言响应中的 IP 计数、原版同步页可见数字和资产库中的 IP 行。 |
| 来源审计 | 基础协议检查、ARTEX 基础发现、扩展查询、本人作业与资产同步使用五份独立凭据。按同步凭据的 Token ID 核对原版 ARTEX 对 `list_projects_data`、`list_tasks`、`list_assets` 和 `get_project` 的成功调用。cscan 记录工具、账号、涉及组织及结果。本人作业审计不记录作业编号或组织。凭据只能追溯到所属账号，无法据此确认共享账号的具体操作人。 |
| 常规网络 | [独立的 cscan 页面验收](../web/e2e/mcp-summary.mjs)在存在默认路由的网络中核对七项基础工具、42 项受限查询、5 项本人工具、同组织空草稿、跨组织拒绝和 ARTEX 资产同步明细拒绝。此阶段不运行 ARTEX。 |
| 工具与授权 | [两种网络共用的工具检查](../web/e2e/mcp-catalog.mjs)核对项目标签、任务分页和五类计数。内部桥接验收另核对两份授权独立生效、归档和恢复、单条与列表一致、工具依赖和审计。 |

## 本地复验

本地依赖包括 PowerShell 7、Go 1.27 或以上、Node.js、Chrome 或 Playwright Chromium 和 Docker Compose。

### 用 ARTEX HTTP 适配器核对新增工具

在本机准备一个仅监听回环地址的临时 MongoDB。下面的示例使用端口 58484。把实际端口填入环境变量。在 cscan 根目录运行，验收程序从相邻的 ARTEX 模块编译，使用测试专用 TLS 证书、短期测试数据和内存传入的凭据。它分别使用 47 项扩展授权和只含 5 项本人工具的授权，核对发现、逐项调用、跨范围拒绝、审计及停用后的缓存拒绝。另用双组织凭据读取进程内批次与 Redis 合成回执，在状态改变后使用同一编号复查。没有显式测试环境时，Go 会跳过这些联调测试。

```powershell
$source = (Resolve-Path ./docker/mcp/testdata/artex-client.go).Path
$client = Join-Path ([IO.Path]::GetTempPath()) ("cscan-artex-" + [guid]::NewGuid().ToString("N") + ".exe")
Push-Location ../ARTEX-main
try {
    go build -mod=readonly -o $client $source
    if ($LASTEXITCODE -ne 0) { throw "ARTEX client build failed" }
} finally { Pop-Location }
$env:CSCAN_TEST_MONGO_URI = "mongodb://127.0.0.1:58484/?directConnection=true"
$env:CSCAN_TEST_ARTEX_ADAPTER = $client
try {
    go test -v -count=1 -run '^TestMCP(InsightsARTEXCoreTool|NativeJobsARTEX)TLS$' ./api/internal/mcpbridge ./api/internal/logic
    if ($LASTEXITCODE -ne 0) { throw "ARTEX adapter verification failed" }
} finally {
    Remove-Item -LiteralPath $client
    Remove-Item Env:CSCAN_TEST_ARTEX_ADAPTER, Env:CSCAN_TEST_MONGO_URI
}
```

### 用原版发行程序核对发现和资产同步

在 cscan 根目录执行 `pwsh -NoProfile -File ./docker/mcp/verify.ps1` 可从空库复验后自动清理。脚本默认读取相邻目录的 Linux amd64 原始二进制 `../ARTEX-main/dist/amd64/artex`。独立 Compose 项目使用 [Docker 内部桥接网络](../docker/mcp/compose.yaml)。ARTEX 通过内部地址 `http://cscan-api:8888/api/mcp` 主动访问 cscan。该地址仅在测试容器间有效。Web 仅将两个页面端口发布到宿主机回环地址，两个页面入口均禁止代理 `/api/mcp` 及其子路径。没有启动扫描 Worker、挂载 Docker 套接字或配置 LLM。

### 用原版 ARTEX 会话回读本人作业

单独执行 `pwsh -NoProfile -File ./docker/mcp/verify-jobs.ps1`。如项目不相邻，可用 `-ArtexBinary` 指定原版 Linux amd64 可执行文件。脚本比对源文件和运行中程序的 SHA-256，并在[独立内部网络](../docker/mcp/jobs.yaml)中启动临时 MongoDB、Redis、PostgreSQL 和 ARTEX。测试只在 `linux && artexlab` 下编译，不给正式构建增加测试端点。

[会话测试](../api/internal/logic/mcp_jobs_receiver_test.go)使用 cscan 正式签发逻辑和 MCP 处理器，签发双组织、仅限 5 项本人工具的密钥。ARTEX 的 HTTP 连接需对相应会话可见。接收端按需加载工具定义，再调用指纹进度、指纹批次结果、单项验证、批次验证、外部检索和分片预估。测试端用固定的本地协议响应指定工具和编号，核对 ARTEX 下一轮实际带回的结果。使用合成的进程内状态和 Redis 回执，不访问外部模型或执行扫描。

同一批编号复查两轮，期望指纹进度由 3/8 变为 8/8 并带回验证目标，批次结果从 `running` 变为 `completed` 并带回命中指纹，单项验证从 `RUNNING` 变为 `SUCCESS` 并带回命中规则，批次验证从 `PENDING` 变为 `PARTIAL`；外部检索返回平台未配置的原接口响应，分片预估返回原生计算结果。核对 12 次成功审计，停用凭据后刷新须失败。脚本退出时清理本次测试项目。

### 双网络与归档

增加[常规网络统计检查](../docker/mcp/default-summary.yaml)时，选 `-CheckRoutedBridge` 创建独立的带默认路由网桥，或选 `-CheckDefaultBridge` 使用空闲的 Docker 内置 `bridge`。两种方式均检查网桥成员、实际路由、连接地址和数据库监听范围。该阶段结束后自动清理临时项目。两次验收分别从空库开始，通过原有页面录入随机样本，不共享资产、密码或授权。`-KeepRunning` 只保留内部桥接的完整环境。

在 Windows 保留本轮环境时使用下表命令。脚本拒绝覆盖同名环境。复验时可选择未使用的槽位名，以小写字母开头，使用小写字母、数字和短横线，最多 24 个字符。

| 操作 | 命令 |
| --- | --- |
| 独立带默认路由的网桥和内部桥完整同步，完成后清理 | `pwsh -NoProfile -File ./docker/mcp/verify.ps1 -CheckRoutedBridge` |
| 内置默认桥统计和内部桥完整同步，完成后清理 | `pwsh -NoProfile -File ./docker/mcp/verify.ps1 -CheckDefaultBridge` |
| 从空库新建并在通过后保留环境 | `pwsh -NoProfile -File ./docker/mcp/verify.ps1 -Slot bridge -KeepRunning` |
| 显示地址、账号和容器状态 | `pwsh -NoProfile -File ./docker/mcp/local.ps1 -Slot bridge` |
| 复制本轮测试密码 | `pwsh -NoProfile -File ./docker/mcp/local.ps1 -Slot bridge -Action CopyPassword` |
| 删除该环境及其临时数据 | `pwsh -NoProfile -File ./docker/mcp/local.ps1 -Slot bridge -Action Down` |

cscan 账号为 `mcpadmin`，ARTEX 账号为 `ARTEX`。本轮随机密码使用当前 Windows 账户加密保存。验收后保留环境会换用 24 小时只读授权，范围仅为本轮创建的两个组织。数据库使用内存临时盘，重启数据库容器会丢失数据。成功验收的报告、日志和截图另存于 `output/mcp-reports/<槽位>/<Compose 项目名>/`。

开启默认桥检查后，报告目录的 `default-summary.json` 记录页面输入、cscan 回读、MCP 统计及实测连接地址，`default-entry.png` 保存手动导入表单。网关与清理结果在 `lab-summary.json` 的 `defaultBridge` 中。内部桥验收的 `ui-ownership.json` 在每轮 `syncRuns[].ownership` 中分别记录两端的 IP 和应用归属。首轮任务导入的 ARTEX 企业 ID 为空，项目同步后补齐，之后两次重放保持一致。`syncParity.assignedByRound` 逐轮统计本次选中的 IP 和应用中已有企业 ID 的记录总数。

`output/lab-summary.json` 保存本轮状态和 ARTEX 进程与原文件的 SHA-256。其中 `network` 记录网桥、命名空间、实际连接的两端 IP 及直接检查次数，`nativeInventory` 核对页面输入和 MongoDB 的四条资产、两组绑定，`syncParity` 核对同步轮次、IP 计数、两端原值及企业 ID。保留环境时 `cleanup` 为 `deferred`。`output/ui-ownership.json` 的 `transport` 记录从 ARTEX 容器内直接请求 MCP 时实测的连接地址。该报告还记录本轮页面生成的组织、任务、资产 ID，每次同步的响应与页面 IP 计数、两端回读的字段（`cscan` 与 `artex`）及 IP 与应用的企业 ID。详见 `output/ui-tests.log`、`output/lab-tests.log` 和 `output/mcp-*.png`。每轮的实际地址和企业编号以该轮报告为准。

---

## 联调结论与历史评估

原版 ARTEX 的 Linux amd64 程序用于验证三份独立授权的工具发现、刷新、停用，以及任务与项目同步、企业归属和重复同步。独立的会话测试覆盖本人作业、外部检索和分片预估的实际调用与回读。接收端资产同步页面沿用「ScopeSentry」。完整同步的验收限于隔离网桥和手动导入的测试记录。常规网络另行核对七项基础查询、42 项受限查询和 5 项本人工具，以及 ARTEX 资产同步明细拒绝。47 项扩展工具的逐项调用及缓存撤权由 ARTEX 模块编译的 HTTP 适配器通过 TLS 单独核验。验收范围不包括外部模型、生产网关或同一实例并用多个数据源。

以下保留实施前的评估依据，便于后续升级 ARTEX 时复查。当前版本的验收结果以本次归档的程序哈希、页面回读和审计记录为准。

### 初始评估前提

- 数据从 cscan 流向 ARTEX，用户在 ARTEX 现有的「资产同步 → ScopeSentry」入口操作。
- 只允许修改 cscan。ARTEX 前后端代码、构建产物和页面文案保持原样，允许使用原有页面提供的配置功能。
- 本次评估单一来源的可行性。能否与现有 ScopeSentry 实例并用单独列为待确认事项，不预设为首版要求。

### 初始源码核对

| 源码事实 | 对本次判断的影响 |
| --- | --- |
| ARTEX 同步页直接显示 ScopeSentry，已有数据源配置区。 | 无需新增标签、品牌选择器或改名。页面可以填写配置，并不能证明另一种来源能正常使用。 |
| ARTEX 后端为 ScopeSentry 单独注册路由，并有专用的同步业务逻辑。 | 供应商相关逻辑确实存在于后端。固定路由由 ARTEX 自己的页面使用，仅凭路由名称无法证明必须修改 ARTEX。 |
| ARTEX 有独立的 MCP 通信组件，另有处理资产和企业归属的业务代码。 | 通信成功与业务结果正确是两项不同的结论。页面显示“已连接”不足以判定完整兼容。 |
| 当前页面区分项目和任务，只有项目视图提供按项目建立企业并写入资产范围的选项。 | 是否改变企业范围需要单独评估，不能凭同步数量判断企业归属正确。 |

### 升级或变更部署时的复核清单

| 优先级 | 问题 | 如何影响决策 |
| --- | --- | --- |
| 核心可行性 | 对目标 ARTEX 版本，是否有证据证明在原版程序和现有配置能力下，业务结果符合预期？ | 缺少该证据时只能标记为“未验证”。若必要能力确定依赖 ARTEX 代码改动，则在本前提下不可行。 |
| 核心可行性 | 必须保留的业务含义能否准确表达？例如同名项目分属不同企业时，是否会混淆归属？ | 需区分部分功能可用与完整兼容。存在错误归属时，不能认定业务结果正确。 |
| 上线条件 | 仅修改 cscan 能否保证无权访问的数据不被披露，撤权后不能继续读取？已复制的数据由谁管理？ | 源端撤权不能作为历史副本已清除的证据。需明确两端各自的责任。 |
| 上线条件 | 界面始终显示 ScopeSentry 时，能否根据现有审计记录确认真实来源、操作人和受影响企业？ | 品牌展示已被接受，来源追溯能力仍需确认。 |
| 条件性问题 | 部署环境是否已经使用真实 ScopeSentry？若需要并用，现有配置和历史记录能否互不影响？ | 只在需要并用时影响结论。单一来源可用也不能推定两者能同时使用。 |
| 维护成本 | 实际部署的 ARTEX 版本是否与本地源码一致？后续版本有无稳定兼容承诺？ | 即使某个版本可用，结论也只覆盖已验证版本。无需维护 ARTEX 分支不等于升级后无需复核。 |

### 初始评估的证据范围

开发前的评估仅依据本地 `ARTEX-main` 静态源码和 cscan 主分支快照 `f50ecad6de0e` 的说明文档。下表记录当时检查的 ARTEX 源文件。

| ARTEX 源文件 | 核对范围 |
| --- | --- |
| `README.md` 第 55–61 行 | 产品说明与数据用途 |
| `web/src/app/(main)/function/sync/page.tsx` 第 30–48、141–211、340–377 行 | 入口、状态、企业范围选项 |
| `server/server.go` 第 871–876 行 | 专用路由注册 |
| `server/sync_scopesentry.go`、`mcphttp/client.go` | 供应商业务逻辑与通用通信组件的职责区别 |
