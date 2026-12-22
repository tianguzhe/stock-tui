// holdings-report prints the daily risk numbers for every position in .holdings:
// account totals, compliant stop window, next-day SAR/ST scenarios, base rates,
// correlation / risk contribution and fresh exchange announcements.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"stock-tui/internal/analysis"
	"stock-tui/internal/api"
	"stock-tui/internal/holdings"
	"stock-tui/internal/indicator"
)

const (
	bars       = 800
	corrDays   = 40
	minStopATR = 1.3 // closer stops are hit by ordinary intraday noise
)

type position struct {
	code, name   string
	shares, cost float64
	k            api.KlineData
	rs           []indicator.Result
	close, prev  float64
	atr, value   float64
	rets         []float64
}

func main() {
	file := flag.String("holdings-file", ".holdings", "持仓文件")
	cash := flag.Float64("cash", -1, "短线仓可用资金（必填，取 App 实数）")
	stopArg := flag.String("stops", "", "当前挂单 代码:价格,…")
	flag.Parse()
	if err := run(*file, *cash, *stopArg); err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		os.Exit(1)
	}
}

func run(file string, cash float64, stopArg string) error {
	if cash < 0 {
		return fmt.Errorf("必须用 -cash 指定可用资金：它决定 1%% 预算，不能默认")
	}
	stops, err := parseStops(stopArg)
	if err != nil {
		return err
	}
	raw, err := holdings.Load(file)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 20 * time.Second}
	var ps []*position
	for _, h := range holdings.Merge(raw) {
		p, err := load(client, h)
		if err != nil {
			return err
		}
		ps = append(ps, p)
	}
	if len(ps) == 0 {
		return fmt.Errorf("%s 没有持仓", file)
	}
	for _, p := range ps {
		// A suspended stock would silently misalign returns and today's P&L.
		if a, b := lastDate(p), lastDate(ps[0]); a != b {
			return fmt.Errorf("最新K线日期不一致: %s %s, %s %s", p.code, a, ps[0].code, b)
		}
	}
	budget := printAccount(ps, cash)
	for _, p := range ps {
		printPosition(p, stops[p.code], budget)
	}
	printRisk(ps, budget)
	printAnnouncements(client, ps)
	return nil
}

func lastDate(p *position) string { return p.k.Dates[len(p.k.Dates)-1] }

func load(client *http.Client, h holdings.Holding) (*position, error) {
	k, err := api.FetchDailyKline(client, h.Code, bars)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", h.Code, err)
	}
	n := len(k.Candles)
	if n < 120 {
		return nil, fmt.Errorf("%s 只有 %d 根日K，不足以统计", h.Code, n)
	}
	p := &position{code: h.Code, name: k.Name, shares: float64(h.Shares * 100), cost: h.Cost, k: k, rs: indicator.Calculate(k.Candles)}
	p.close, p.prev, p.atr = k.Candles[n-1].Close, k.Candles[n-2].Close, p.rs[n-1].ATR.ATR14
	p.value = p.close * p.shares
	for i := n - corrDays; i < n; i++ {
		p.rets = append(p.rets, k.Candles[i].Close/k.Candles[i-1].Close-1)
	}
	return p, nil
}

func parseStops(s string) (map[string]float64, error) {
	m := map[string]float64{}
	if strings.TrimSpace(s) == "" {
		return m, nil
	}
	for _, x := range strings.Split(s, ",") {
		code, price, ok := strings.Cut(strings.TrimSpace(x), ":")
		v, err := strconv.ParseFloat(price, 64)
		if !ok || err != nil || v <= 0 {
			return nil, fmt.Errorf("挂单格式错误 %q，应为 代码:价格", x)
		}
		m[code] = v
	}
	return m, nil
}

// stopWindow returns the price range where a stop both survives noise (>= 1.3 ATR)
// and loses at most the budget. lo > hi means the position is too large for any stop.
func stopWindow(cl, atr, shares, budget float64) (lo, hi float64) {
	return cl - budget/shares, cl - minStopATR*atr
}

func compliant(v, lo, hi float64) bool { return v >= lo && v <= hi }

func printAccount(ps []*position, cash float64) float64 {
	var mv, prev, cost, open float64
	for _, p := range ps {
		mv += p.value
		prev += p.prev * p.shares
		cost += p.cost * p.shares
		open += p.k.Candles[len(p.k.Candles)-1].Open * p.shares
	}
	total := mv + cash
	budget := total / 100
	fmt.Printf("== 账户 %s\n总资产 %.2f 市值 %.2f 仓位 %.2f%% 1%%预算 %.2f\n", lastDate(ps[0]), total, mv, 100*mv/total, budget)
	fmt.Printf("当日 %+.2f (%+.2f%%) 浮盈 %+.2f (%+.2f%%) 开盘清仓差 %+.2f\n", mv-prev, 100*(mv/prev-1), mv-cost, 100*(mv/cost-1), open-mv)
	fmt.Println("（当日损益按区间内无成交计算；除权日须另计分红）")
	return budget
}

func rate(k, n int) string {
	if n == 0 {
		return "无样本"
	}
	w := 100 * float64(k) / float64(n)
	lo, hi := analysis.WilsonBounds(w, n)
	return fmt.Sprintf("%.0f%% [%.1f, %.1f] n=%d", w, lo, hi, n)
}

func printPosition(p *position, stop, budget float64) {
	cs, n := p.k.Candles, len(p.k.Candles)
	last, r := cs[n-1], p.rs[n-1]
	lo, hi := stopWindow(p.close, p.atr, p.shares, budget)
	fmt.Printf("\n== %s %s 收%.3f (%+.2f%%) 开%.3f 高%.3f 低%.3f 量比%.2f\n", p.code, p.name, p.close, 100*(p.close/p.prev-1), last.Open, last.High, last.Low, p.k.VolRatioRT)
	fmt.Printf("  %.0f股 @%.3f 浮盈 %+.2f (%+.2f%%) 当日 %+.2f 1ATR %.2f (%.2fx)\n", p.shares, p.cost, p.value-p.cost*p.shares, 100*(p.close/p.cost-1), (p.close-p.prev)*p.shares, p.atr*p.shares, p.atr*p.shares/budget)
	fmt.Printf("  SAR %.3f %s ST %.3f %s ADX %.1f PDI/MDI %.1f/%.1f MACD柱 %+.4f\n", r.SAR.Value, side(r.SAR.Long), r.SuperTrend.Value, side(r.SuperTrend.Long), r.DMI.ADX, r.DMI.PDI, r.DMI.MDI, r.MACD.Histogram)
	fmt.Printf("  合规窗口 [%.3f, %.3f]%s 合规上限 %.0f股 100股窗口 [%.3f, %.3f]\n", lo, hi, map[bool]string{true: " 空集"}[lo > hi], budget/(minStopATR*p.atr), p.close-budget/100, hi)
	for _, l := range []struct {
		name string
		v    float64
	}{{"当前挂单", stop}, {"SAR", r.SAR.Value}, {"ST", r.SuperTrend.Value}, {"BOLL下", r.BOLL.Lower}, {"Kelt下", r.Keltner.Lower}, {"D20低", r.Donchian.Lower20}, {"D55低", r.Donchian.Lower55}} {
		if d := p.close - l.v; l.v > 0 && d > 0 {
			fmt.Printf("    %-6s %.3f 距%.2f%% ÷ATR %.2f 敞口 %.2f (%.2fx) %s\n", l.name, l.v, -100*d/p.close, d/p.atr, d*p.shares, d*p.shares/budget, map[bool]string{true: "合规", false: "不合规"}[compliant(l.v, lo, hi)])
		}
	}
	var swings []string
	for i := 3; i < n-3; i++ {
		// 100-share window when the full position has none, so there is still a reduce-to level.
		l, floor := cs[i].Low, lo
		if lo > hi {
			floor = p.close - budget/100
		}
		if compliant(l, floor, hi) && l <= math.Min(low(cs[i-3:i]), low(cs[i+1:i+4])) {
			swings = append(swings, fmt.Sprintf("%s %.3f", p.k.Dates[i], l))
		}
	}
	fmt.Println("  窗口内摆动低点(近5):", strings.Join(swings[max(0, len(swings)-5):], " | "))
	for _, m := range []float64{-2, -1.3, -1, 0, 1, 2} {
		c := p.close + m*p.atr
		next := append(append([]indicator.Candle{}, cs...), indicator.Candle{Open: p.close, High: math.Max(p.close, c), Low: math.Min(p.close, c), Close: c, Volume: last.Volume, Amount: last.Amount})
		x := indicator.Calculate(next)[n]
		fmt.Printf("  明日 %+.1fATR=%.3f → SAR %.3f %s ST %.3f %s\n", m, c, x.SAR.Value, side(x.SAR.Long), x.SuperTrend.Value, side(x.SuperTrend.Long))
	}
	printBaseRates(p, stop)
}

func side(long bool) string {
	if long {
		return "多"
	}
	return "空"
}

func low(cs []indicator.Candle) float64 {
	v := math.Inf(1)
	for _, c := range cs {
		v = math.Min(v, c.Low)
	}
	return v
}

func high(cs []indicator.Candle) float64 {
	v := math.Inf(-1)
	for _, c := range cs {
		v = math.Max(v, c.High)
	}
	return v
}

func printBaseRates(p *position, stop float64) {
	cs, rs, n := p.k.Candles, p.rs, len(p.k.Candles)
	same := func(i int) bool {
		return rs[i].SAR.Long == rs[n-1].SAR.Long && rs[i].SuperTrend.Long == rs[n-1].SuperTrend.Long
	}
	var back, drop, tot, episodes int
	next := 0
	for i := 60; i+20 < n; i++ {
		if !same(i) {
			continue
		}
		w := cs[i+1 : i+21]
		tot++
		if high(w) >= cs[i].Close*p.cost/p.close {
			back++
		}
		if low(w) <= cs[i].Close*0.9 {
			drop++
		}
		if i >= next {
			episodes++
			next = i + 20
		}
	}
	if p.close < p.cost {
		fmt.Printf("  同SAR/ST状态20日内碰到成本(需%+.1f%%): %s\n", 100*(p.cost/p.close-1), rate(back, tot))
	}
	fmt.Printf("  同状态20日内再跌≥10%%: %s（不重叠约%d段，区间偏窄）\n", rate(drop, tot), episodes)
	if stop <= 0 || stop >= p.close {
		return
	}
	dist := (p.close - stop) / p.atr
	var touch, gap, all int
	for i := 60; i+10 < n; i++ {
		level := cs[i].Close - dist*rs[i].ATR.ATR14
		all++
		for _, c := range cs[i+1 : i+11] {
			if c.Low <= level {
				touch++
				if c.Open < level {
					gap++
				}
				break
			}
		}
	}
	fmt.Printf("  挂单10日内触及: %s；触及时已跳空越过: %s\n", rate(touch, all), rate(gap, touch))
}

func cov(a, b []float64) float64 {
	var ma, mb, s float64
	n := float64(len(a))
	for i := range a {
		ma += a[i] / n
		mb += b[i] / n
	}
	for i := range a {
		s += (a[i] - ma) * (b[i] - mb)
	}
	return s / (n - 1)
}

// sigma returns the 1-sigma daily P&L of the given market values and each leg's contribution.
func sigma(values []float64, rets [][]float64) (float64, []float64) {
	port := make([]float64, len(rets[0]))
	for q, v := range values {
		for j := range port {
			port[j] += v * rets[q][j]
		}
	}
	total := math.Sqrt(cov(port, port))
	rc := make([]float64, len(values))
	if total == 0 {
		return 0, rc
	}
	for q, v := range values {
		rc[q] = v * cov(rets[q], port) / total
	}
	return total, rc
}

func printRisk(ps []*position, budget float64) {
	values, rets := make([]float64, len(ps)), make([][]float64, len(ps))
	for i, p := range ps {
		values[i], rets[i] = p.value, p.rets
	}
	total, rc := sigma(values, rets)
	fmt.Printf("\n== 组合 %d日 1σ=%.2f (%.2fx预算)\n", corrDays, total, total/budget)
	for i, p := range ps {
		cut := append([]float64{}, values...)
		cut[i] = 0
		s, _ := sigma(cut, rets)
		fmt.Printf("  %s 风险贡献 %.1f%% 清掉后1σ %.2f (降%.0f%%) 相关:", p.name, 100*rc[i]/total, s, 100*(1-s/total))
		for j, q := range ps {
			if j != i {
				fmt.Printf(" %s %.3f", q.name, cov(p.rets, q.rets)/math.Sqrt(cov(p.rets, p.rets)*cov(q.rets, q.rets)))
			}
		}
		fmt.Println()
	}
}

func printAnnouncements(client *http.Client, ps []*position) {
	fmt.Println("\n== 东财公告（最近 3 条；晚间公告的公告日为次日，故显示披露时间）")
	for _, p := range ps {
		if strings.HasPrefix(p.code, "sh5") || strings.HasPrefix(p.code, "sz1") {
			continue // funds are not covered by this endpoint
		}
		list, err := fetchAnnouncements(client, p.code)
		if err != nil {
			// A failed lookup must never read as "no announcements".
			fmt.Printf("  %s 未核实: %v\n", p.name, err)
			continue
		}
		for _, a := range list {
			fmt.Printf("  %s %.16s %s https://data.eastmoney.com/notices/detail/%s/%s.html\n", p.name, a.Time, a.Title, p.code[2:], a.Art)
		}
	}
}

type announcement struct {
	Time  string `json:"display_time"`
	Title string `json:"title"`
	Art   string `json:"art_code"`
}

func fetchAnnouncements(client *http.Client, code string) ([]announcement, error) {
	resp, err := client.Get("https://np-anotice-stock.eastmoney.com/api/security/ann?sr=-1&page_size=3&page_index=1&ann_type=A&client_source=web&stock_list=" + code[2:])
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	var body struct {
		Data struct {
			List []announcement `json:"list"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		return nil, err
	}
	if len(body.Data.List) == 0 {
		return nil, fmt.Errorf("接口返回空列表")
	}
	return body.Data.List, nil
}
