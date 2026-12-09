package collector

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestReadWatchdog(t *testing.T) {
	root := t.TempDir()
	dataDir := filepath.Join(root, "data")
	tmpDir := filepath.Join(root, "tmp")
	procDir := filepath.Join(root, "proc")
	usbPath := filepath.Join(root, "usb_present")

	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(procDir, "14526"), 0o755); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1796800000, 0)
	_ = os.WriteFile(filepath.Join(tmpDir, "state"), []byte("HEALTHY\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tmpDir, "supervisor.pid"), []byte("14524\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tmpDir, "watchdog.pid"), []byte("14526\n"), 0o644)
	_ = os.WriteFile(filepath.Join(tmpDir, "heartbeat"), []byte(strconv.FormatInt(now.Unix()-25, 10)), 0o644)
	_ = os.WriteFile(usbPath, []byte("1\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dataDir, "watchdog.conf"), []byte("MAX_REBOOTS_24H=4\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dataDir, "reboots.history"), []byte("1796700000\n1796795000\n1796799000\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dataDir, "incidents.log"), []byte("=== INCIDENT 2026-12-09 05:21:55 (LAN_DOWN) ===\nfoo\n=== INCIDENT 2026-12-09 18:00:00 (ROUTE_BROKEN) ===\n"), 0o644)
	_ = os.WriteFile(filepath.Join(dataDir, "watchdog.log"), []byte("line1\nline2\nline3\nline4\nline5\nline6\nline7\nline8\nline9\nline10\nline11\n"), 0o644)

	got := ReadWatchdog(dataDir, tmpDir, usbPath, procDir, now)
	if !got.Installed || !got.Running || got.Disabled {
		t.Fatalf("unexpected status flags: %+v", got)
	}
	if got.State != "HEALTHY" || got.SupervisorPID != 14524 || got.WatchdogPID != 14526 {
		t.Fatalf("unexpected state/pids: %+v", got)
	}
	if got.HeartbeatAgeSec == nil || *got.HeartbeatAgeSec != 25 || got.HeartbeatStale {
		t.Fatalf("unexpected heartbeat: %+v", got)
	}
	if got.USBPresent == nil || !*got.USBPresent {
		t.Fatalf("expected USBPresent=true")
	}
	if got.MaxReboots24h != 4 || got.Reboots24h != 2 {
		t.Fatalf("expected reboots 2/4, got %d/%d", got.Reboots24h, got.MaxReboots24h)
	}
	if got.IncidentCount != 2 || got.LastIncident != "2026-12-09 18:00:00 (ROUTE_BROKEN)" {
		t.Fatalf("unexpected incident summary: %d %q", got.IncidentCount, got.LastIncident)
	}
	if len(got.RecentLogs) != 10 || got.RecentLogs[0] != "line2" || got.RecentLogs[9] != "line11" {
		t.Fatalf("unexpected recent logs: %v", got.RecentLogs)
	}

	// Test disabled + stale heartbeat
	_ = os.WriteFile(filepath.Join(dataDir, "disable"), []byte(""), 0o644)
	_ = os.WriteFile(filepath.Join(tmpDir, "heartbeat"), []byte(strconv.FormatInt(now.Unix()-240, 10)), 0o644)
	got2 := ReadWatchdog(dataDir, tmpDir, usbPath, procDir, now)
	if !got2.Disabled || !got2.HeartbeatStale {
		t.Fatalf("expected disabled=true and heartbeat_stale=true, got %+v", got2)
	}
}
