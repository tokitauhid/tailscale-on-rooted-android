package collector

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseNetDevAndRates(t *testing.T) {
	sample := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo:   10000     100    0    0    0     0          0         0    10000     100    0    0    0     0       0          0
 wlan0: 1000000    2000    1    2    0     0          0         0   500000    1000    0    0    0     0       0          0
tailscale0: 2000000 3000  0    0    0     0          0         0  1000000    1500    0    0    0     0       0          0
`
	m := ParseNetDev(sample)
	if !m["wlan0"].Present || m["wlan0"].RxBytes != 1000000 || m["wlan0"].RxErrors != 1 || m["wlan0"].RxDrops != 2 {
		t.Fatalf("unexpected wlan0 parse: %+v", m["wlan0"])
	}
	if !m["tailscale0"].Present || m["tailscale0"].TxBytes != 1000000 {
		t.Fatalf("unexpected tailscale0 parse: %+v", m["tailscale0"])
	}

	next := m["tailscale0"]
	next.RxBytes += 50000
	next.TxBytes += 20000
	rated := ComputeRates(m["tailscale0"], next, 10*time.Second)
	if rated.RxBps != 5000 || rated.TxBps != 2000 {
		t.Fatalf("unexpected rates: rx=%v tx=%v", rated.RxBps, rated.TxBps)
	}
}

func TestParseWifiDumpsys(t *testing.T) {
	raw := `
mWifiInfo SSID: "SecretHomeSSID", BSSID: 8e:58:bd:11:22:33, MAC: 02:00:00:00:00:00, IP: /192.168.0.199, Security type: 2, Supplicant state: COMPLETED, Wi-Fi standard: 5, RSSI: -35, Link speed: 866Mbps, Tx Link speed: 866Mbps, Max Supported Tx Link speed: 866Mbps, Rx Link speed: 866Mbps, Frequency: 5745MHz
`
	got := ParseWifiDumpsys(raw)
	if !got.Available || got.RSSI != -35 || got.LinkSpeedMbps != 866 || got.FreqMHz != 5745 || got.IPv4 != "192.168.0.199" {
		t.Fatalf("unexpected wifi parse: %+v", got)
	}
}

func TestReadSystemStatsAndDaemons(t *testing.T) {
	proc := t.TempDir()
	_ = os.WriteFile(filepath.Join(proc, "uptime"), []byte("1161970.84 8852970.60\n"), 0o600)
	_ = os.WriteFile(filepath.Join(proc, "loadavg"), []byte("0.24 0.48 0.53 1/3293 16067\n"), 0o600)
	_ = os.WriteFile(filepath.Join(proc, "meminfo"), []byte("MemTotal:        7825136 kB\nMemAvailable:    3895872 kB\n"), 0o600)

	pid10 := filepath.Join(proc, "10")
	pid20 := filepath.Join(proc, "20")
	_ = os.MkdirAll(pid10, 0o700)
	_ = os.MkdirAll(pid20, 0o700)
	_ = os.WriteFile(filepath.Join(pid10, "comm"), []byte("tailscaled\n"), 0o600)
	_ = os.WriteFile(filepath.Join(pid20, "comm"), []byte("sh\n"), 0o600)
	_ = os.WriteFile(filepath.Join(pid20, "cmdline"), []byte("/system/bin/sh\x00/data/adb/vr25/acc/accd\x00"), 0o600)

	sys, err := ReadSystemStats(proc, proc)
	if err != nil {
		t.Fatalf("ReadSystemStats failed: %v", err)
	}
	if sys.Load1 != 0.24 || sys.MemTotalBytes != 7825136*1024 || sys.MemAvailableBytes != 3895872*1024 {
		t.Fatalf("unexpected system stats: %+v", sys)
	}

	daemons := ReadDaemons(proc, DeviceInfo{ADBTCPPort: "5555"}, ACCAConfig{Configured: true, ResumePct: 70, PausePct: 75})
	if !daemons[0].Running || daemons[0].PID != 10 {
		t.Fatalf("expected tailscaled running, got %+v", daemons[0])
	}
	if !daemons[1].Running || daemons[1].PID != 20 {
		t.Fatalf("expected accd running via cmdline, got %+v", daemons[1])
	}
}
