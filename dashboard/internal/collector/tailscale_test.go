package collector

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadTailscaleUnixSocket(t *testing.T) {
	// Use os.MkdirTemp in /tmp or t.TempDir (Unix socket paths have a short length limit ~108 bytes).
	tmpDir, err := os.MkdirTemp("", "ts-sock-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	sockPath := filepath.Join(tmpDir, "tailscaled.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	sampleJSON := `{
		"Version": "1.90.6-15-t021f2a807",
		"TUN": true,
		"BackendState": "Running",
		"CurrentTailnet": {"Name": "example.tailnet"},
		"Self": {
			"HostName": "oneplus-a6013",
			"OS": "android",
			"TailscaleIPs": ["100.122.96.24", "fd7a:115c:a1e0::ed34:6019"],
			"AllowedIPs": ["100.122.96.24/32", "172.16.50.0/24", "192.168.0.0/24", "0.0.0.0/0", "::/0"],
			"PrimaryRoutes": ["172.16.50.0/24"],
			"Online": true,
			"Relay": "sin",
			"RxBytes": 1024,
			"TxBytes": 2048
		},
		"Peer": {
			"node-a": {
				"HostName": "omarchy",
				"OS": "linux",
				"TailscaleIPs": ["100.123.223.22"],
				"Online": true,
				"Active": true,
				"Relay": "sin",
				"RxBytes": 5000,
				"TxBytes": 4000
			},
			"node-b": {
				"HostName": "desktop",
				"OS": "windows",
				"TailscaleIPs": ["100.84.166.67"],
				"Online": false,
				"LastSeen": "2026-11-20T10:00:00Z"
			}
		}
	}`

	srv := &http.Server{
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/localapi/v0/status" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(sampleJSON))
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	now := time.Date(2026, 11, 24, 10, 0, 0, 0, time.UTC)
	got, err := ReadTailscale(context.Background(), sockPath, now)
	if err != nil {
		t.Fatalf("ReadTailscale failed: %v", err)
	}
	if got.Version != "1.90.6-15-t021f2a807" || !got.TUN || got.BackendState != "Running" {
		t.Fatalf("unexpected header state: %+v", got)
	}
	if got.IPv4 != "100.122.96.24" || !got.ExitNodeOffered || got.SubnetCount != 2 {
		t.Fatalf("unexpected self/route state: ipv4=%s exit=%v subnets=%d", got.IPv4, got.ExitNodeOffered, got.SubnetCount)
	}
	if len(got.Routes) != 3 {
		t.Fatalf("expected 3 routes, got %+v", got.Routes)
	}
	if got.PeersTotal != 2 || got.PeersOnline != 1 || got.PeersActive != 1 {
		t.Fatalf("unexpected peer counts: %+v", got)
	}
	if got.Peers[0].HostName != "omarchy" || got.Peers[1].Path != "Offline · 4d ago" {
		t.Fatalf("unexpected peer list: %+v", got.Peers)
	}
}
