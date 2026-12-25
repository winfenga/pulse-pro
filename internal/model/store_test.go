package model

import "testing"

// TestRingOrderAndCap 环形缓冲：容量封顶 + 时间序（旧→新）正确。
func TestRingOrderAndCap(t *testing.T) {
	r := newRing(4)
	for i := 0; i < 6; i++ {
		r.push(ringPt{ts: int64(i), val: float64(i)})
	}
	if r.n != 4 {
		t.Fatalf("n=%d want 4", r.n)
	}
	got := r.all()
	want := []int64{2, 3, 4, 5}
	for i := range got {
		if got[i].ts != want[i] {
			t.Fatalf("order: got %v want %v", got, want)
		}
	}
	if r.latest != 5 {
		t.Fatalf("latest=%v want 5", r.latest)
	}
}

// TestStoreRingCapacity 主环封顶：4000 点入环（cap 3600）→ History 只回最后 3600（ts 唯一桶）。
func TestStoreRingCapacity(t *testing.T) {
	s := NewStore()
	for i := 0; i < 4000; i++ {
		s.Push([]Sample{F("k", float64(i), "%", "src", int64(i), "linux", "n")})
	}
	st := s.Stats()
	if st.RingPoints != ringCapacity {
		t.Fatalf("ringPoints=%d want %d", st.RingPoints, ringCapacity)
	}
	pts := s.History("k", 0, 1e15, 1) // step=1ms：每点一桶
	if len(pts) != ringCapacity {
		t.Fatalf("history points=%d want %d", len(pts), ringCapacity)
	}
	if pts[0].TS != int64(4000-ringCapacity) {
		t.Fatalf("oldest bucket=%d want %d", pts[0].TS, int64(4000-ringCapacity))
	}
}

// TestStoreProcRingPidCap 归因环每键上限：300 个 pid 入环 → 每键只留最新值 Top 192，
// 被淘汰的是最新值最小者（pid 1），最新者（pid 300）在。
func TestStoreProcRingPidCap(t *testing.T) {
	s := NewStore()
	for pid := 1; pid <= 300; pid++ {
		sm := F("pk", float64(pid), "%", "src", int64(pid), "linux", "n")
		sm.Attribution = &Attribution{ProcessID: pid, ProcessName: "p"}
		s.Push([]Sample{sm})
	}
	n := 0
	for k := range s.prings {
		if len(k) > 3 && k[:3] == "pk|" {
			n++
		}
	}
	if n != procRingPidCap {
		t.Fatalf("proc rings=%d want %d", n, procRingPidCap)
	}
	if _, ok := s.prings["pk|1"]; ok {
		t.Fatal("pk|1 should have been evicted (lowest latest)")
	}
	if _, ok := s.prings["pk|300"]; !ok {
		t.Fatal("pk|300 missing (highest latest)")
	}
	// 归因历史仍可读：Top 192 的 latest 降序
	series := s.ProcHistory("pk", 0, 1e15, 1000, 0)
	if len(series) != procRingPidCap {
		t.Fatalf("series=%d want %d", len(series), procRingPidCap)
	}
	if series[0].Latest != 300 || series[len(series)-1].Latest != float64(300-procRingPidCap+1) {
		t.Fatalf("order wrong: first=%v last=%v", series[0].Latest, series[len(series)-1].Latest)
	}
}
