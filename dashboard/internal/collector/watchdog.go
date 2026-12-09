package collector

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	DefaultWatchdogDataDir    = "/data/adb/gateway-watchdog"
	DefaultWatchdogTmpDir     = "/dev/gateway-watchdog"
	DefaultUSBOnlinePath      = "/sys/class/power_supply/usb/present"
	watchdogStaleThresholdSec = 180
)

// WatchdogStats captures read-only state from gateway-watchdog's tmpfs and data files.
type WatchdogStats struct {
	Installed         bool     `json:"installed"`
	Running           bool     `json:"running"`
	Disabled          bool     `json:"disabled"`
	State             string   `json:"state"`
	SupervisorPID     int      `json:"supervisor_pid,omitempty"`
	WatchdogPID       int      `json:"watchdog_pid,omitempty"`
	HeartbeatUnix     int64    `json:"heartbeat_unix,omitempty"`
	HeartbeatAgeSec   *int64   `json:"heartbeat_age_sec,omitempty"`
	HeartbeatStale    bool     `json:"heartbeat_stale"`
	USBPresent        *bool    `json:"usb_present,omitempty"`
	Reboots24h        int      `json:"reboots_24h"`
	MaxReboots24h     int      `json:"max_reboots_24h"`
	IncidentCount     int      `json:"incident_count"`
	LastIncident      string   `json:"last_incident,omitempty"`
	RecentLogs        []string `json:"recent_logs"`
}

// ReadWatchdog reads gateway-watchdog status from RAM tmpfs and /data/adb/gateway-watchdog (read-only).
func ReadWatchdog(dataDir, tmpDir, usbPresentPath, procDir string, now time.Time) WatchdogStats {
	if dataDir == "" {
		dataDir = DefaultWatchdogDataDir
	}
	if tmpDir == "" {
		tmpDir = DefaultWatchdogTmpDir
	}
	if usbPresentPath == "" {
		usbPresentPath = DefaultUSBOnlinePath
	}
	if procDir == "" {
		procDir = "/proc"
	}

	stats := WatchdogStats{
		State:         "UNKNOWN",
		MaxReboots24h: 3,
		RecentLogs:    []string{},
	}

	if _, err := os.Stat(dataDir); err == nil {
		stats.Installed = true
	}
	if _, err := os.Stat(tmpDir); err == nil {
		stats.Installed = true
	}

	if _, err := os.Stat(filepath.Join(dataDir, "disable")); err == nil {
		stats.Disabled = true
	}

	if stBytes, err := os.ReadFile(filepath.Join(tmpDir, "state")); err == nil {
		if st := strings.TrimSpace(string(stBytes)); st != "" {
			stats.State = st
		}
	}

	stats.SupervisorPID = readPIDFile(filepath.Join(tmpDir, "supervisor.pid"))
	stats.WatchdogPID = readPIDFile(filepath.Join(tmpDir, "watchdog.pid"))
	if stats.WatchdogPID > 0 {
		if _, err := os.Stat(filepath.Join(procDir, strconv.Itoa(stats.WatchdogPID))); err == nil {
			stats.Running = true
		}
	}

	if hbBytes, err := os.ReadFile(filepath.Join(tmpDir, "heartbeat")); err == nil {
		if hb, err := strconv.ParseInt(strings.TrimSpace(string(hbBytes)), 10, 64); err == nil && hb > 0 {
			stats.HeartbeatUnix = hb
			age := now.Unix() - hb
			if age < 0 {
				age = 0
			}
			stats.HeartbeatAgeSec = &age
			stats.HeartbeatStale = age > watchdogStaleThresholdSec
		}
	}

	if usbBytes, err := os.ReadFile(usbPresentPath); err == nil {
		v := strings.TrimSpace(string(usbBytes))
		if v == "0" || v == "1" {
			present := v == "1"
			stats.USBPresent = &present
		}
	}

	if maxR := readConfInt(filepath.Join(dataDir, "watchdog.conf"), "MAX_REBOOTS_24H"); maxR > 0 {
		stats.MaxReboots24h = maxR
	}
	stats.Reboots24h = countRecentReboots(filepath.Join(dataDir, "reboots.history"), now)

	stats.IncidentCount, stats.LastIncident = readIncidentSummary(filepath.Join(dataDir, "incidents.log"))
	stats.RecentLogs = readTailLines(filepath.Join(dataDir, "watchdog.log"), 10)

	return stats
}

func readPIDFile(path string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return 0
	}
	return pid
}

func readConfInt(path, key string) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return 0
}

func countRecentReboots(path string, now time.Time) int {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0
	}
	cutoff := now.Unix() - 86400
	count := 0
	for _, line := range strings.Split(string(b), "\n") {
		ts, err := strconv.ParseInt(strings.TrimSpace(line), 10, 64)
		if err != nil {
			continue
		}
		if ts >= cutoff && ts <= now.Unix() {
			count++
		}
	}
	return count
}

func readIncidentSummary(path string) (int, string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, ""
	}
	count := 0
	last := ""
	for _, line := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(line, "=== INCIDENT ") {
			count++
			trimmed := strings.TrimPrefix(line, "=== INCIDENT ")
			trimmed = strings.TrimSuffix(trimmed, " ===")
			last = strings.TrimSpace(trimmed)
		}
	}
	return count, last
}

func readTailLines(path string, maxLines int) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return []string{}
	}
	var lines []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) > maxLines {
		lines = lines[len(lines)-maxLines:]
	}
	return lines
}
