# 回归检查

[回归工作流](../.github/workflows/regressions.yml)检查上游 `f50ecad`、本地分支至 `f63294b` 的历史记录、此后单独登记的提交以及当前源码。CI 用完整 Git 历史做修复前后对照，只把上游文件当作数据。日常 Go、Vitest 和 Chromium 测试各生成一份报告，同时交给本目录和 [tools](../tools/ci/README.md) 的核对器。

## 怎样读统计

[上游清单](history.tsv)和[分支清单](branch.tsv)的五列依次为提交或议题、现象、检查类别、目标、用例名。同因且有明确证据时用 `duplicate` 指向原记录。多症状记录选一个有证据的触发条件，一个用例也可能保护多条记录。无法确认是否同因的反馈保留各自的分母。

| 来源 | 直接检查 | 仅防原代码回退 | 未覆盖 | 合计有检查 |
| --- | ---: | ---: | ---: | ---: |
| 上游提交 | 200 / 259（77.22%） | 54 | 5 | 254 / 259（98.07%） |
| 本地提交 | 169 / 169（100.00%） | 0 | 0 | 169 / 169（100.00%） |
| 两段历史合计 | 369 / 428（86.21%） | 54 | 5 | 423 / 428（98.83%） |
| 独立议题，单列 | 7 / 21（33.33%） | 0 | 14 | 7 / 21（33.33%） |

计入回退检查后，上游、本地和两者合计各有 98% 的整数下限。保留原上游清单含议题的 90% 下限。**映射率不能证明旧版行为实际检出率。** 直接检查包括类型检查、lint、构建约束、Go、Vitest 和浏览器测试。单独的旧本地历史样本有 [131 对行为或配置回放](../tools/ci/README.md#旧版本对照)，与当前分支有交叉，不累加。CI 自检从清单复算上表，变动时给出新行。

五条提交缺口为 `1f70472` 的容器运行环境，`51c39fc`、`0db348f`、`86a4d5e` 的识别误报，以及 `3758631` 中 H-9 的外部验证错误分类。独立议题中，#32 只验证窄屏侧栏滚动，#39 只验证匿名会话提示。#50 虽有已保存图片的展示测试，仍未确定任务异常或空图片成因，整项保留在缺口中。

### 历史来源

- [上游基线](https://github.com/tangxiaofeng7/cscan/commit/f50ecad6de0ec9eeac03006be3e912976147a35c)可达的 659 个提交包含一个合并。658 个非合并标题按 `fix|bug|regress|修复|纠正|解决|修正|回归` 忽略大小写命中 185 条。剔除误匹配 `3d394a9 ae74414 194f327 3318e0b bd438fd`。保留 `5206a4b` 的容器日志时区修复和 `db40cce` 的已修复记录扣分问题。另从正文、代码差异、编号注释和合并归属补纳 104 条，共逐项分类 284 个提交。除 259 条明确故障外，另列 7 条症状不明确、10 条非故障、8 条同因记录。
- [其余 375 个提交](reviewed.tsv)按未计入的原因分组。CI 要求每条上游提交在两份清单间唯一归属。若在功能或重构提交中确认了新故障，应把对应编号移至 `history.tsv`。完整列出提交不能证明找到了每一个潜在故障。
- `f50ecad..f63294b` 的 65 个本地提交均有分类，14 个没有单独计入故障。尚未提交的文件同样参与源码检查，不虚构提交号，也不按文件数扩大分母。
- 另核对 `844e1fb..caccbea` 的 11 个本地提交。测试库隔离、MCP 授权、任务归档、草稿、配置和资产摘要共 10 个修复各绑定一项直接检查。`2943a42` 只验证已停用接口，未计入故障数。两段之间的其他提交未计入本表。
- `d15f24a..7063646` 的 7 个修复各绑定一项直接检查，覆盖开放接口脱敏、清空确认、记录选择、统计缓存和管理页面的会话边界。
- `de490fa..e79033a` 的 10 个提交中，7 个修复各绑定一项直接检查，覆盖数据源并发写入、密钥隐私、索引兼容、页面草稿和代理设置的审计与输入校验。另有 1 次清单登记和 2 次补充测试，不重复计入故障。
- `0785263..04ce246` 的 8 个修复绑定了 6 项 Go 和 2 项前端检查，覆盖计划菜单权限、删除选择、资产归档、归属核对及会话变更。另有 2 次补充测试，不重复计入故障。
- `22d7a0a..6f6d940` 的 10 个修复绑定了 8 项 Go 和 2 项前端检查，覆盖账号目录、审批、管理员保护与删除预约、用户名、并发写入、角色权限和重置回执。另有 1 次补充测试和 1 次清单登记。`08584e9` 仅登记上轮回归检查，`08584e9..22d7a0a` 的 6 个提交尚未单独评估，未计入本表。
- `6f6d940..3b65726` 的 12 个修复绑定了 10 项 Go 和 2 项前端检查，覆盖组织目录与写入、授权预约、删除确认、令牌与审计信息保护，以及历史数据异常时的紧急停用。另有 1 次补充测试和 1 次清单登记。
- `3b65726..71d157b` 的 11 个修复绑定了 8 项 Go 和 3 项前端检查，覆盖通知渠道回执和记录选择、并发保存与删除、全局过滤设置、敏感字段和历史数据保护。另有 1 次清单登记。
- `71d157b..1f5f685` 的 2 个修复各绑定 1 项 Go 检查，覆盖旧渠道私密字段并发变更和重新启用时的过滤条件校验。另有 1 次清单登记和 1 次 BSON 常量更新。
- `1f5f685..8ca59b6` 的 10 个修复绑定了 9 项 Go 和 1 项前端检查，覆盖共享配置、首次部署、注册时间展示、资源名称权限与隐私，以及归档和恢复的记录核对。另有 2 次清单登记。
- `8ca59b6..a58bedd` 的 9 个修复绑定了 4 项 Go 和 5 项前端检查，覆盖头像读取和展示、状态字段隐私、账号与角色操作、账号并发版本、个人中心及导入回执。另有 1 次清单登记。
- `a58bedd..4027f0d` 的 2 个修复分别绑定 1 项前端和 1 项 Go 检查，覆盖重置期间账号删除和用户改回原资料后的旧确认。另有 1 次清单登记。
- `4027f0d..5a9129e` 中登记 12 项 Go 修复，覆盖头像上传、日志隐私、账号和令牌、角色唯一性、报告选取和会话复核、凭据配置写入。另登记 1 次清单更新和 1 次接口回执检查。
- [GitHub 议题](https://github.com/tangxiaofeng7/cscan/issues)截至 #55 共 43 个可见非 PR 条目。保留 24 条含故障或环境现象的反馈。#7、#12–15、#20–23、#27–28、#30、#33、#41–42、#49、#53 为功能或优化请求，#37、#51 为社群讨论。另核对 #1–4 四个 PR，取消信号与合并归属见 `9b368a0`、`5cfc04a`。可读取 51 条评论，另有 5 条计数所指内容不可读。没有用不可见内容推断原因。
- `unclear` 只有变更线索，仍执行回退检测，单列且不参与覆盖统计。`other` 保留版本调整、删除文档等候选的排除依据。所有数字由 `python3 ci/check.py history` 复算。新增记录应更新表格并保留证据。

### 基线审计覆盖的检查

1. 先跑 Go 格式、Linux 和 Windows 的 `go vet`、Staticcheck、通知和响应包的 `errcheck -blank`。Staticcheck 开启全部 SA 规则。[告警核对](staticcheck.py)只在请求类型、处理器、配置和登记字段中放行 go-zero 的指定标签写法。其他存量告警按 `EXISTING` 中的规则、文件、源码片段摘要与出现次数逐项核对。告警消失后须删除相应例外。工作流另跑 actionlint、Compose 解析和文档表格校验。Vue 使用 ESLint、模板检查、翻译键检查和生产构建。
2. [API 语法检查](privacy/privacy_test.go)同时跑合法及非法样例和真实源码。检查安装密钥比较、敏感日志、令牌算法限制和查询转义。只跟踪可辨认的调用和局部赋值，不能代替完整数据流分析。Go 测试用隔离的 MongoDB 和内存模拟。浏览器只访问本地构建，拦截 API 和外部请求。
3. [回退检查](backout.py)对比第一父提交和修复版，分别取 0、3、8 行上下文。混合提交可按历史文件或父版修改范围筛选。忽略排版及常见注释差异，保留字面量，排除过短或在完整修复树、审计基线中仍可找到的片段。当前生产文件中跨路径复制旧块也会失败。历史树还包含 7 条不明确记录和 22 条辅助保护，不重复计数。
4. [报告检查](check.py)要求 Go 测试有执行、通过和包成功事件，拒绝跳过、截断、重试和未通过的结果。Go 按包和完整测试名匹配。已绑定子用例的记录须同时看到该用例和顶层测试运行，不能只保留父级名称。前端按文件和唯一标题前缀匹配。三组 `go test -race -json` 分别核对缓存、日志、通知、API 连接与 Worker 中的 27 个顶层测试和 14 个关键子用例。普通构建的通过记录不能替代竞态报告，空选择器结果也会失败。
5. PR、合并队列和发布前检查通过 `CI_BASE_SHA` 与事件基准比较，防止多次提交掩盖清单删除或降级。手动运行可用 `--base` 指定完整提交号，默认使用第一父提交。首次引入无旧清单时仍执行现有检查。
6. ShellCheck 检查所有已跟踪的 `.sh`、`.bash`，actionlint 也检查工作流里的 shell 命令。[入口测试](../tools/test_entrypoint.sh)用 API 运行镜像的 Alpine 版本，断网、根目录只读、无主机挂载，只在内存卷里读写测试值。覆盖首次生成、重启恢复、特殊字符、0600 权限、替换失败及空文件拒绝。它不会启动 API。

本轮审计的 83 对历史树保留了 1,135 个原始片段。长片段另有 511 个可识别 Go 短声明变量一致改名的模式。它们要求能核对原有的成员名、调用名、字面量和变量对应关系。CI 逐个独立验证换路径、改排版和改名后的合成反例。在 54 条仅回退记录中，46 条能识别至少一种局部变量改名。其余 8 条没有合适的重复局部变量或足够长的固定部分，编号记在 `EXACT_ONLY`。已能识别改名的记录退化为精确匹配时会失败。近似匹配在修复树中仍有命中时只舍弃该模式，精确匹配继续生效。两种检查都可能误报混合提交中无关的改动，或漏掉等价改写和局部回退。

两条[状态检查](../tools/guardrails/state_consistency_test.go)约束调度包中直接读取本地时间和修改共享快照计数的写法。它们能识别同一条件链中对同一字段的格式回退，以及远程递增明确失败时的降级。跨函数封装、别名和新存储格式仍须人工核对。`bb859fe` 涉及的旧筛选功能已移除，现有测试只验证旧链接保留有效条件并且不再启动旧操作。

### 复核过的反例

| 检查 | 放回的旧行为或输入 | 验证结果 |
| --- | --- | --- |
| `errcheck -blank` | 在临时副本恢复 `d248917` 的 `data, _ := json.Marshal(payload)` | 报告忽略错误的确切行，修复后返回成功 |
| API 语法检查 | `a77a848`、`07253ec`、`864256f` 的旧文件 | 修复前命中密钥或令牌规则，修复后对应告警消失 |
| 数据库并发 | 12 个调用者同时对同一数据库句柄创建同组索引 | 取消共享初始化时发出 12 次创建命令，现版一次 |
| 前端会话 | 匿名请求失败，或者旧登录的 HTTP 或业务 401 在新登录之后返回 | 旧行为下 3 项失败，修复后不再错误退出 |
| 回退识别 | 临时 Git 仓库把旧函数加注释后复制到新文件 | 生产文件中被拒绝，测试专用样例不误报 |
| 入口脚本 | 原版脚本、允许空文件、直接覆盖、忽略读写失败或误把目录当文件 | 旧版和五种变体均在隔离容器失败，现版通过 |
| 控制消息 | `4b3d06c` 发布明文，`9b368a0` 收到停止后不取消上下文 | 内存 Redis 核对发布、存储和解码一致，虚拟时钟核对仅本代上下文取消 |
| 全局清理 | `f96ebe8` 用字面量 all 筛选全局数据 | 预览数错误。现版覆盖有无旧空间标记的记录，拒绝过期确认，保留无关集合 |
| 批次写入 | `bd54e99` 遇到中间记录被数据库拒绝仍继续并返回成功 | 断言要求上报写入失败，重放修正后的批次不重复计入已写入的首行 |
| 元数据保留 | `3625436` 丢弃旧记录的组织和别名 | 现版保留基础记录，补齐缺失字段，保留显式值 |

第一至四行为初次审计时的对照实验。最后四行用 `go test -overlay` 在临时文件中模拟旧行为。工作空间和控制协议已经变更，这些实验仅验证当前等价条件。日常 CI 在旧文件上重跑 [48 组 Go 对照](historytest)、[22 组前端和部署检查](../web/scripts/history.test.mjs)及[三项文档、镜像和开发网络检查](history_contracts.py)。Go 使用当前依赖的类型信息匹配指定诊断。`07fed39` 要求 Worker 入口直接注册带有 `recover` 的延迟函数，移动到具名函数或重命名入口时需复核。格式串检查只把原始格式文本和参数个数带入合成的 `go vet` 样例，不能验证旧参数类型。部分检查只验证排版子项、告警减少或声明一致性，不计作整项行为复现。

例如 `b02f18b` 同时删除了一个包和使用它的测试，两个版本的声明与引用均一致。另有引入故障的反向对照，`a541ce9` 删除了先前两次修复添加的 MongoDB 资源限制。

## 本地复查

使用 Go 1.27、Python 3.11 以上、Node 24、ShellCheck、Docker 和 Compose v2。以下 Bash 示例从仓库根目录执行。默认读取当前仓库。浅克隆可先将 `CSCAN_HISTORY_REPO` 设为完整上游克隆或镜像的绝对路径。上游文件从该路径读取，本地基准提交、分支历史及工作区仍从当前仓库读取。

```bash
set -euo pipefail
export TZ=Asia/Shanghai GOFLAGS=-mod=readonly
export CSCAN_HISTORY_REPO="${CSCAN_HISTORY_REPO:-$PWD}"
python3 -m unittest discover -s ci
python3 ci/check.py history --repo "$CSCAN_HISTORY_REPO"
python3 -m unittest ci.history_contracts
git ls-files -z --cached --others --exclude-standard -- '*.sh' '*.bash' | xargs -0 shellcheck --norc --severity=warning --
bash tools/test_entrypoint.sh
python3 tools/check_compose.py all
go test -tags regressionhistory -count=1 -json -run '^TestHistorical' ./ci/historytest ./ci/privacy ./tools/guardrails | python3 ci/check.py go-history
packages=(./api/... ./internal/... ./pkg/... ./worker/... ./tools/... ./ci/...)
go vet "${packages[@]}"
GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go vet "${packages[@]}"
go vet -tags localconsole,regressionhistory ./api/cmd/localconsole ./ci/... ./tools/guardrails
```

日常集成测试需要专用 MongoDB 6、独立的生产前端构建和 Chromium。仅允许一次性数据库的回环地址和端口。按[工作流](../.github/workflows/regressions.yml)完整枚举用例，执行时用 `tools/check_go_results.py --skip-pattern` 排除本地联调项。CI 仍会拒绝运行中跳过的测试。依照[维护与复查](../tools/ci/README.md#维护与复查)用同一次执行的 JSONL 核对两套清单。

```bash
python3 ci/check.py go output/go.jsonl
```

```bash
set -euo pipefail
cd web
export CI=true NPM_CONFIG_REPLACE_REGISTRY_HOST=always
reports=$(mktemp -d)
npm ci
node --test scripts/history.test.mjs
npm run lint
npm run test -- list --maxWorkers=2 --json="$reports/vitest-list.json"
npm run test:coverage -- --run --maxWorkers=2 --reporter=json --outputFile.json="$reports/web.json" --coverage.reportsDirectory="$reports/v8"
python3 ../tools/check_regressions.py web "$reports/web.json" --discovered "$reports/vitest-list.json" --coverage "$reports/v8/coverage-final.json"
python3 ../ci/check.py web "$reports/web.json"
npm run build
npx --no-install playwright install chromium
PLAYWRIGHT_JSON_OUTPUT_FILE="$reports/playwright-list.json" npm run test:e2e -- --list --reporter=json --retries=0
PLAYWRIGHT_JSON_OUTPUT_FILE="$reports/browser.json" npm run test:e2e -- --reporter=json --retries=0
python3 ../tools/check_regressions.py e2e "$reports/browser.json" --discovered "$reports/playwright-list.json"
python3 ../ci/check.py browser "$reports/browser.json"
```

## 增加修复记录

先选能拒绝旧实现的通用规则。若规则无法表达业务语义，先用最小失败样例复现，再同时验证修复和相邻合法输入。将用例写入清单，避免绑定行号或测试数量。历史检查会核对基线候选是否齐全，并列出基线之后标题或正文提示修复但尚未分类的提交号。待复核的候选不参与百分比。用 `ci/branch.tsv` 记录新提交，新增议题仍需人工归类。

遇到旧块误报时检查原始差异和实际业务行为，补上对应的直接测试后再替换该条 `backout`。不要直接刷新基线或删除历史记录。
