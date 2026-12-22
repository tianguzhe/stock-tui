# 行情数据源与口径

> 2026-12-22 从 `CLAUDE.md` 原文移出；`CLAUDE.md` 只保留必须随时知道的规则。改口径时两处同步。

## 行情数据
- `internal/api` 封装行情 API（实时报价 `FetchStocks`、分时 `FetchMinute`、**日K获取 `FetchDailyKline`**——proxy 前复权 + 东财 fallback + TDX 换手率兜底，共享层消除 cmd 间重复）。
- `internal/analysis` 技术面评分引擎（`ScoreResult`/`EvalSignals`/`Divergence`/`Performance`/`ApplyPerfAdaptive`/`LateStagePenalty` + 共用工具函数），从 cmd 共有逻辑中抽取。
- 接口文档见 `docs/reference/data-apis.md`(腾讯/东财/新浪 OHLC 字段顺序、`sh`/`sz`/`bj` 前缀映射、换手率字段均已更新)。
- `FetchStockInfo` 通过 `push2.eastmoney.com/api/qt/stock/get` 获取基本面：f127(行业) f128(地区板块) f162(PE) f167(PB) f189(上市日期)。

### 数据源优先级与口径（2026-07 更新）
- **默认 / `-save`**：**HTTP 前复权主力**——腾讯 **proxy `newfqkline` 前复权**为主（量单位**手**×100 转股；`row[7]`=**换手率%**→小数；`row[8]`=**成交额万元**→×10000 转元；`row[6]` 恒为 `{}` 无业务值；**振幅**不在 K 行，本地 `(H-L)/昨收×100`）。换手优先用 proxy `row[7]`，全 0 时才东财 f61 / TDX 流通股本兜底。**腾讯失败 → 东财全日 K fallback**（`push2his`，Amount 已是元 + 换手 + 振幅 f58）。东财请求需带 `Referer` + 完整 UA + 反限流重试；批量 worker 建议 `DisableKeepAlives: true`。字段布局与实测见 `docs/reference/data-apis.md`。
- **量比 `vol_ratio`**：优先腾讯 proxy qt 实时量比（`VolRatioRT`，**qt 索引 49**）；`<=0` 或缺 qt（东财 fallback）时回退 `analysis.VolRatio`。**两条路径现为同一口径**（不再是"接近但非同一指标"）；score/screener 用落库 `vol_ratio`。阈值不变（0.8 / 1.5）。
  - **口径定义**：`量比 = 当日成交量 / 前 5 日（不含当日）平均成交量`。经实测反解腾讯 qt[49]，5 只标的全部吻合到小数点后两位（东材 0.767/0.77、工行 0.694/0.69、农行 0.792/0.79、华安 1.081/1.08、华天 0.958/0.96）
  - ⚠️ **不是 `Volume/MA20`**：窗口是 5 不是 20，且**不含当日**。旧实现用 MA20（含当日），工行实测 0.758 vs 真值 0.69 差 10%。所有量比判断（`batch-save` / CLI 顶部 / `EvalSignals` / CLI 近15日行的放量缩量标签）统一走 `analysis.VolRatio`，改一处即全体同步
  - **历史脏数据回填**（两步，顺序不可颠倒）：
    1. `go run ./cmd/stockdb repair-volratio [--dry-run]` —— 重算历史 `vol_ratio`。`inside_vol`/`outside_vol` 是当日实时盘口、历史不可追溯，受影响历史行一律置 NULL（不保留方向颠倒的值）
    2. `go run ./cmd/stockdb repair-scores [--dry-run] [--all]` —— **按完整日K重算历史行的全部指标与评分**。仅修 `vol_ratio` 不够：score 的 Volume 分项、`EvalSignals` 的 BreakBull/BreakBear、以及派生的 PERF 与 `score_adj` 都基于量比。实现上把 KlineData 截断到目标交易日后调用**同一个** `buildSnapshot`，故口径与当日 batch-save 逐字段一致，且天然无前视偏差。`turnover_rate`/`market_cap`/`pe`/`inside_vol`/`outside_vol` 沿用原值（实时数据不可重现），`rs20/60/120` 不在写入列内故不受影响。幂等，可重复执行
  - ⚠️ **索引 46 是市净率 PB，不是量比**（2026-07-25 修正，此前一直取错）。个股 PB 在 1~7 量级，远高于 `VolSurge`=1.5 / `VolStrong`=2.0，导致几乎所有个股被判成"放量"；ETF 无 PB 返回 `0.00` 恰好触发本地回退而显示正常，使错误只出现在个股上、长期隐蔽。字段定位锚点：`[47]`/`[48]` 精确等于昨收×1.1/×0.9。已由东财 `f50`(量比)/`f167`(市净率)/`f49`(外盘)/`f161`(内盘) 逐位交叉验证，见 `docs/reference/data-apis.md`
  - ⚠️ **内外盘方向**：`qt[7]` 是**外盘(主动买)**、`qt[8]` 是**内盘(主动卖)**，此前两者颠倒（东财 `f49`/`f161` 已验证）
- **两套换手率（勿混）**：
  - **序列换手**（CYQ 用）：proxy `row[7]` %→小数，或东财 f61 / TDX 流通股本兜底；按日对齐 K 线。
  - **`snapshot.turnover_rate`**（落库展示）：来自 `api.FetchStocks` **实时报价**当日换手，不是 K 线序列最后一根。选股/日志读库用实时；筹码计算用序列。
	- **`-tdx` 显式启用 TDX HTTP 网关**(`http://tdxhub.icfqs.com:7615/TQLEX`)：通过 `PBFXT` Entry 获取前复权 OHLC + Amount + Volume + 流通股本(本地算换手率)；通过 `PBHQInfo` Entry 获取流通股本(换手率兜底)。价格已前复权，不存在不复权断崖问题。作 HTTP 主路径(腾讯/东财)之外的独立备选。
	- tdx 网关代码映射：sh→`setcode=1`(沪), sz→`setcode=0`(深), bj→`setcode=2`(北)。
	- tdx 网关日K 返回**按日期升序**(最旧在前、最新在后)。
	- tdx 网关换手率兜底：`PBHQInfo.ExtInfo.LTGB`(流通股本,单位万股) → `turnover = Volume(股) / (LTGB×10000)`。
	- tdx 网关 PBHQInfo 响应中 Volume/Inside/Outside 为 JSON 字符串（非 float），解析时注意类型。
	- TDX HTTP 网关无需 Token 即可调用 PBHQInfo/PBFXT 基础行情接口。
	- tdx 网关支持港股：setcode=31（`Code` 裸码，不加 `hk` 前缀）。
	- Proxy 与 TDX 网关交叉验证：OHLC 完全一致(max diff=0.00%)，个股换手率偏差 <0.01%。

### 同花顺扶摇 API（`internal/api/fuyao.go`，2026-11-19 接入）
- **Key 只读环境变量 `FUYAO_API_KEY`**（`~/.zshrc` 里 export），绝不写进代码/配置/日志/Git；未设置时各功能打印「跳过」而不报错。文档 `github.com/Hithink-Tech-Org/Financial-API`
- **只做补充，不替换腾讯主链路**：日K 800 根与腾讯逐根一致（偏差 ≤0.23% 来自腾讯前复权价四舍五入到 0.01），但**没有换手率、内外盘、流通股本**，也没有港股
- 用途：① `stockdb exright` 除权预警 + 区间应收红利 + snapshot 基准断点复核；② `check-data` §7 交易日历全区间完整性；③ CLI `NEWS_EVENT`/`NEWS_ANOMALY` 当日异动原因；④ `backtest --price-source fuyao` 连续日K
- ⚠️ **前复权是差值法**（前复权价 = 不复权价 − 累计每股分红），**腾讯 proxy 也是**，不是等比：招行 2023-08 价格比等比法低 3.4%，茅台 2015 为负数。10 日窗口可忽略，长窗口/高分红标的的收益率会被高估
- ⚠️ 个股 `adjust=forward` **按送转调整成交量、不调整成交额**，`Amount/Volume` 不能直接当前复权 VWAP（与 `QfqAmountCandles` 前提不同）
- ⚠️ **ETF/LOF 必须走基金接口**（A 股接口报 `Unknown thscode`），且**基金接口忽略 `adjust=none`**；复权事件接口不含基金
- ⚠️ 复权事件接口在区间内无事件时回 `3002 No adjustment events`，是合法空结果；异动解读**只有当日快照**；交易日历只覆盖近一年；历史热榜每日只有前 30 名，**重建不了约 400 只的股票池**
