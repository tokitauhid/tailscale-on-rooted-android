package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"

	"tailscale-dash/internal/collector"
	"tailscale-dash/internal/config"
)

func TestHandlerReadOnlyAndEndpoints(t *testing.T) {
	cfg := config.Default()
	state := NewState(cfg, collector.DeviceInfo{Model: "ONEPLUS A6013"}, "100.122.96.24:8080")
	state.mu.Lock()
	state.tailscale = &collector.TailscaleStats{BackendState: "Running", SubnetCount: 2}
	state.battery = &collector.BatteryStats{
		CapacityPct: 74,
		TempC:       30.5,
		ACCA:        collector.ACCAConfig{Configured: true, ResumePct: 70, PausePct: 75, CooldownTempC: 40, MaxTempC: 60},
	}
	state.probes = []collector.ProbeResult{{Name: "Portal", OK: true, StatusCode: 200}}
	state.mu.Unlock()

	fakeFS := fstest.MapFS{
		"web/index.html": {Data: []byte("<!doctype html><title>test</title>")},
	}

	h, err := NewHandler(state, fakeFS)
	if err != nil {
		t.Fatal(err)
	}

	// POST must be rejected (read-only guarantee)
	postReq := httptest.NewRequest(http.MethodPost, "/api/stats", nil)
	postRec := httptest.NewRecorder()
	h.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST expected 405, got %d", postRec.Code)
	}

	// /healthz
	hzReq := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	hzRec := httptest.NewRecorder()
	h.ServeHTTP(hzRec, hzReq)
	if hzRec.Code != http.StatusOK {
		t.Fatalf("/healthz expected 200, got %d", hzRec.Code)
	}

	// /api/stats
	stReq := httptest.NewRequest(http.MethodGet, "/api/stats?range=1h", nil)
	stRec := httptest.NewRecorder()
	h.ServeHTTP(stRec, stReq)
	if stRec.Code != http.StatusOK {
		t.Fatalf("/api/stats expected 200, got %d", stRec.Code)
	}

	var decoded StatsResponse
	if err := json.Unmarshal(stRec.Body.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Status != "healthy" || decoded.BindAddr != "100.122.96.24:8080" || len(decoded.Probes) != 1 {
		t.Fatalf("unexpected stats response: %+v", decoded)
	}

	// Static index
	idxReq := httptest.NewRequest(http.MethodGet, "/", nil)
	idxRec := httptest.NewRecorder()
	h.ServeHTTP(idxRec, idxReq)
	if idxRec.Code != http.StatusOK {
		t.Fatalf("/ expected 200, got %d", idxRec.Code)
	}

	// /api/logs invalid source -> 400
	badLogReq := httptest.NewRequest(http.MethodGet, "/api/logs?source=../../etc/passwd", nil)
	badLogRec := httptest.NewRecorder()
	h.ServeHTTP(badLogRec, badLogReq)
	if badLogRec.Code != http.StatusBadRequest {
		t.Fatalf("/api/logs invalid source expected 400, got %d", badLogRec.Code)
	}

	// /api/logs valid source -> 200
	okLogReq := httptest.NewRequest(http.MethodGet, "/api/logs?source=watchdog&lines=50", nil)
	okLogRec := httptest.NewRecorder()
	h.ServeHTTP(okLogRec, okLogReq)
	if okLogRec.Code != http.StatusOK {
		t.Fatalf("/api/logs valid source expected 200, got %d", okLogRec.Code)
	}
}
