package evidence

// 数字溯源池：每个有分量的数字都必须出现在最近的工具返回里——「数字不经过模型的手」。
// 模型可以分析、可以排版，但编造或心算出来的数字发不出去。这是工具层的硬检查，不靠提示词；
// 进程级共用，成员之间转述数字一样被查。
//
// 豁免与阈值是生产调出来的，不是拍脑袋：小整数（序号、几项）查了只会误杀；日期时间期数
// 是文字的一部分不是业务数字；百分比可能来自小数写法（92.3% 出自 0.923）；小数位数按文字
// 写出的算（证据 92.317 支持文字里的 92.3）。

import (
	"fmt"
	"sort"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	NumPoolTTL   = 3 * time.Hour
	numPoolMax   = 300
	numPoolShown = 8
	// 小整数（排名、序号、几项）不查：它们几乎总是出现在编号里，查了只会误杀。
	smallIntMax = 10
)

var (
	// 引号前可带反斜杠：结果被工具层包成预览字符串后，里面的引号是转义过的。
	staleRe  = regexp.MustCompile(`\\?"stale\\?"\s*:\s*true`)
	asOfRe   = regexp.MustCompile(`"as_of"\s*:\s*"([^"]+)"`)
	numberRe = regexp.MustCompile(`\d[\d,]*(?:\.\d+)?%?`)
	// 日期、时间、期数、列表序号：它们是文字的一部分，不是业务数字。
	numSkipRes = []*regexp.Regexp{
		regexp.MustCompile(`\d{4}\s*[-/年.]\s*\d{1,2}\s*[-/月.]\s*\d{1,2}\s*[日号]?`),
		regexp.MustCompile(`\d{1,2}\s*[-/月]\s*\d{1,2}\s*[日号]?`),
		regexp.MustCompile(`\d{1,2}\s*:\s*\d{2}(?:\s*:\s*\d{2})?`),
		regexp.MustCompile(`\d{1,2}\s*点(?:\s*\d{1,2}\s*分?)?`),
		regexp.MustCompile(`\d{4}\s*年`),
		regexp.MustCompile(`\d{1,2}\s*[月日号]`),
		regexp.MustCompile(`(?m)^\s*\d{1,2}\s*[.、)）]`),
	}
)

// identTokenRe finds ASCII-ish tokens (letters/digits joined by hyphens or
// dots). A token mixing letters AND digits is an identifier — SHA-256, v2,
// gate-0001, COVID-19 — not a quantity, and its digits are not business
// numbers. Pure-digit tokens (1,234.5) survive: commas are not part of the
// token shape precisely so grouped numbers stay visible.
var identTokenRe = regexp.MustCompile(`[A-Za-z0-9_]+(?:[-.][A-Za-z0-9_]+)*`)

func maskIdentifiers(text string) string {
	return identTokenRe.ReplaceAllStringFunc(text, func(tok string) string {
		hasLetter, hasDigit := false, false
		for _, r := range tok {
			switch {
			case r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z':
				hasLetter = true
			case r >= '0' && r <= '9':
				hasDigit = true
			}
		}
		if hasLetter && hasDigit {
			return " "
		}
		return tok
	})
}

type numItem struct {
	at    time.Time
	nums  []float64
	stale bool   // 工具自己报告这批数据没刷新成功（返回里 stale=true）：数字只是旧快照
	asOf  string // 返回里 as_of 报告的数据截止时间，没有就空
}

func (it numItem) hasNumber(v float64, decimals int) bool {
	scale := math.Pow10(decimals)
	want := math.Round(v * scale)
	for _, e := range it.nums {
		if math.Round(e*scale) == want {
			return true
		}
	}
	return false
}

// NumPool 最近工具返回里出现过的数字。只存数值，不存原文。
type NumPool struct {
	mu    sync.Mutex
	items []numItem
	now   func() time.Time
}

func NewNumPool() *NumPool { return &NumPool{now: time.Now} }

// sharedPool is the process-wide pool. Process-wide on purpose: a number handed
// from one member or session to another must still trace back to its source,
// so the pool cannot be per-session.
var sharedPool = NewNumPool()

// SharedNumPool returns the process-wide pool every layer feeds and checks:
// tool returns and user input go in at the agent layer, outbound surfaces
// (channel send) check at the tools layer.
func SharedNumPool() *NumPool { return sharedPool }

func parseNum(tok string) (v float64, decimals int, percent bool, ok bool) {
	tok = strings.ReplaceAll(tok, ",", "")
	if strings.HasSuffix(tok, "%") {
		percent = true
		tok = strings.TrimSuffix(tok, "%")
	}
	if i := strings.IndexByte(tok, '.'); i >= 0 {
		decimals = len(tok) - i - 1
	}
	f, err := strconv.ParseFloat(tok, 64)
	if err != nil {
		return 0, 0, false, false
	}
	return f, decimals, percent, true
}

// Add 记下一次工具返回里的所有数字；返回里带 stale=true 的单独标记，不能当发布依据。
func (p *NumPool) Add(text string) {
	var nums []float64
	for _, tok := range numberRe.FindAllString(text, -1) {
		if v, _, _, ok := parseNum(tok); ok {
			nums = append(nums, v)
		}
	}
	if len(nums) == 0 {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.now()
	it := numItem{at: now, nums: nums, stale: staleRe.MatchString(text)}
	if m := asOfRe.FindStringSubmatch(text); m != nil {
		it.asOf = m[1]
	}
	p.items = append(p.items, it)
	p.prune(now)
}

func (p *NumPool) prune(now time.Time) {
	cut := now.Add(-NumPoolTTL)
	i := 0
	for i < len(p.items) && p.items[i].at.Before(cut) {
		i++
	}
	p.items = p.items[i:]
	if len(p.items) > numPoolMax {
		p.items = p.items[len(p.items)-numPoolMax:]
	}
}

func (p *NumPool) has(v float64, decimals int, stale bool) bool {
	for _, it := range p.items {
		if it.stale == stale && it.hasNumber(v, decimals) {
			return true
		}
	}
	return false
}

// Unsupported 返回文字里没有新鲜出处的数字（原样写法）：missing 在任何工具返回里都找不到，
// staleOnly 只在过期数据里找得到。
func (p *NumPool) Unsupported(text string) (missing, staleOnly []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.prune(p.now())
	for _, re := range numSkipRes {
		text = re.ReplaceAllString(text, " ")
	}
	text = maskIdentifiers(text)
	seen := map[string]bool{}
	for _, tok := range numberRe.FindAllString(text, -1) {
		v, dec, pct, ok := parseNum(tok)
		if !ok || seen[tok] {
			continue
		}
		seen[tok] = true
		if !pct && dec == 0 && v >= 0 && v <= smallIntMax {
			continue
		}
		found := func(stale bool) bool {
			// 百分比可以来自 0.923 这样的小数写法
			return p.has(v, dec, stale) || pct && p.has(v/100, dec+2, stale)
		}
		switch {
		case found(false):
		case found(true):
			staleOnly = append(staleOnly, tok)
		default:
			missing = append(missing, tok)
		}
	}
	return missing, staleOnly
}

// Check 通过返回 nil；有没出处或只来自过期数据的数字就拒绝，并说清楚怎么办。
func (p *NumPool) Check(text string) error {
	missing, staleOnly := p.Unsupported(text)
	if len(staleOnly) > 0 {
		return fmt.Errorf("这些数字只来自已过期（stale=true，最新一次刷新没成功）的数据：%s。过期数据不能发布；重新取数再写",
			joinShownNums(staleOnly))
	}
	if len(missing) > 0 {
		return fmt.Errorf("这些数字在最近 %d 小时的工具返回里找不到出处：%s。数字必须是工具算出来并原样抄的，不能估算或心算；请先用工具取到这些数字再写，取不到就删掉",
			int(NumPoolTTL/time.Hour), joinShownNums(missing))
	}
	return nil
}

// CheckAllowStale is the degraded-publish check: numbers with no provenance
// at all are still refused; numbers found only in stale evidence pass, and
// their evidence's as-of timestamps are returned (deduplicated, sorted) so
// the caller can label the outbound text honestly. All-fresh evidence returns
// an empty slice — a normal send, not a degraded one. If any stale-sourced
// number cannot say when its data was current, degraded publishing is
// refused: the reader must always be told the cutoff.
func (p *NumPool) CheckAllowStale(text string) (asOfs []string, err error) {
	missing, staleOnly := p.Unsupported(text)
	if len(missing) > 0 {
		return nil, fmt.Errorf("这些数字在最近 %d 小时的工具返回里找不到出处：%s。数字必须是工具算出来并原样抄的，不能估算或心算；请先用工具取到这些数字再写，取不到就删掉",
			int(NumPoolTTL/time.Hour), joinShownNums(missing))
	}
	if len(staleOnly) == 0 {
		return nil, nil
	}
	asOfs, ok := p.staleAsOf(staleOnly)
	if !ok {
		return nil, fmt.Errorf("这些数字来自过期数据，但返回里没有 as_of，说不清数据截至几点，不能降级发布：%s", joinShownNums(staleOnly))
	}
	return asOfs, nil
}

// staleAsOf finds, for each token, a stale evidence item that both backs the
// number and carries an as-of. Any token without one fails the whole check.
func (p *NumPool) staleAsOf(toks []string) (asOfs []string, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	set := map[string]bool{}
	for _, tok := range toks {
		v, dec, pct, parsed := parseNum(tok)
		if !parsed {
			continue
		}
		found := false
		for _, it := range p.items {
			if it.stale && it.asOf != "" && (it.hasNumber(v, dec) || pct && it.hasNumber(v/100, dec+2)) {
				set[it.asOf], found = true, true
			}
		}
		if !found {
			return nil, false
		}
	}
	for a := range set {
		asOfs = append(asOfs, a)
	}
	sort.Strings(asOfs)
	return asOfs, true
}

func joinShownNums(toks []string) string {
	more := ""
	if len(toks) > numPoolShown {
		more = fmt.Sprintf(" 等 %d 个", len(toks))
		toks = toks[:numPoolShown]
	}
	return strings.Join(toks, "、") + more
}
