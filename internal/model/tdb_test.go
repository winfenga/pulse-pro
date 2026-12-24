package model

// M6：落盘库分片索引单测——Query 先查 idx（无该键 / 区间不交 → 整片跳过不解析）。
import (
	"path/filepath"
	"testing"
	"time"
)

func TestTDBShardIndex(t *testing.T) {
	dir := t.TempDir()
	tdb, err := NewTDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	base := now.Add(-2 * time.Hour).UnixMilli()
	var samples []Sample
	for i := 0; i < 10; i++ {
		v := float64(i)
		samples = append(samples, Sample{TS: base + int64(i)*60000, MetricKey: "cpu.total.util",
			Value: &v, Unit: "%", Quality: QAvailable, Source: "test"})
	}
	tdb.Append(samples)
	compacted, _ := tdb.Compact(now)
	if compacted == 0 {
		t.Fatalf("compact 应压实 2h 前的原始片")
	}
	// 1) 有该键有区间 → agg 命中
	pts, src, _ := tdb.Query("cpu.total.util", base-60000, base+10*60000, 5*60000, "")
	if src != "agg" || len(pts) == 0 {
		t.Fatalf("期望 agg 命中，得 src=%s pts=%d", src, len(pts))
	}
	// 2) idx 文件已落盘
	m, _ := filepath.Glob(filepath.Join(dir, "history", "idx-agg-*.json"))
	if len(m) == 0 {
		t.Fatalf("idx-agg-*.json 应存在")
	}
	// 3) 无该键 → 索引跳过（none + warning），且不报解析错误
	pts2, src2, w2 := tdb.Query("nope.key", base-60000, base+10*60000, 5*60000, "")
	if src2 != "none" || len(pts2) != 0 || len(w2) == 0 {
		t.Fatalf("无该键期望 none+warning，得 src=%s pts=%d w=%v", src2, len(pts2), w2)
	}
	// 4) 有该键但区间与分片不交 → 索引跳过
	pts3, src3, _ := tdb.Query("cpu.total.util", base+10*3600000, base+11*3600000, 5*60000, "")
	if src3 != "none" || len(pts3) != 0 {
		t.Fatalf("区间不交期望 none，得 src=%s pts=%d", src3, len(pts3))
	}
}

// §6.14④：多机历史与落盘库打通——hub 汇集的对端样本带 NodeID 落盘，Query 按 node 过滤。
func TestTDBNodeFilter(t *testing.T) {
	dir := t.TempDir()
	tdb, err := NewTDB(dir)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	base := now.Add(-2 * time.Hour).UnixMilli()
	var samples []Sample
	for i := 0; i < 10; i++ {
		v := float64(i)
		vl := float64(100 + i)
		samples = append(samples,
			Sample{TS: base + int64(i)*60000, MetricKey: "cpu.total.util",
				Value: &v, Unit: "%", Quality: QAvailable, Source: "test"},
			Sample{TS: base + int64(i)*60000, MetricKey: "cpu.total.util",
				Value: &vl, Unit: "%", Quality: QAvailable, Source: "test", NodeID: "leaf"})
	}
	tdb.Append(samples)
	tdb.Compact(now)
	// node="" 只取本机；node="leaf" 只取对端；"*" 全取。node 维度不混桶：
	// 本机桶均值在 [0,10)，leaf 桶均值在 [100,110)。
	pLocal, _, _ := tdb.Query("cpu.total.util", base-60000, base+10*60000, 5*60000, "")
	pLeaf, _, _ := tdb.Query("cpu.total.util", base-60000, base+10*60000, 5*60000, "leaf")
	pAll, _, _ := tdb.Query("cpu.total.util", base-60000, base+10*60000, 5*60000, "*")
	if len(pLocal) == 0 || len(pLeaf) == 0 {
		t.Fatalf("本机与 leaf 都应命中：local=%d leaf=%d", len(pLocal), len(pLeaf))
	}
	if len(pAll) < len(pLocal) || len(pAll) < len(pLeaf) {
		t.Fatalf("* 应不少于单节点：all=%d local=%d leaf=%d", len(pAll), len(pLocal), len(pLeaf))
	}
	for _, p := range pLocal {
		if p.Avg >= 100 {
			t.Fatalf("本机桶混入 leaf 值：avg=%v", p.Avg)
		}
	}
	for _, p := range pLeaf {
		if p.Avg < 100 {
			t.Fatalf("leaf 桶混入本机值：avg=%v", p.Avg)
		}
	}
}
