# stock-tui

## 目录结构
- `cmd/indicator-analyze` — 单标的深度技术面分析 CLI（tdx.go 调用 TDX HTTP 网关，-tdx 标志显式启用）
- `cmd/stockdb` — 数据库管理（screen/batch-save/rs-rank/backfill/backfill-date/backtest/backtest-portfolio/check-data/exright/repair-volratio/repair-scores/tag/list/history/hot）
- `cmd/watch` — 盘中实时监控 TUI（BubbleTea，读 `.holdings` 自动展示持仓行情）
- `cmd/holdings-report` — 每日持仓风险报告（读 `.holdings`：账户、止损合规窗口、明日 SAR/ST 预演、回本/下行频率、相关性与风险贡献、东财公告）
- `cmd/verify-apis` — 行情接口连通性与字段校验工具
- `main.go` — TUI 自选股行情入口（`go run .`）
- `internal/api` — 行情 API（`FetchStocks`/`FetchMinute`/`FetchDailyKline`/`proxy_kline` 解析 + 东财反限流；`fuyao.go` 同花顺扶摇客户端：除权事件/交易日历/异动原因/回测日K）
- `internal/analysis` — 技术面评分/信号/背离/PERF 引擎（cmd 共享，勿在 cmd 内再复制一套）
- `internal/backtest` — 回测引擎（`engine.go` 单信号回测 + `portfolio.go` 组合回测）
- `internal/indicator` — 技术指标计算引擎（`Calculate` 核心集 + CYQ 筹码分布 / CYC 成本均线 / TD Sequential 衍生指标）
- `internal/market` — 市场工具（代码规范化 `NormalizeCode`、涨跌停限幅 `PriceLimitPct`、ST 判定 `IsST`）
- `internal/holdings` — `.holdings` 解析与多账户按手数加权合并（`Load`/`Parse`/`Merge`，screen 与 watch 共用）
- `internal/screener` — 选股筛选引擎（Go screen 实现；末端降级、加仓闸门、止损与仓位口径都在此）
- `internal/snapshot` — `buildSnapshot` 快照构建。**batch-save / repair-scores / backfill-date 三者共用同一实现**，是「口径逐字段一致、无前视偏差」的来源
- `internal/store` — SQLite 存储层（snapshot/decision_log/instrument）
- `internal/ui` — BubbleTea UI 组件（TUI 渲染）
- `scripts/` — 每日更新/选股/日志生成/测试脚本；另含 `dividend-scan.py`（红利仓专用，全市场股息率扫描 + 分层筛选，`uv run` 执行，缓存在 `data/dividend-cache/`）
- `reports/` — 组合报告与板块分析输出
- `docs/journal/` — 每日复盘日志
- `docs/holdings-monitor/` — 持仓监控文档（含候选观察状态）
- `docs/daily-decision.md` — 每日操作**决策卡**（11-20 起约 60 行：纪律检查表 → 当日动作 → 指令执行率 → 账户与市场 → 待决定），**纯手动维护、不在任何脚本自动化范围内**；持仓/成本/止损变动时需与 `docs/journal/` 当日 journal.md 同步更新，否则两处口径会不一致。当日深度分析（止损全档、状态回测、相关性、PERF）写进 `docs/journal/YYYY-MM-DD/analysis.md`，**不再堆进决策卡**——决策卡 290 行期间清仓指令 31 个交易日只执行 3 次
- `docs/execution-log.md` — 累积型记录：逐笔执行记录、未执行指令的机会成本、已知数据问题（11-20 从决策卡迁出，按日追加）
- `docs/monthly-review/` — 月度对账单（`YYYY-MM.md`，按月归档）
- `docs/dividend-portfolio.md` — **红利仓**（5 万长期股息仓，独立于短线仓本金）。**刻意不写入 `.holdings`** —— 写进去会被 `stockdb screen` 按短线纪律输出「禁止加仓」等警示，而红利仓下跌时应加仓攒股数，两套规则方向相反。卖出依据只有「每股分红下调」，与 SAR/ST 破位无关
- `docs/reference/` — 技术文档与参考资料（`*-rules.md`/`snapshot-maintenance.md` 是从本文件移出的完整规则，按各章节指引读取）

### 盘中监控 TUI
- 命令：`go run ./cmd/watch`（或编译后的 `./watch`）
- 读取 `.holdings` 文件自动展示持仓实时行情、浮盈、技术面诊断
- 支持多账户（`#` 开头的注释行分隔）

## 行情数据
详见 `docs/reference/market-data-rules.md`（改数据源、量比、换手率、扶摇接入前必读）；接口字段见 `docs/reference/data-apis.md`。
- 主链路：腾讯 proxy `newfqkline` 前复权 → 失败回退东财全日K；`-tdx` 为显式备选。日K统一走 `api.FetchDailyKline`
- 单位：`Volume` 股、`Amount` 元（腾讯 `row[8]` 是万元）、换手率小数、`market_cap` 亿元
- **量比 = 当日量 / 前 5 日（不含当日）均量**，统一走 `analysis.VolRatio`；腾讯 qt **索引 49** 才是量比，46 是市净率；`qt[7]` 外盘、`qt[8]` 内盘
- 序列换手（CYQ 用）与 `snapshot.turnover_rate`（实时报价）是两套，勿混
- 三个日K源都只复权 OHLC，不复权 `Amount`/`Volume`；算 VWAP/CYC/CYQ 须先经 `api.QfqAmountCandles`
- 扶摇 Key 只读环境变量 `FUYAO_API_KEY`，绝不写进代码/日志/Git；只做补充，不替换主链路；其前复权（腾讯同）是差值法，长窗口收益率会偏

## 技术指标
详见 `docs/reference/indicator-rules.md`。**改 `internal/indicator`、`internal/analysis`，或做深度技术面解读前必读**（含各指标参数、极端行情口径、PERF 与有效性检验全文）。
- **每个维度只计一次票**：RSI/WR/KDJ-J/BIAS 同轴取最强一项；SAR/SuperTrend/Keltner 同源，不叠加；MACD 单独计票
- `WR` 正值口径，越大越超卖；DMI 为通达信口径（ADX = MA(DX,6)）；CYQ 只读量级，不读日间变化；CYQ/CYC/OBV 数值不落库
- **大趋势看 ST，移动止损看 SAR**；SAR+ST 双空 + score ≤ 44 → 硬清仓；SAR 空 ST 多 → 高危观察，破 ST 清仓；SAR 多 ST 空 → 只算弱势修复
- 选股表的 `⚠️SAR翻空`/`⚠️SAR/ST双空` 只表示线在现价上方；当日翻转看 CLI 的 `reversed=true` 或 `*`。SAR 刚翻转时距离过宽，改用贴身档
- 极端行情：连续涨跌停时超买超卖失去区分度，涨停打开后 SAR 必然翻空，此时以 ST 为准；RSI6 < 25 不代表必反弹；TD 只作弱参考，不进评分和硬门槛
- 单日 |涨跌| ≥ 8%、量比 ≥ 10 或 range20/60 分位 ≤ 5%/≥ 95%（CLI 打印 `NEWS_EVENT`）→ 先核实消息面，并注明技术面可靠性打折

## PERF 与评分有效性
- 评估标的前先查该股自身 PERF；显著性一律用 `analysis.WilsonBounds`，N 是信号边沿数，窗口重叠使有效样本更少
- 趋势方向与信号方向相反时 PERF 不适用
- 选股用 `COALESCE(score_adj, score_total)`；RS 是热榜池内百分位，不是全市场
- 🔴 **2026-10-15 有效性检验**：评分/RS/星级在热榜池内方向相反，**星级只作参考、仓位减半**；模型未改，勿据检验期结果直接加规则
- 每月重跑 `go run ./.scratch/ic`，**先 `rm /tmp/ic-kline-cache.json`**；不重叠截面 ≥ 20 个后按原协议重新判定

## 分析输出口径
- 描述行情/技术面时,**优先用 app 上能看到的量化指标和具体数值**,不要用"缩量/放量"这类模糊词——用户要能在 app 上对照确认。
- 量能一律说**量比**及其数值(如"量比 < 0.8"=原"缩量","量比 > 1.5"=原"放量"),需要时附均量参考值。
- 其他模糊措辞同理:能落到指标数值(RSI、MA、KDJ-J、BIAS 等)就给数值,而不是只给定性描述。
- ⚠️ **时点口径不可混**：报浮盈/浮亏百分比时须明确用哪个时点的成本——**减仓当时的成本**与**减仓亏损摊回后的成本**是两个数（实测 8-5 华安卖 8.18：按当时成本 9.465 ＝ **−13.6%**，按摊高后成本 10.110 ＝ **−18.9%**，差 5.3 个百分点，会误判当时的真实处境）。journal / 持仓监控 / 每日决策 / 月度对账一律标注口径
- **任何区间损益一律用市值法**（口径无关，不受成本摊薄影响）：`期末市值 − 期初市值 − 区间买入 + 区间卖出 + 税费`。单日、单周、单月同一公式
- **关键数字须多路径交叉验证**：同一损益至少用两条独立路径各算一遍（市值法 / 分标的加总 / 操作贡献分解 / FIFO 配对），结果不等即账目有误，不可只算一遍就写进文档

## 分时图渲染
- 非 boss 模式图表中,价格走势必须保持**单条连续 series**;不要按昨收线/开盘线/百分比线把价格拆成红绿多条 `NaN` series,否则穿越参考线时会断线。
- 参考线(昨收、开盘、+1%/-1% 等百分比标示线)只能作为**背景层**:先放参考线 series,最后放价格 series,让价格线在相交处拥有绘制优先级。
- 写法示例:
  ```go
  priceS := minutePrices(points)
  series := [][]float64{
      baselineSeries(len(points), baseline), // 背景参考线
      priceS,                                // 连续价格线最后画
  }
  colors := []asciigraph.AnsiColor{
      asciigraph.AnsiColor(183), // 参考线
      priceColor,                // 价格线
  }
  chars := []asciigraph.CharSet{
      asciigraph.CreateCharSet("┈"),
      asciigraph.DefaultCharSet,
  }
  ```
- 后续若要添加多个关键百分比标示线,按从背景到前景排序:百分比线/昨收线/开盘线在前,价格线永远最后;测试应断言价格 series 为连续原始价格序列。

## 持仓格式与浮盈计算
- 持仓以**手(1手=100股)**为最小单位。`.holdings` 文件格式：`代码:成本:手数`（如 `sh601138:65.490:2`）。支持 `#` 开头的注释行分隔多账户（如 `# 银河证券账户`），工具会自动跳过。
- 浮盈 = (今收 - 成本) × 手数 × 100。
- **解析与合并统一走 `internal/holdings`**（`Load`/`Parse`/`Merge`），`cmd/stockdb screen` 与 `cmd/watch` 共用，勿再各写一套。
  - **同一代码分散在多个账户会自动按手数加权合并**（如 sh600909 银河2手@8.965 + 国泰6手@9.465 → 8手@9.340）。**不要手工先算合并成本再传参**——手算四舍五入会引入误差（实测 sh512480 手工传 1.214 vs 精确 1.2136，浮盈差 1 元）。
  - **格式错误一律报错，不静默跳过**：持仓数字直接决定浮盈与仓位，跳过一行会让组合悄悄少算一笔且无任何症状。

## 月度对账（`docs/monthly-review/YYYY-MM.md`）
**对账前必读 `docs/reference/monthly-review-rules.md`**（红利、费用结算、残差排查）。
- 期初持仓从 `.holdings` 的 git 历史取，禁止用记忆或反推
- 券商加权口径下「已实现 + 浮动变化」会重复计算，只有 FIFO 可相加
- 费用栏 `--` ＝ 尚未结算，不是无费用

## 技术面分析 CLI
- 深度技术面分析优先用固定命令 `go run ./cmd/indicator-analyze <代码>`；不要再写一次性 `cmd/<name>/main.go`。
- `indicator-analyze` 数据流：
  - **纯分析模式（无 `-save` 无 `-tdx`）**：`api.FetchDailyKline`——腾讯 **proxy `newfqkline` 前复权**为主（换手/Amount/振幅口径见 `market-data-rules.md`），失败回退东财全日K；与落库口径一致
  - **`-save` 模式**：同上 HTTP 路径（避免批量时 TDX 握手开销）；评分走 `internal/analysis`
  - **`-tdx` 模式**（含 `-save -tdx`）：显式启用 TDX HTTP 网关（`tdxhub.icfqs.com:7615/TQLEX`），通过 `PBFXT` Entry 获取前复权 OHLC + Amount + Volume + 换手率。价格已前复权，不存在不复权断崖问题。作 HTTP 主路径(腾讯/东财)之外的独立备选数据源。
- 快速提取关键字段：`go run ./cmd/indicator-analyze <code> 2>/dev/null | grep -E "SCORE|TD_NOW|SAR_KELT|DIVERGENCE|PERF|CYQ"`
- 批量落库：`go run ./cmd/stockdb batch-save -P 4`（并行拉数 + 串行写库，全池约 90 秒；完整流程见「每日更新」）
- 多因子选股筛选：**已统一为 Go 实现**（类型安全、性能更优）
  - **推荐**：`go run ./cmd/stockdb screen --capital 80000`（**省略 `--holdings` 时自动读取 `.holdings` 并合并多账户重复持仓**）或快捷脚本 `./scripts/screen-stocks.sh --capital 80000`
  - 旧版 Python `screen-stocks.py`/`test_screen_stocks.py` 已删除，选股与测试一律以 Go screen(`cmd/stockdb screen` + `internal/screener`)为准
  - 临时覆盖持仓才需显式传参：`--holdings sh601138:65.490:2,sh600522:25.008:1`（优先于文件）；`--holdings-file` 可指定非默认路径
  - `.holdings` 不存在时按无持仓处理（仅筛候选），不报错
  - `--max` 默认值为**持仓数+7**（动态计算），可手动指定固定上限
  - `--dry-run` 临时查询不写 decision_log（正式落库每日一次即可）；`--capital 68000` 输出候选建议仓位（单笔风险1%/止损距离）
  - 持仓须先 `-save` 落库，否则显示"无快照数据"

## snapshot 加列同步清单（缺一即漏）
1. `internal/store/store.go`：Snapshot struct → CREATE TABLE → ALTER 容错列表 → SaveSnapshot 四子处（列名/占位符/**ON CONFLICT DO UPDATE**/参数顺序；漏 DO UPDATE 同日重跑会**静默保留旧值**）
2. `internal/store/store_test.go`：迁移测试 SELECT + round-trip 直查 SQL（`History()` 不含新列，不能靠它）+ 同日二次 save 覆盖用例
3. Go screen：`internal/screener` 的 snapshot SELECT 与 `rows.Scan` 缺列会报错，补对应字段断言（行号会漂，以 SELECT 列清单为准）
4. 全量重跑 `-save` 后新列才有值；重跑前备份：`cp data/stock.db data/stock.db.bak-$(date +%Y%m%d-%H%M)`

## decision_log 表结构关键点
- 字段名：`log_date`（非 `date`）、`outcome_pct`（结算涨跌幅）、`outcome_date`（结算日）、`correct`（是否正确）
- 查询示例：`SELECT log_date, code, tier, outcome_pct FROM decision_log WHERE log_date='2026-06-18';`
- 回填条件：信号日后满 10 个交易日 snapshot 数据
- ⚠️ **`backfill` 输出的分层胜率表不可直接引用**：`correct` 判据是 `pct > 0`（**绝对收益，不扣大盘**，`cmd/stockdb/main.go:283`），且样本高度不独立——实测 ⭐⭐⭐ 48 条中 **47 条挤在 9 个交易日、28 只标的**，前向窗口重叠，实质是「对一段行情的一次观察」而非 48 次试验
  - 引用前三步：① 用 `COUNT(DISTINCT log_date)`/`COUNT(DISTINCT code)` 看有效样本；② **与同期全池基准对照**（同法算全池 53.4%/+4.22%，⭐⭐⭐ 为 85.4%/+18.05%，**超额才是信号**）；③ 确认各层时间窗口一致——持仓层覆盖到 08-13、⭐⭐⭐ 停在 07-14（避开 7 月下跌），**直接相减无意义**

## snapshot 表
**补历史日、修数据、直接写 SQL 前必读 `docs/reference/snapshot-maintenance.md`。**
- 日期列是 `trade_date`；**无 `name` 列**（JOIN `instrument`）、**无 `open` 列**；多空列为 `sar_long`/`supertrend_long`
- 逐日累积，不是历史K线；`low20`/`obv_up3` 必须落库，禁止用 snapshot 反查
- 漏跑某天用 `stockdb backfill-date --date`，之后必须 `repair-scores --all`（统一前复权基准），再对全部交易日重跑 `rs-rank --date`
- 顺序固定：`repair-volratio` → `repair-scores`；`batch-save` → `rs-rank`，反了会静默缺数据

## 回测系统
口径与已知偏差见 `docs/reference/backtest-rules.md`（改 `internal/backtest` 或引用回测数字前必读）。
- `go run ./cmd/stockdb backtest [--start YYYY-MM-DD] [--days N] [--signals "…"]`；`backtest-portfolio [--capital 100000] [--max-positions 5]`（只做多）
- 引用结果用 `--price-source fuyao`：默认 snapshot 口径会因标的掉出热榜提前平仓，低估亏损
- 有效结果过滤：`exit_date IS NOT NULL AND exit_date != ''`

## Go 项目约定
- 模块名：`stock-tui`（`go.mod` 中定义，import 路径用此）
- 新增外部依赖需 `go get <package>`（如 `github.com/google/uuid`）
- Store 暴露底层连接：添加 `func (s *Store) DB() *sql.DB { return s.db }` 供其他包使用
- 从项目外 `import "stock-tui/internal/*"` 会在 Go 1.26+ 被 `internal` 限制拒绝。解法：`/tmp/probe-xxx` 下创建独立 go.mod, 用 `replace stock-tui => /absolute/project/path` 引用; 或直接复制算法代码。

## 测试
- Go：`go test ./...`；提交前对改动的 Go 文件跑 `gofmt -w`
- Python：`uv run scripts/dividend-scan-test.py`（91 条判据单元测试，含 L1 回归）；改动 `dividend-scan.py` 的筛选判据后必跑

## 每日更新
完整流程、字段速查与选股表口径见 `docs/reference/daily-journal-rules.md`（写日志、改 `internal/screener` 前必读）。**顺序不可调整**：
```bash
./scripts/import-hot-stocks.sh                    # 0. 必须第一步；返回过少时会自动跳过
go run ./cmd/stockdb batch-save -P 4              # 1. ⚠️ -n 是日K根数，不是股票数，勿传
go run ./cmd/stockdb rs-rank                      # 2. 必须在 batch-save 之后
go run ./cmd/stockdb backfill                     # 3. 回填决策
go run ./cmd/stockdb check-data                   # 3.1 数据质量
go run ./cmd/stockdb exright --codes sh601166,sh600036  # 3.2 除权预警（红利仓不在 .holdings）
./scripts/screen-stocks.sh --capital <短线仓总资产>  # 4. 正式落库每日一次，临时查询加 --dry-run
./scripts/gen-journal.sh                          # 5. 生成日志，须在正式 screen 之后
go run ./cmd/holdings-report -cash <可用资金> -stops 代码:挂单价,…  # 6. 持仓风险数字，直接引用，勿再复制 .scratch 旧脚本
```
- 日志 `docs/journal/YYYY-MM-DD/journal.md`：昨日复盘 / 持仓 / 明日计划 / 候补；深度分析进同目录 `analysis.md`；同步更新 `docs/daily-decision.md` 与 `docs/holdings-monitor/`
- **持仓纪律三条**（`internal/screener` 自动输出）：收盘浮亏 ≥ 8% 离场；持有满 7 个交易日仍未盈利离场；任何浮亏禁止加仓
- 止损合规：÷ATR ≥ 1.3 且敞口 ≤ 1% 预算，两道都要过；都不过说明仓位过大，**不要靠换止损口径算合规**
- 涨跌停一律用 `market.PriceLimitPct`，不可硬编码 ±9.5；ST 一律排除
