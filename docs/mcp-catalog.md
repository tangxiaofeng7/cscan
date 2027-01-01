# cscan MCP 工具目录

外部用户和 ARTEX 通过 `POST /api/mcp` 使用服务。网关应启用 HTTPS，认证头为 `X-API-Key`。工具目录共 14 组 56 项。本页说明 42 项受限查询和 5 项[本人作业、检索与分片预估](#本人作业)的授权条件和返回范围。原有 9 项的参数及 ARTEX 资产同步约定见[基础工具与接入说明](artex-integration-plan.md)。

## 接入顺序

1. 超级管理员在「MCP 中心 → 服务设置」中开放所需工具。首次部署只允许原有 9 项，普通网络可用其中 7 项。保存过的工具清单继续生效。新增工具不会自动加入已签发凭据。
2. 在「个人中心 → API Token → MCP 专用凭据」为每个使用方分别选择 1 至 100 个启用的组织和所需工具。组织支持全选匹配项。服务设置和凭据签发均可全选可用工具、按组选择或清空，搜索时仅对匹配项批量操作。取消 `list_assets` 会同时取消依赖它的 `get_asset_detail`。可用范围由管理权限、相关业务菜单权限、凭据快照和当前策略共同决定。
3. 平台概况仅限超级管理员签发。即使通过全选加入平台工具，也须额外确认，改变平台工具选择后须重新确认。确认后，预览和签发请求均携带 `platformSummary: true`。未选择平台工具时省略该标记。
4. 保存仅展示一次的密钥。使用方完成 MCP 初始化后通过 `tools/list` 取得该凭据当前可用的工具及其输入、输出结构。按 `tools/call` 调用，先检查 HTTP 状态和 JSON-RPC 错误，再核对 `isError` 与结果。密钥不得进入网址、浏览器脚本、日志或模型提示词。
5. 首次接入建议先查询单个已授权组织的数据并与台账核对。资产同步使用单独凭据。撤销权限后，缓存的工具描述不会继续授予调用权限。

## 参数约定

- 组织类查询的 `projectId` 使用 `list_projects` 中的 `children[].value` 或 `list_projects_data` 中的组织记录 ID。组织内的任务查询还需要 `list_tasks` 中同一组织下的 `id` 作为 `taskId`。本人作业使用控制台提交成功后返回的 UUID，二者不可混用。
- 本页的分页工具接受 `pageIndex` 和 `pageSize`。页码从 1 开始，最大 10000，每页默认 20 条，最大 100 条。超出实际页数返回空列表和真实总数。不同分页之间可能发生数据变化。
- 无效、越权或归属不明确的记录统一返回不可用。无匹配记录的统计返回零。存储查询失败会返回错误。任务历史数据会校验主任务、业务别名和已有组织字段，拒绝歧义归属。
- 时间范围使用 UTC，周期的起止日期均包含在内。旧报告或计划只有无时区字符串时保留原时间，不推测时区。
- 组织级查询处理已保存的数据。攻击面管理可读取原值。仅提供编号、状态和计数的工具保持原有字段范围。ARTEX 资产同步的 `list_assets` 和 `get_asset_detail` 继续受[隔离网络与手动导入条件](artex-integration-plan.md)限制。

## 攻击面管理

在「MCP 中心 → 服务设置 → 攻击面管理」开放需要的工具，再为接入方签发指定组织的 MCP 专用凭据。签发账号需保留 MCP 中心、攻击面管理和任务列表的读取权限。五项均可在普通网络单独授权，只读系统内已有记录。若接入方已知组织和任务编号，只需授予对应的清单工具。需要自行查找编号时，可另授予 `list_projects` 和 `list_tasks`。

**升级提示**　这五项工具按授权范围直接返回业务原值，不做脱敏。已有凭据若已获相应工具授权，升级后也可读取原值。请在升级前核对接入方、授权组织和工具，避免将包含敏感内容的结果写入日志。

| 工具 | 必填参数 | 可选筛选 | 列表内容 | 传入 `recordId` 时另可读取 |
| --- | --- | --- | --- | --- |
| `list_surface_services` | `projectId` | `taskId`、`statusCode` | 主机、IP、端口、服务类型、标题、技术栈、标签、HTTP 状态、截图、业务应用、备注、登记和风险信息。指定任务时可读取同一任务的 TLS 证书摘要。省略任务时包含未关联任务的服务，不跨任务关联证书。 | `httpHeader`、`httpBody`、`banner`。 |
| `list_surface_directories` | `projectId`、`taskId` | `assetId`、`statusCode` | URL、路径、标题、重定向地址、状态码、完整内容类型、字节数和扫描时间。 | `request`、`response`。 |
| `list_surface_js` | `projectId`、`taskId` | `assetId`、`severity` | URL、名称、风险等级、原始标签、结果、提取原文和提取项数。 | `request`、`response`、`curlCommand`。 |
| `list_surface_sensitive_info` | `projectId`、`taskId` | `assetId`、`severity` | 命中敏感信息标签的 JS 记录，包含提取原文。 | 与 JS 详情相同。 |
| `list_surface_vulnerabilities` | `projectId`、`taskId` | `assetId`、`severity`、`status` | URL、漏洞名称、结果、严重程度、有效处置状态与处置信息、复验结果，以及可用的 CVE、CWE、CVSS 分值和发现、复验、修复时间。 | `evidence` 中已保存的证据。 |

- 五项都接受 `pageIndex`、`pageSize` 和可选的 `recordId`。结果中的 `list` 为当前页，每行带 `id` 和可用的创建、更新时间。`total` 为所有筛选条件下的记录数。查详情时，把当前清单返回的 `id` 作为 `recordId`，保留必填参数，省略分页参数即可。其他筛选条件仍生效，结果仍为 `list` 和 `total`。编号为 24 位小写十六进制字符串。可选参数不用时直接省略。
- 要按服务查询，先用同一组 `projectId`、`taskId` 查服务，再把服务的 `id` 作为其他四项的 `assetId`。省略 `assetId` 可以查询整个任务。归属冲突或无法确认服务所属任务时拒绝查询。
- `statusCode` 为 100 至 599 的整数。`severity` 可选 `critical`、`high`、`medium`、`low`、`info`、`unknown`。`status` 可选 `open`、`fixed`、`ignored`、`false_positive`、`accepted`、`deferred`。已到复核日的风险接受和延期记录按 `open` 查询。
- 敏感信息仅计入带有 `high-risk`、`risk`、`sensitive`、`info-leak` 任一标签的 JS 记录。一条记录命中多个标签只统计一次。控制台敏感信息页和统计下钻使用相同条件。
- 查询不会启动扫描或复验。

完成初始化后，以下请求读取某个任务的敏感信息第一页。请替换两个示例记录 ID。

```json
{
  "jsonrpc": "2.0",
  "id": 7,
  "method": "tools/call",
  "params": {
    "name": "list_surface_sensitive_info",
    "arguments": {
      "projectId": "655555555555555555555501",
      "taskId": "655555555555555555555502",
      "pageIndex": 1,
      "pageSize": 20
    }
  }
}
```

成功时读取 `result.structuredContent`。以下节选使用虚构数据。一条记录提取了两项内容，`extractedCount` 为 2，`total` 为 1。

```json
{
  "list": [
    {
      "id": "655555555555555555555503",
      "severity": "high",
      "tags": ["risk", "example"],
      "result": "示例记录",
      "extractedResults": ["示例值 A", "示例值 B"],
      "extractedCount": 2
    }
  ],
  "total": 1
}
```

## 组织台账与变更

| 工具 | 需要的范围与参数 | 可取得的结果 |
| --- | --- | --- |
| `get_inventory_quality` | 组织 | 登记、缺失、手动录入、标签、地址、网站及新增、更新数量。登记指业务应用仍在该组织的登记表中。 |
| `get_asset_distribution` | 组织、`groupBy`、分页 | 仅返回规模分布。`records=3, groups=2` 表示有两个分组各含三条记录。`total` 是组数，`buckets` 是规模档数，分页按档。 |
| `list_inventory_records` | 组织、分页，可选 `filter` | 台账编号、手动录入和登记标志、网站标记及更新时间。 |
| `list_inventory_groups` | 组织、分页 | 按现有顶层资产规则在本组织内分组，以第一条成员记录的编号代表该组。 |
| `get_inventory_group` | 组织、`groupId`、分页 | 代表记录对应组的登记数与成员编号。超过 5000 条源记录时，两个分组工具均拒绝返回不完整的分组。 |
| `get_media_summary` | 组织 | 截图、图标、不同图标、分类覆盖及同时具备截图和图标的记录数量。 |
| `list_asset_history` | 组织、`assetId`、分页 | 仅返回当前台账与历史快照都能核验组织的版本编号、日期及变更数。 |
| `compare_asset_versions` | 组织、`assetId`、`fromVersion`、`toVersion` | 同一记录的两个不同历史版本在标签、来源、任务关联和类别上是否变化。 |
| `list_change_events` | 组织和任务、分页，可选 `change` | 变更编号、类型、时间和筛选后的计数。可选 `added`、`updated` 或 `resolved`。 |

分组维度允许 `application`、`businessApp`、`domain`、`ip`、`port`、`site`、`icon`、`label`、`status`。登记筛选允许 `manual`、`web`、`registered`、`unregistered`、`new`、`updated`。本节台账统计包含仍保留的归档记录，和 ARTEX 可同步的手动录入明细采用不同统计口径。

网站计数、`web` 筛选和 `site` 分组仅计入端口大于 0 的记录。具备 HTTP 标记、服务类型为 `http` 或 `https`、有标题或有截图，满足其中一项即可认定为网站。`site` 按非空主机名分组。

## 任务、计划和证书

| 工具 | 需要的范围与参数 | 可取得的结果 |
| --- | --- | --- |
| `get_task_statistics` | 组织 | 按状态统计主任务。归档数与任务状态重叠。 |
| `get_task_progress` | 组织和任务 | 已保存的进度、批次和子任务计数。 |
| `get_task_log_totals` | 组织和任务 | 已留存日志的级别统计。 |
| `list_schedules` | 组织、分页 | 有明确组织归属的计划编号、状态和时间。 |
| `get_schedule` | 组织、`scheduleId` | 计划类型、启用状态、更新时间及可识别的运行时间。 |
| `list_certificate_validity` | 组织和任务、分页，可选 `assetId` | 证书编号、有效期、自签标记和状态。列表包含历史记录。 |
| `get_certificate_validity` | 组织和任务、`recordId` | 单条有效期及状态。 |
| `get_certificate_alerts` | 组织和任务，可选 `assetId` | 按每个服务的最新证书统计已过期和七日内到期数量。先取最新版本，续期后旧证书不再触发。 |

`assetId` 使用 `list_inventory_records` 返回的台账编号。指定编号时还要核对该记录与所选任务的关联，以同一任务中对应服务的数据为准。省略编号才表示整个任务，传空字符串或 `null` 都会被拒绝。

## 整改、复核和报告

| 工具 | 需要的范围与参数 | 可取得的结果 |
| --- | --- | --- |
| `get_remediation_summary` | 组织和任务 | 总数 `total`，以及待处理 `open`、已修复 `fixed`、已忽略 `ignored`、误报 `falsePositive`、风险接受 `accepted`、延期 `deferred` 六项计数。保留 `unknown` 字段以兼容旧客户端。 |
| `list_remediation_records` | 组织和任务、分页 | 整改编号、当前有效状态及时间。 |
| `get_remediation_record` | 组织和任务、`recordId` | 单条当前有效状态及修复确认时间。 |
| `get_record_coverage` | 组织和任务，可选 `assetId` | 整改、目录和脚本复核三类留存记录数量。 |
| `list_review_records` | 组织和任务、`kind`、分页 | `directory` 或 `script` 类别的复核编号、状态和更新时间。 |
| `get_review_record` | 组织和任务、`kind`、`recordId` | 同类别下的复核状态与时间。 |
| `get_project_activity` | 组织 | 当前台账和任务总量，以及含今天在内近七个 UTC 自然日的新增数及最后更新时间落在该范围内的数量。 |
| `list_report_versions` | 组织和任务、分页 | 凭据持有人在该任务保存的个人报告版本、时间和数字摘要。 |
| `get_report_summary` | 组织和任务、`versionId` | 指定版本的统计和生成来源。只核对存储的版本元数据，不下载工作簿。 |
| `get_period_summary` | 组织、`start`、`end` | `YYYY-MM-DD` 格式，最多 366 天。返回当前总量和区间内的新增、最后更新数量。 |

整改汇总、列表与单条查询使用和[攻击面管理](#攻击面管理)漏洞清单相同的有效状态。误报记录的 `status` 值是 `false_positive`，汇总计数字段是 `falsePositive`。风险接受和延期记录从复核日当天起按待处理统计，复核日期按北京时间判断。

目录与 JS 的旧复核工具保留编号和时间，`status` 固定为 `unknown`。查询当前分类和风险等级请使用[攻击面管理](#攻击面管理)清单。

## 平台概况

以下十项不接受 `projectId`，响应含 `scope: "platform"` 和 `data`。平台范围独立展示在签发复核、凭据列表和调用详情里。持有人失去超级管理员角色后，平台工具立即不可用。

| 工具 | 可取得的结果 |
| --- | --- |
| `get_platform_health` | API 主机的 CPU、内存、磁盘使用率和采样时间。缺失指标省略，采样最多复用五秒。 |
| `get_policy_status` | 账号注册状态、排除策略、脚本与服务策略数量。未设置的开关返回 `unset`。`inventory` 单独统计平台未归档顶层资产的登记情况。资产归属或负责人任一非空即算已登记，不返回原文。 |
| `get_notification_status` | 已保存通知渠道总数、启用数、支持类型数及过滤开关。 |
| `get_integration_status` | AI、其他集成和数据源配置数量与启用数。查询不连接外部服务。 |
| `get_template_totals` | 预设、模板、内置模板及分类数量。 |
| `get_dictionary_totals` | 三类字典的数量及启用数。 |
| `get_rule_totals` | 规则库、映射数量及启用情况。自定义库的分类数按协议去重，标准库按分类去重。 |
| `get_classification_totals` | 分类库与服务映射的记录数和启用数。 |
| `list_catalog_revisions` | 按 `kind` 分页导出内部编号、管理标记和时间组成的 JSON 清单。支持 `preset`、`standard`、`classification`、`service`、`dictionary`。 |
| `get_catalog_revision` | 使用 `kind` 和清单中的 `recordId` 核对预设或标准库的状态及时间。只接受 `preset` 和 `standard`。 |

## 本人作业

三项工具读取控制台已有作业，返回与控制台一致的完整结果。每次请求都按当前凭据、角色菜单、创建人、会话版本及作业类型核对。只能填写一个由服务端签发的规范小写 UUID。无需传入 `projectId`，组织多选不会扩大作业范围。

| 工具 | 原接口 | 唯一参数 | `data` 返回字段 |
| --- | --- | --- | --- |
| `get_fingerprint_batch_progress` | `/api/v1/fingerprint/batchProgress` | `taskId` | `code`、`msg`、`taskId`、`status`、`total`、`completed`、`matched`、`url` |
| `get_fingerprint_batch_result` | `/api/v1/fingerprint/batchResult` | `taskId` | `code`、`msg`、`taskId`、`status`、`total`、`matched`、`url`、`results[]` |
| `get_validation_result` | `/api/v1/poc/queryResult` | 单项用 `taskId`，批次用 `batchId` | `code`、`msg`、`status`、`completedCount`、`totalCount`、`results[]`、`createTime`、`updateTime` |

指纹批次的 `results[]` 每项含 `id`、`name`、`isBuiltin`、`isActive` 和 `matchedConditions`（命中的条件）。验证结果的 `results[]` 每项含 `pocId`、`pocName`、`templateId`、`severity`、`matched`、`matchedUrl`、`details`、`output`、`pocType` 和 `tags`。`matched` 为该规则是否命中，`severity` 为规则级别。

服务与对应类别的工具启用后，签发人使用登录会话在控制台提交作业，成功时才记录归属。Redis 只保留最长 24 小时的归属关系，读取不续期。指纹批次存在原 API 进程中，重启或切换实例后可能无法查询。验证回执取自原 Redis 记录。归属已核验但原记录不存在时，返回原接口的 `code: 404`（指纹批次）或 `status: "NOT_FOUND"`（验证结果）；归属无法核验时统一返回不可用。

控制台提交回执仅在归属成功写入后附带 `mcpBound: true`。在同一标签页打开「个人中心 → API Token → MCP 专用凭据 → 本人作业编号」可复制各类最近一次确认的 UUID。此处只显示当前策略允许本人授权的类别，查看全部账号时隐藏。刷新页面、退出、切换账号或角色后，本页记录清空。编号不代替凭据，查询时仍需核验权限和原记录。

以下示例使用虚构编号。实际请求请替换为本人已提交作业的编号。

```json
{
  "jsonrpc": "2.0",
  "id": 1,
  "method": "tools/call",
  "params": {
    "name": "get_fingerprint_batch_result",
    "arguments": { "taskId": "12ef68d3-bfd5-49fd-8cc7-aaec281528f6" }
  }
}
```

成功后读取 `result.structuredContent`。示例返回如下。

```json
{
  "scope": "owner",
  "data": {
    "code": 0,
    "msg": "",
    "taskId": "12ef68d3-bfd5-49fd-8cc7-aaec281528f6",
    "status": "completed",
    "total": 8,
    "matched": 1,
    "url": "https://target.example.com",
    "results": [
      { "id": "665555555555555555555501", "name": "Example Product", "isBuiltin": true, "isActive": false,
        "matchedConditions": "title == Example" }
    ]
  }
}
```

指纹批次沿用 `running`、`stopping`、`stopped`、`failed`、`completed`；`failed` 时 `msg` 为失败原因。验证结果沿用大写状态。`RUNNING` 时若仅有作业信息，两个计数字段均为 0 且 `results` 为 `null`。`SUCCESS` 表示结果完整可读，`PARTIAL` 表示结果不完整；逐条的命中结论以 `results[].matched` 为准。

## 外部检索与分片预估

两项工具以签发人身份执行，不接受 `projectId`，响应同样含 `scope: "owner"` 和 `data`。检索消耗平台已配置的第三方账号额度；分片预估只做本地计算，不创建、提交或调度任务。

| 工具 | 原接口 | 参数 | `data` 返回字段 |
| --- | --- | --- | --- |
| `search_external_assets` | `/api/v1/onlineapi/search` | `platform`（`fofa`、`hunter`、`quake`）、`query`，可选 `page`、`pageSize` | `code`、`msg`、`total`、`list[]` |
| `preview_task_chunks` | `/api/v1/task/chunk/preview` | `target`，可选 `config` 对象、`maxTargetsPerChunk`、`minChunkSize`、`maxChunkSize` | `code`、`msg`、`totalTargets`、`chunkCount`、`chunkSize`、`needSplit`、`estimatedTime`、`recommendedSize`、`maxMemoryUsage`、`parallelCapacity` |

检索的 `query` 使用所选平台自身的语法。`page` 从 1 开始，`pageSize` 默认 50、最大 100，与控制台检索页一致。`list[]` 每项含 `host`、`ip`、`port`、`protocol`、`domain`、`title`、`server`、`country`、`city`、`banner`、`icp`、`product`、`os`。平台未配置、配额用尽或第三方拒绝时，返回原接口的 `code`（403、404 或 500）和 `msg`，不返回密钥。

分片预估的 `target` 接受换行或逗号分隔的主机、URL、IP 段或 CIDR，展开上限与控制台一致。`config` 为任务配置对象，仅影响耗时估算，例如 `{"portscan":{"enable":true},"pocscan":{"enable":true}}`。分片参数默认 30、10、100；最小值大于最大值等无效组合返回 `code: 400`。

```json
{
  "jsonrpc": "2.0",
  "id": 2,
  "method": "tools/call",
  "params": {
    "name": "preview_task_chunks",
    "arguments": { "target": "192.0.2.0/29\n198.51.100.1", "maxTargetsPerChunk": 4 }
  }
}
```

升级时，服务清单忽略已下线的五个计数工具和两个只返回回执的旧名称（`get_fingerprint_batch_receipt`、`get_validation_receipt`）。含旧工具的凭据无法通过校验，需要重新选择工具并签发；旧名称不会自动转换为完整结果权限。其他有效凭据不会自动获得新工具。服务不再写入旧计数，已有数据沿用原过期机制。

## 覆盖口径和保留入口

101 条候选路由中，96 条对应 42 项受限查询，同一路由可为多个工具提供数据。其余 5 条对应 3 项本人作业、外部检索和分片预估。原 REST 路径及其权限不变。MCP 不提交、调度或执行作业。检索调用第三方平台，分片预估只做本地计算。

[离线清单测试](../api/internal/handler/mcp_coverage_test.go)从实际路由、权限表和工具目录生成逐项结果。MCP 的受限映射不会改变普通 API Token 的组织限制能力。
