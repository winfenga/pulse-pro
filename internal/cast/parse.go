// parse.go：K.5 输出解析与进度推断。
// 分块规则：先按 \r（回车覆盖）与 \n 切块；剥离 ANSI 转义（保留可映射颜色语义——
// 此处以 hasColor 标注，不重建样式）；原始字节保留用于回放（Frame.Text 原样入 ring）。
// 四类 verified：tqdm 百分比 / 块符号 █░ / Step n/m / 下载吞吐；
// 纯日志 = heartbeat（不冒充百分比）；完全静默 = inferred（必须标注）。
package cast

import (
	"regexp"
	"strconv"
	"strings"
)

// ── 正则（tqdm VERBOSE：percentage / current / total / elapsed / remaining / it·s） ──

var (
	reANSI       = regexp.MustCompile("\x1b\\[[0-9;?]*[a-zA-Z]")
	reTqdmPct    = regexp.MustCompile(`(\d{1,3})%`)
	reTqdmFrac   = regexp.MustCompile(`(\d+)/(\d+)`)
	reTqdmEta    = regexp.MustCompile(`(\d+:\d+(?::\d+)?)<(\d+:\d+(?::\d+)?)`)
	reTqdmRate   = regexp.MustCompile(`([0-9.]+)([km]?)\s*(?:it/s|s/it|it\]|B/s|MB/s|GiB/s)`)
	reTqdmLine   = regexp.MustCompile(`%\||it/s|s/it|\d+/\d+\s*\[`)
	reBlockFill  = regexp.MustCompile(`█+`)
	reBlockEmpty = regexp.MustCompile(`░+`)
	reStep       = regexp.MustCompile(`(?i)(?:step|epoch)\s*\[?\s*(\d+)\s*/\s*(\d+)\s*\]?`)
	reStepBrack  = regexp.MustCompile(`\[(\d+)/(\d+)\]`)
	reDownload   = regexp.MustCompile(`([0-9.]+)\s*([KMGT]?i?B)/s`)
	reHeartbeat  = regexp.MustCompile(`^\s*$`)
)

// StripANSI 剥离 ANSI 转义；hasColor 标注是否带颜色语义（K.5：保留可映射的颜色语义）。
func StripANSI(s string) (string, bool) {
	has := reANSI.MatchString(s)
	return reANSI.ReplaceAllString(s, ""), has
}

// ParseFrame 解析一行/一块输出 → 进度推断。Kind：tqdm/block/step/download/heartbeat/none。
// 连续同型去重由调用方做（DedupKey）；此处纯函数。
func ParseFrame(raw string) (p CastProgress, matched bool) {
	s, _ := StripANSI(raw)
	s = strings.TrimSpace(s)
	if s == "" {
		return CastProgress{Kind: "heartbeat", Quality: "heartbeat"}, false
	}
	f64 := func(t string) *float64 { v, _ := strconv.ParseFloat(t, 64); return &v }
	i64 := func(t string) *int64 { v, _ := strconv.ParseInt(t, 10, 64); return &v }

	// 1) tqdm 百分比（含下载吞吐形态 xx%|...| x/x [MM:SS<SS:SS, MB/s]）
	if reTqdmLine.MatchString(s) {
		p = CastProgress{Kind: "tqdm", Quality: "verified"}
		if m := reTqdmPct.FindStringSubmatch(s); m != nil {
			p.Pct = f64(m[1])
		}
		if m := reTqdmFrac.FindStringSubmatch(s); m != nil {
			p.Current, p.Total = i64(m[1]), i64(m[2])
		}
		if m := reTqdmEta.FindStringSubmatch(s); m != nil {
			p.Remaining = m[2]
			p.Elapsed = m[1]
		}
		if m := reTqdmRate.FindStringSubmatch(s); m != nil {
			p.Rate, p.RateUnit = m[1], m[2]+unitOfRate(m[0])
		}
		if p.Pct == nil && p.Current != nil && p.Total != nil && *p.Total > 0 {
			v := float64(*p.Current) / float64(*p.Total) * 100
			p.Pct = &v
		}
		matched = p.Pct != nil || p.Current != nil
		if matched {
			return p, true
		}
	}
	// 2) 块符号进度条 █/░ 计数（或 8/20 分数形式）
	fill := len(reBlockFill.FindAllString(s, -1))
	empty := len(reBlockEmpty.FindAllString(s, -1))
	if fill+empty > 0 {
		p = CastProgress{Kind: "block", Quality: "verified"}
		v := float64(fill) / float64(fill+empty) * 100
		p.Pct = &v
		if m := reTqdmFrac.FindStringSubmatch(s); m != nil {
			p.Current, p.Total = i64(m[1]), i64(m[2])
		}
		return p, true
	}
	// 3) 已知步骤 Step 3/7、[3/7]、epoch 3/10
	if m := reStep.FindStringSubmatch(s); m != nil {
		p = CastProgress{Kind: "step", Quality: "verified"}
		c, _ := strconv.ParseInt(m[1], 10, 64)
		t, _ := strconv.ParseInt(m[2], 10, 64)
		p.Current, p.Total = &c, &t
		if t > 0 {
			v := float64(c) / float64(t) * 100
			p.Pct = &v
		}
		return p, true
	}
	if m := reStepBrack.FindStringSubmatch(s); m != nil {
		p = CastProgress{Kind: "step", Quality: "verified"}
		c, _ := strconv.ParseInt(m[1], 10, 64)
		t, _ := strconv.ParseInt(m[2], 10, 64)
		p.Current, p.Total = &c, &t
		if t > 0 {
			v := float64(c) / float64(t) * 100
			p.Pct = &v
		}
		return p, true
	}
	// 4) 下载吞吐（无 tqdm 形态：xx MB/s + 百分比）
	if m := reDownload.FindStringSubmatch(s); m != nil && reTqdmPct.MatchString(s) {
		p = CastProgress{Kind: "download", Quality: "verified"}
		p.Rate, p.RateUnit = m[1], m[2]+"/s"
		if pm := reTqdmPct.FindStringSubmatch(s); pm != nil {
			p.Pct = f64(pm[1])
		}
		return p, true
	}
	return CastProgress{Kind: "none"}, false
}

func unitOfRate(rateTok string) string {
	switch {
	case strings.Contains(rateTok, "it/s"):
		return "it/s"
	case strings.Contains(rateTok, "s/it"):
		return "s/it"
	case strings.Contains(rateTok, "it]"):
		return "it/s"
	case strings.Contains(rateTok, "MiB/s"), strings.Contains(rateTok, "MB/s"):
		return "MB/s"
	case strings.Contains(rateTok, "GiB/s"):
		return "GiB/s"
	}
	return "it/s"
}

// BufferHint python 无 -u 缓冲提示（K.5：避免因缓冲看不到进度）。
func BufferHint(cmd string) string {
	lc := strings.ToLower(cmd)
	if !strings.Contains(lc, "python") {
		return ""
	}
	if strings.Contains(lc, " -u ") || strings.HasSuffix(lc, " -u") ||
		strings.Contains(lc, "--unbuffered") || strings.Contains(lc, "pythonunbuffered=1") {
		return ""
	}
	return "建议 python -u 或 PYTHONUNBUFFERED=1，保证进度行实时可读（K.5）"
}

// SplitChunks K.5 分块：按 \r 与 \n 切块（\r 覆盖行保留覆盖语义：调用方取最后段展示）。
func SplitChunks(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == '\n' || r == '\r' })
	return parts
}
