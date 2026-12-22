# snapshot 表维护与历史数据修复

> 2026-12-22 从 `CLAUDE.md` 原文移出；`CLAUDE.md` 只保留必须随时知道的规则。改口径时两处同步。

### ⚠️ 数据修复提醒（2026-07-17）
2026-07-17 提交 `668d452` 修正了 Amount 单位换算（`row[8]` 万元→元 ×10000）。在此之前的 `-save` 数据 Amount 偏小约 10000 倍，影响 CYC VWAP 和 CYQ avgPrice。**必须全量重跑 `batch-save -P 4` 修复历史数据。**验收：任选活跃股 CLI 看 `CYC5` 应贴近现价（误当元时 CYC≈0.0x）。

## snapshot 表结构关键点
- 字段名：`trade_date`（非 `date`）、`sar_long`/`supertrend_long`（非 `sar_stance`）、下划线命名（snake_case）
- ⚠️ **无 `name` 列**——标的名称须 `LEFT JOIN instrument i ON i.code=s.code`，直接 `SELECT name FROM snapshot` 报 `no such column`
- ⚠️ **无 `open` 列**——只有 `low`/`high`/`close`/`amplitude`；要开盘价须走 `api.FetchDailyKline` 或腾讯 proxy，不能查库
- 已有 `low`/`high`/`amplitude`/`inside_vol`/`outside_vol` 字段(struct/CREATE TABLE/ALTER 容错/SaveSnapshot 四子处同步)；回测盘中止损/止盈读 `COALESCE(low, close)` 与 `COALESCE(high, close)`(`internal/backtest` 的 `getPriceRange`)，旧行缺失时回退 close
- **`low20`/`obv_up3` 必须落库，禁止用 snapshot 历史反查**：snapshot 逐日累积且股票池逐步扩张，反查得到的窗口远短于 20 日。2026-07-25 实测 645 只中仅 36 只(5.6%)有满 20 日数据，58% 不足 6 日——sh513260 因此显示止损 -0.2%，真实应为 -8.1%。两列由 `-save` 从完整 800 根日K算好(`analysis.RangeLowHigh` / `analysis.OBVUp3Day`)，screener 直接读列
- 数据是**逐日累积**的（每次 `-save`/`batch-save` 仅写当日快照），**不是**一次性回填历史 K——`stockdb backtest` 需多日 snapshot 才有 `exit_date`；数据不足时 `exit_date` 为空。个股历史信号敏感度用 CLI `PERF`（实时 800 根日K），不依赖 snapshot 长序列
- **漏跑某天补不回来**：`batch-save` 只写日K最后一根对应的当日快照，隔天再跑也只写当天。补历史日用 **`go run ./cmd/stockdb backfill-date --date YYYY-MM-DD [-P 4] [--dry-run]`**（2026-08-01 新增；当时 07-20 全池缺失 555 只，即由此补回）
  - 与 `repair-scores` 的分工：后者遍历 snapshot **已有行**重算，缺失日一行都没有故不会被处理；`backfill-date` 从**相邻交易日标的集合的并集**反推当日应有的股票池（不用 `instrument` 表——它反映"现在"的池子，会漏掉当时在池、之后被热榜清理的标的）
  - 口径与当日 `batch-save` 一致：同样是 `truncateKline` 截断到目标日后调用**同一个** `buildSnapshot`，天然无前视偏差
  - **不写 instrument**（避免把已清理的标的加回池子）；**不填 `turnover_rate`/`market_cap`/`pe`/`inside_vol`/`outside_vol`**（实时行情字段，历史不可追溯）；补"部分缺失"的日子时会经 `applyPreserved` 保留已有行的这些字段，不会清零
  - **补完必须单独补算 RS**：`rs20/60/120` 不在 `SaveSnapshot` 写入列内，补出来的行该列为 NULL。用 `go run ./cmd/stockdb rs-rank --date YYYY-MM-DD`（不带 `--date` 时只排最新交易日，补不了历史日）
- **2026-08-01 已补齐的残缺日**：07-20(0→555)、07-13(218→601)、07-14(242→632)、07-15(148→768)、06-22~06-30(138~229→386~490)。⚠️ **06-19 不是交易日**（端午假期，日K 从 06-18 直接跳到 06-22），此前误判为"数据空洞"，`backfill-date` 会正确跳过它
  - **补跑只跑一轮**：股票池取相邻交易日**并集**，只增不减，多轮迭代会让池子单调膨胀（07-15 已达 768，超过相邻的 632/423），反而偏离当时真实的热榜池
- 🔴 **前复权基准漂移：补完历史日必须跟一次 `repair-scores --all`**
  - 前复权价是**相对最新价倒推**的，标的每次除权除息，其**全部历史前复权价整体下移**。因此"今天重算的历史行"与"当时写入的历史行"分属两套基准
  - 只补部分日期会造成**两套基准混合**，在序列上产生**人为跳空**。2026-08-01 实测 sh600863（每股分红 0.22 元）：补跑过的 06-30 是新基准 4.48、未补的 07-01 是旧基准 4.85，序列显示 +8.3%，而真实为 4.48→4.63(+3.35%)。**`backtest` 用 snapshot 的 close 算收益，会把这个假跳空当成真实涨幅**
  - `score_total` 不受影响（基于相对关系），受影响的是 `close` 及依赖它的一切计算
  - 修复：`go run ./cmd/stockdb repair-scores --all -P 4`（1173 只 / 17462 行约 4 分钟）把全库统一到今日基准，**之后必须重排全部交易日的 RS**（ret20 已变）。回测本就需要连续前复权序列，全库统一才是正确终态
  - 检测：`sqlite3 data/stock.db "ATTACH '备份.db' AS old; SELECT COUNT(*) FROM snapshot s JOIN old.snapshot o ON o.code=s.code AND o.trade_date=s.trade_date WHERE s.close != o.close;"` —— 但**只能查出重叠行**，补跑新增行引发的不一致查不到（实测备份对比只发现 6 只，全库重算实际修正了 17 只），故不要依赖检测，直接全量重算
  - **免备份检测**（无需旧库、可覆盖全部行）：`LAG(close) OVER (PARTITION BY code ORDER BY trade_date)` 算出的环比涨幅与 `change_pct` 相减，差值即漂移量。⚠️ **它测的是「基准是否一致」，不是「有没有除权」**——全为 0 只能说明该期间**没有混合基准**，**不能推出无除权**。原因：若 close 是统一基准的前复权序列，除权日的历史价整体下移 D，`(close[i]−close[i−1])/close[i−1]` 与交易所口径的 `change_pct` **恒等**，drift 天然为 0。2026-08-25 曾据此误判「大唐 8 月无除权」，属方法误用
    - ⚠️ **该检测有伪阳性**：snapshot 逐日累积、股票池逐日变动，某只标的中间缺日时 `LAG` 会**跨日取值**，涨幅天然对不上。**须用交易日序号过滤**——`ROW_NUMBER() OVER (ORDER BY trade_date)` 之差为 1 才是相邻交易日。2026-08-27 全库统一后初查 **467 行「漂移」，过滤后真漂移 0 行**
  - **首选 `go run ./cmd/stockdb exright --pool`**：列出 snapshot 区间内发生除权的标的，并逐个按「除权日 vs 前一相邻交易日」复核漂移，只报真实跳空（2026-11-19 实测：区间内除权 218 只，复核后仍有跳空 7 处，全部在 10-15 全库统一之后，如大洋电机 10-30 序列 −10.99% vs 实际 −10.01%）。下面的手工方法仅在无 Key 时使用
  - **验证有无除权用不复权 vs 前复权对比**（腾讯 proxy，`qfq` 与 `bfq` 各拉一次，比较同日收盘价之差；差额发生跳变的那天即除权日，跳变量 ＝ 每股分红/送转影响）：
    ```bash
    for fq in qfq bfq; do curl -s "https://proxy.finance.qq.com/ifzqgtimg/appstock/app/newfqkline/get?_var=k&param=sh601991,day,,,60,${fq}" | sed 's/^[^=]*=//' > /tmp/tx_$fq.json; done
    # qfq 取 data.<code>.qfqday，bfq 取 data.<code>.day，row[2] 为收盘价；差额恒定＝无除权
    ```
    实测 2026-08-25：大唐 sh601991 在 2026-06-02~08-25 共 60 个交易日内差额恒为 0.0000，确认无除权
- **`rs-rank` 必须在 `batch-save` 之后跑，顺序反了会导致 RS 覆盖不全**：rs-rank 只排它执行时该日已存在的行，之后再写入的行 `rs20` 保持 0/NULL。2026-08-01 实测 06-18 有 354 行却只有 61 只排过名（17%）、07-16 是 184/423(43%)。排查与修复：
  ```bash
  # 查覆盖率异常的日子
  sqlite3 data/stock.db "SELECT trade_date, COUNT(*) n, SUM(CASE WHEN rs20>0 THEN 1 ELSE 0 END) ranked FROM snapshot GROUP BY trade_date HAVING 100.0*ranked/n < 90;"
  # 全量重排（幂等，纯 SQL，几秒完成）
  for d in $(sqlite3 data/stock.db "SELECT DISTINCT trade_date FROM snapshot ORDER BY trade_date;"); do go run ./cmd/stockdb rs-rank --date "$d"; done
  ```
- 查看数据范围：`sqlite3 data/stock.db "SELECT MIN(trade_date), MAX(trade_date), COUNT(DISTINCT trade_date) FROM snapshot;"`

## decision_log 表结构关键点
- 字段名：`log_date`（非 `date`）、`outcome_pct`（结算涨跌幅）、`outcome_date`（结算日）、`correct`（是否正确）
- 查询示例：`SELECT log_date, code, tier, outcome_pct FROM decision_log WHERE log_date='2026-06-18';`
- 回填条件：信号日后满 10 个交易日 snapshot 数据
- ⚠️ **`backfill` 输出的分层胜率表不可直接引用**：`correct` 判据是 `pct > 0`（**绝对收益，不扣大盘**，`cmd/stockdb/main.go:283`），且样本高度不独立——实测 ⭐⭐⭐ 48 条中 **47 条挤在 9 个交易日、28 只标的**，前向窗口重叠，实质是「对一段行情的一次观察」而非 48 次试验
  - 引用前三步：① 用 `COUNT(DISTINCT log_date)`/`COUNT(DISTINCT code)` 看有效样本；② **与同期全池基准对照**（同法算全池 53.4%/+4.22%，⭐⭐⭐ 为 85.4%/+18.05%，**超额才是信号**）；③ 确认各层时间窗口一致——持仓层覆盖到 08-13、⭐⭐⭐ 停在 07-14（避开 7 月下跌），**直接相减无意义**
