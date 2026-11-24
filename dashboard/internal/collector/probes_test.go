package collector

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tailscale-dash/internal/config"
)

func TestRunProbes(t *testing.T) {
	okSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer okSrv.Close()

	failSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer failSrv.Close()

	targets := []config.ProbeTarget{
		{Name: "OK fallback", URL: okSrv.URL, Subnet: "172.16.50.0/24"},
		{Name: "Bad GW", URL: failSrv.URL, Subnet: "172.16.50.0/24"},
	}

	results := RunProbes(context.Background(), targets, 2*time.Second)
	if len(results) != 2 {
		t.Fatalf("expected 2 results, got %d", len(results))
	}
	if !results[0].OK || results[0].StatusCode != http.StatusOK || results[0].LatencyMs == nil {
		t.Fatalf("expected probe 0 OK via GET fallback, got %+v", results[0])
	}
	if results[1].OK || results[1].StatusCode != http.StatusBadGateway {
		t.Fatalf("expected probe 1 502 !OK, got %+v", results[1])
	}
}
