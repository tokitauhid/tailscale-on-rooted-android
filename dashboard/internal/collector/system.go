package collector

import (
	"bufio"
	"bytes"
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// DeviceInfo caches largely static host metadata.
type DeviceInfo struct {
	Model          string `json:"model"`
	AndroidVersion string `json:"android_version"`
	BuildID        string `json:"build_id"`
	Kernel         string `json:"kernel"`
	ADBTCPPort     string `json:"adb_tcp_port"`
	CPUCores       int    `json:"cpu_cores"`
}

// SystemStats holds host CPU, memory, uptime, storage, and Wi-Fi link telemetry.
type SystemStats struct {
	UptimeSeconds     float64 `json:"uptime_seconds"`
	Load1             float64 `json:"load1"`
	Load5             float64 `json:"load5"`
	Load15            float64 `json:"load15"`
	MemTotalBytes     uint64  `json:"mem_total_bytes"`
	MemAvailableBytes uint64  `json:"mem_available_bytes"`
	MemUsedBytes      uint64  `json:"mem_used_bytes"`
	MemUsedPct        float64 `json:"mem_used_pct"`
	StorageTotalBytes uint64  `json:"storage_total_bytes"`
	StorageUsedBytes  uint64  `json:"storage_used_bytes"`
	StorageAvailBytes uint64  `json:"storage_avail_bytes"`
	StorageUsedPct    float64 `json:"storage_used_pct"`
}

// WifiStats stores Wi-Fi uplink radio and address metrics (no SSID/BSSID).
type WifiStats struct {
	Available     bool   `json:"available"`
	RSSI          int    `json:"rssi_dbm"`
	LinkSpeedMbps int    `json:"link_speed_mbps"`
	FreqMHz       int    `json:"freq_mhz"`
	IPv4          string `json:"ipv4"`
}

// InterfaceCounters stores cumulative byte/error counters and instantaneous throughput.
type InterfaceCounters struct {
	Name      string  `json:"name"`
	Present   bool    `json:"present"`
	RxBytes   uint64  `json:"rx_bytes"`
	TxBytes   uint64  `json:"tx_bytes"`
	RxPackets uint64  `json:"rx_packets"`
	TxPackets uint64  `json:"tx_packets"`
	RxErrors  uint64  `json:"rx_errors"`
	TxErrors  uint64  `json:"tx_errors"`
	RxDrops   uint64  `json:"rx_drops"`
	TxDrops   uint64  `json:"tx_drops"`
	RxBps     float64 `json:"rx_bps"`
	TxBps     float64 `json:"tx_bps"`
}

// NetworkStats groups monitored network interfaces and Wi-Fi uplink stats.
type NetworkStats struct {
	Tailscale InterfaceCounters `json:"tailscale0"`
	Wlan      InterfaceCounters `json:"wlan0"`
	Wifi      WifiStats         `json:"wifi"`
}

// DaemonStatus describes process health for key gateway services.
type DaemonStatus struct {
	Name    string `json:"name"`
	Detail  string `json:"detail"`
	Running bool   `json:"running"`
	PID     int    `json:"pid,omitempty"`
	Warn    bool   `json:"warn,omitempty"`
}

// ReadDeviceInfo collects largely static device properties once at startup.
func ReadDeviceInfo(ctx context.Context) DeviceInfo {
	info := DeviceInfo{
		Model:          getProp(ctx, "ro.product.model"),
		AndroidVersion: getProp(ctx, "ro.build.version.release"),
		BuildID:        getProp(ctx, "ro.build.display.id"),
		ADBTCPPort:     getProp(ctx, "service.adb.tcp.port"),
		Kernel:         readKernelRelease(ctx),
		CPUCores:       runtime.NumCPU(),
	}
	if info.Model == "" {
		info.Model = "Android Gateway"
	}
	return info
}

func getProp(ctx context.Context, key string) string {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "getprop", key).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func readKernelRelease(ctx context.Context) string {
	if data, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil {
		if s := strings.TrimSpace(string(data)); s != "" {
			return s
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "uname", "-r").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ReadSystemStats parses /proc/uptime, /proc/loadavg, /proc/meminfo, and /data disk stats.
func ReadSystemStats(procDir, storagePath string) (SystemStats, error) {
	if procDir == "" {
		procDir = "/proc"
	}
	if storagePath == "" {
		storagePath = "/data"
	}

	var stats SystemStats

	if b, err := os.ReadFile(filepath.Join(procDir, "uptime")); err == nil {
		stats.UptimeSeconds = ParseUptime(string(b))
	} else {
		return stats, err
	}

	if b, err := os.ReadFile(filepath.Join(procDir, "loadavg")); err == nil {
		stats.Load1, stats.Load5, stats.Load15 = ParseLoadAvg(string(b))
	} else {
		return stats, err
	}

	if b, err := os.ReadFile(filepath.Join(procDir, "meminfo")); err == nil {
		stats.MemTotalBytes, stats.MemAvailableBytes = ParseMemInfo(string(b))
		if stats.MemTotalBytes >= stats.MemAvailableBytes {
			stats.MemUsedBytes = stats.MemTotalBytes - stats.MemAvailableBytes
		}
		if stats.MemTotalBytes > 0 {
			stats.MemUsedPct = round1(float64(stats.MemUsedBytes) / float64(stats.MemTotalBytes) * 100.0)
		}
	} else {
		return stats, err
	}

	var st syscall.Statfs_t
	if err := syscall.Statfs(storagePath, &st); err == nil && st.Blocks > 0 {
		bsize := uint64(st.Bsize)
		stats.StorageTotalBytes = st.Blocks * bsize
		stats.StorageAvailBytes = st.Bavail * bsize
		freeTotal := st.Bfree * bsize
		if stats.StorageTotalBytes >= freeTotal {
			stats.StorageUsedBytes = stats.StorageTotalBytes - freeTotal
		}
		stats.StorageUsedPct = round1(float64(stats.StorageUsedBytes) / float64(stats.StorageTotalBytes) * 100.0)
	}

	return stats, nil
}

// ParseUptime extracts system uptime in seconds from /proc/uptime content.
func ParseUptime(content string) float64 {
	fields := strings.Fields(content)
	if len(fields) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(fields[0], 64)
	return v
}

// ParseLoadAvg extracts 1m, 5m, and 15m load averages from /proc/loadavg content.
func ParseLoadAvg(content string) (float64, float64, float64) {
	fields := strings.Fields(content)
	if len(fields) < 3 {
		return 0, 0, 0
	}
	l1, _ := strconv.ParseFloat(fields[0], 64)
	l5, _ := strconv.ParseFloat(fields[1], 64)
	l15, _ := strconv.ParseFloat(fields[2], 64)
	return l1, l5, l15
}

// ParseMemInfo extracts MemTotal and MemAvailable in bytes from /proc/meminfo.
func ParseMemInfo(content string) (totalBytes uint64, availBytes uint64) {
	var memFree, buffers, cached uint64
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := scanner.Text()
		colon := strings.IndexByte(line, ':')
		if colon < 0 {
			continue
		}
		key := strings.TrimSpace(line[:colon])
		fields := strings.Fields(line[colon+1:])
		if len(fields) == 0 {
			continue
		}
		kb, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil {
			continue
		}
		bytesVal := kb * 1024
		switch key {
		case "MemTotal":
			totalBytes = bytesVal
		case "MemAvailable":
			availBytes = bytesVal
		case "MemFree":
			memFree = bytesVal
		case "Buffers":
			buffers = bytesVal
		case "Cached":
			cached = bytesVal
		}
	}
	if availBytes == 0 && totalBytes > 0 {
		availBytes = memFree + buffers + cached
	}
	return totalBytes, availBytes
}

// ParseNetDev parses /proc/net/dev into a map keyed by interface name.
func ParseNetDev(content string) map[string]InterfaceCounters {
	out := make(map[string]InterfaceCounters)
	scanner := bufio.NewScanner(strings.NewReader(content))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		colon := strings.IndexByte(line, ':')
		if colon <= 0 {
			continue
		}
		iface := strings.TrimSpace(line[:colon])
		fields := strings.Fields(line[colon+1:])
		if len(fields) < 12 {
			continue
		}
		rxBytes, _ := strconv.ParseUint(fields[0], 10, 64)
		rxPkts, _ := strconv.ParseUint(fields[1], 10, 64)
		rxErrs, _ := strconv.ParseUint(fields[2], 10, 64)
		rxDrop, _ := strconv.ParseUint(fields[3], 10, 64)
		txBytes, _ := strconv.ParseUint(fields[8], 10, 64)
		txPkts, _ := strconv.ParseUint(fields[9], 10, 64)
		txErrs, _ := strconv.ParseUint(fields[10], 10, 64)
		txDrop, _ := strconv.ParseUint(fields[11], 10, 64)

		out[iface] = InterfaceCounters{
			Name:      iface,
			Present:   true,
			RxBytes:   rxBytes,
			TxBytes:   txBytes,
			RxPackets: rxPkts,
			TxPackets: txPkts,
			RxErrors:  rxErrs,
			TxErrors:  txErrs,
			RxDrops:   rxDrop,
			TxDrops:   txDrop,
		}
	}
	return out
}

// ReadNetDev reads /proc/net/dev from procDir.
func ReadNetDev(procDir string) (map[string]InterfaceCounters, error) {
	if procDir == "" {
		procDir = "/proc"
	}
	b, err := os.ReadFile(filepath.Join(procDir, "net/dev"))
	if err != nil {
		return nil, err
	}
	return ParseNetDev(string(b)), nil
}

// ComputeRates calculates RX/TX bytes per second between two snapshots.
func ComputeRates(prev, curr InterfaceCounters, dt time.Duration) InterfaceCounters {
	if !prev.Present || !curr.Present || dt <= 0 {
		return curr
	}
	secs := dt.Seconds()
	if curr.RxBytes >= prev.RxBytes {
		curr.RxBps = math.Round(float64(curr.RxBytes-prev.RxBytes) / secs)
	}
	if curr.TxBytes >= prev.TxBytes {
		curr.TxBps = math.Round(float64(curr.TxBytes-prev.TxBytes) / secs)
	}
	return curr
}

var (
	reWifiRSSI  = regexp.MustCompile(`RSSI:\s*(-?\d+)`)
	reWifiSpeed = regexp.MustCompile(`Link speed:\s*(\d+)Mbps`)
	reWifiFreq  = regexp.MustCompile(`Frequency:\s*(\d+)MHz`)
	reWifiIP    = regexp.MustCompile(`IP:\s*/?(\d+\.\d+\.\d+\.\d+)`)
)

// ReadWifiStats runs dumpsys wifi with a short timeout and parses sanitized radio stats.
func ReadWifiStats(ctx context.Context) WifiStats {
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, "dumpsys", "wifi").Output()
	if err != nil {
		return WifiStats{}
	}
	return ParseWifiDumpsys(string(out))
}

// ParseWifiDumpsys extracts RSSI, link speed, frequency, and IPv4 from dumpsys wifi without retaining SSID or MAC.
func ParseWifiDumpsys(output string) WifiStats {
	scanner := bufio.NewScanner(strings.NewReader(output))
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.Contains(line, "mWifiInfo ") {
			continue
		}
		var ws WifiStats
		if m := reWifiRSSI.FindStringSubmatch(line); len(m) == 2 {
			ws.RSSI, _ = strconv.Atoi(m[1])
			ws.Available = true
		}
		if m := reWifiSpeed.FindStringSubmatch(line); len(m) == 2 {
			ws.LinkSpeedMbps, _ = strconv.Atoi(m[1])
			ws.Available = true
		}
		if m := reWifiFreq.FindStringSubmatch(line); len(m) == 2 {
			ws.FreqMHz, _ = strconv.Atoi(m[1])
		}
		if m := reWifiIP.FindStringSubmatch(line); len(m) == 2 {
			ws.IPv4 = m[1]
			ws.Available = true
		}
		if ws.Available {
			return ws
		}
	}
	return WifiStats{}
}

// ReadDaemons checks /proc for tailscaled, accd, sshd, and adbd.
func ReadDaemons(procDir string, dev DeviceInfo, acca ACCAConfig) []DaemonStatus {
	if procDir == "" {
		procDir = "/proc"
	}
	pids := scanProcDaemons(procDir)

	accaDetail := "Magisk vr25/acc"
	if acca.Configured {
		accaDetail = "Magisk vr25/acc · " + strconv.Itoa(acca.ResumePct) + "–" + strconv.Itoa(acca.PausePct) + "% lock"
	}
	adbDetail := "USB debugging"
	adbWarn := false
	if dev.ADBTCPPort != "" && dev.ADBTCPPort != "-1" {
		adbDetail = "TCP/IP debugging · :" + dev.ADBTCPPort
		adbWarn = true
	}

	return []DaemonStatus{
		{
			Name:    "tailscaled",
			Detail:  "Magisk service · tun tailscale0",
			Running: pids["tailscaled"] > 0,
			PID:     pids["tailscaled"],
		},
		{
			Name:    "accd",
			Detail:  accaDetail,
			Running: pids["accd"] > 0,
			PID:     pids["accd"],
		},
		{
			Name:    "sshd",
			Detail:  "MagiskSSH · :22 (key auth)",
			Running: pids["sshd"] > 0,
			PID:     pids["sshd"],
		},
		{
			Name:    "cloudflared",
			Detail:  "Magisk tunnel · oneplus.tokitauhid.com",
			Running: pids["cloudflared"] > 0,
			PID:     pids["cloudflared"],
		},
		{
			Name:    "gateway-watchdog",
			Detail:  "Magisk 7-state LAN/route watchdog",
			Running: pids["gateway-watchdog"] > 0,
			PID:     pids["gateway-watchdog"],
		},
		{
			Name:    "adbd",
			Detail:  adbDetail,
			Running: pids["adbd"] > 0,
			PID:     pids["adbd"],
			Warn:    adbWarn && pids["adbd"] > 0,
		},
	}
}

func scanProcDaemons(procDir string) map[string]int {
	found := map[string]int{}
	entries, err := os.ReadDir(procDir)
	if err != nil {
		return found
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil || pid <= 0 {
			continue
		}
		commBytes, _ := os.ReadFile(filepath.Join(procDir, entry.Name(), "comm"))
		comm := strings.TrimSpace(string(commBytes))
		cmdBytes, _ := os.ReadFile(filepath.Join(procDir, entry.Name(), "cmdline"))
		cmdline := strings.ReplaceAll(string(bytes.TrimRight(cmdBytes, "\x00")), "\x00", " ")

		switch {
		case comm == "tailscaled" || strings.Contains(cmdline, "/tailscaled") || strings.HasPrefix(cmdline, "tailscaled"):
			if found["tailscaled"] == 0 {
				found["tailscaled"] = pid
			}
		case comm == "accd" || strings.Contains(cmdline, "vr25/acc/accd") || strings.Contains(cmdline, "/accd"):
			if found["accd"] == 0 {
				found["accd"] = pid
			}
		case comm == "sshd" || strings.Contains(cmdline, "/sshd"):
			if found["sshd"] == 0 {
				found["sshd"] = pid
			}
		case comm == "cloudflared" || strings.Contains(cmdline, "/cloudflared"):
			if found["cloudflared"] == 0 {
				found["cloudflared"] = pid
			}
		case strings.Contains(cmdline, "gateway-watchdog.sh") || strings.Contains(cmdline, "watchdog-supervisor.sh"):
			if found["gateway-watchdog"] == 0 {
				found["gateway-watchdog"] = pid
			}
		case comm == "adbd" || strings.Contains(cmdline, "/adbd"):
			if found["adbd"] == 0 {
				found["adbd"] = pid
			}
		}
	}
	return found
}
