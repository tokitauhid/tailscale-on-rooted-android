package history

import (
	"sync"
	"testing"
)

func TestRingWrapAndOrder(t *testing.T) {
	r := NewRing(3)
	if r.Len() != 0 {
		t.Fatalf("expected empty ring, got %d", r.Len())
	}

	for i := 1; i <= 5; i++ {
		r.Add(Sample{Timestamp: int64(i * 100), BatteryPct: 70 + i})
	}

	if r.Len() != 3 {
		t.Fatalf("expected len 3 after wrap, got %d", r.Len())
	}

	got := r.Query(0)
	if len(got) != 3 {
		t.Fatalf("expected 3 samples, got %d", len(got))
	}
	wantTs := []int64{300, 400, 500}
	for i, w := range wantTs {
		if got[i].Timestamp != w {
			t.Fatalf("sample %d ts = %d, want %d", i, got[i].Timestamp, w)
		}
	}

	filtered := r.Query(400)
	if len(filtered) != 2 || filtered[0].Timestamp != 400 || filtered[1].Timestamp != 500 {
		t.Fatalf("unexpected filtered query result: %+v", filtered)
	}
}

func TestRingConcurrent(t *testing.T) {
	r := NewRing(64)
	var wg sync.WaitGroup
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(base int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				r.Add(Sample{Timestamp: int64(base*1000 + i), BatteryPct: 74})
				_ = r.Query(0)
			}
		}(w)
	}
	wg.Wait()
	if r.Len() != 64 {
		t.Fatalf("expected full capacity 64, got %d", r.Len())
	}
}
