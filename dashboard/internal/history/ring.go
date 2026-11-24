package history

import "sync"

// Sample captures a single periodic telemetry point for historical charts.
type Sample struct {
	Timestamp    int64   `json:"ts"`
	BatteryPct   int     `json:"battery_pct"`
	BatteryTempC float64 `json:"battery_temp_c"`
	ChargerTempC float64 `json:"charger_temp_c"`
	CurrentMa    float64 `json:"current_ma"`
	RxBps        float64 `json:"rx_bps"`
	TxBps        float64 `json:"tx_bps"`
	WlanRxBps    float64 `json:"wlan_rx_bps"`
	WlanTxBps    float64 `json:"wlan_tx_bps"`
	Load1        float64 `json:"load1"`
	MemUsedPct   float64 `json:"mem_used_pct"`
}

// Ring is a thread-safe fixed-capacity circular buffer of Sample values.
type Ring struct {
	mu   sync.RWMutex
	buf  []Sample
	head int
	size int
}

// NewRing allocates a ring buffer holding up to capacity samples.
func NewRing(capacity int) *Ring {
	if capacity <= 0 {
		capacity = 1
	}
	return &Ring{
		buf: make([]Sample, capacity),
	}
}

// Add appends a sample, overwriting the oldest entry when full.
func (r *Ring) Add(s Sample) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.buf[r.head] = s
	r.head = (r.head + 1) % len(r.buf)
	if r.size < len(r.buf) {
		r.size++
	}
}

// Len returns the current number of stored samples.
func (r *Ring) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.size
}

// Query returns samples in chronological order with Timestamp >= sinceUnix.
func (r *Ring) Query(sinceUnix int64) []Sample {
	r.mu.RLock()
	defer r.mu.RUnlock()

	if r.size == 0 {
		return []Sample{}
	}

	out := make([]Sample, 0, r.size)
	start := (r.head - r.size + len(r.buf)) % len(r.buf)
	for i := 0; i < r.size; i++ {
		idx := (start + i) % len(r.buf)
		s := r.buf[idx]
		if s.Timestamp >= sinceUnix {
			out = append(out, s)
		}
	}
	return out
}
