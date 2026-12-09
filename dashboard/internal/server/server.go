package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"tailscale-dash/internal/collector"
	"tailscale-dash/internal/config"
	"tailscale-dash/internal/history"
)

// StatsResponse is the live JSON payload returned by GET /api/stats.
type StatsResponse struct {
	Status          string                    `json:"status"`
	GeneratedAt     string                    `json:"generated_at"`
	GeneratedUnix   int64                     `json:"generated_unix"`
	BindAddr        string                    `json:"bind_addr"`
	BindInterface   string                    `json:"bind_interface"`
	PollIntervalSec int                       `json:"poll_interval_seconds"`
	Device          collector.DeviceInfo      `json:"device"`
	Tailscale       *collector.TailscaleStats `json:"tailscale"`
	Battery         *collector.BatteryStats   `json:"battery"`
	System          *collector.SystemStats    `json:"system"`
	Network         collector.NetworkStats    `json:"network"`
	Daemons         []collector.DaemonStatus  `json:"daemons"`
	Watchdog        *collector.WatchdogStats  `json:"watchdog,omitempty"`
	Probes          []collector.ProbeResult   `json:"probes"`
	History         []history.Sample          `json:"history"`
	Errors          []string                  `json:"errors,omitempty"`
}

// State holds live telemetry snapshots, rate baselines, and the 24h ring buffer.
type State struct {
	cfg      config.Config
	device   collector.DeviceInfo
	bindAddr string
	ring     *history.Ring

	mu           sync.RWMutex
	tailscale    *collector.TailscaleStats
	battery      *collector.BatteryStats
	system       *collector.SystemStats
	network      collector.NetworkStats
	daemons      []collector.DaemonStatus
	watchdog     *collector.WatchdogStats
	probes       []collector.ProbeResult
	errors       []string
	prevNet      map[string]collector.InterfaceCounters
	prevNetAt    time.Time
	lastSampleAt time.Time
	updatedAt    time.Time
}

// NewState initializes telemetry state for the configured gateway.
func NewState(cfg config.Config, dev collector.DeviceInfo, bindAddr string) *State {
	return &State{
		cfg:      cfg,
		device:   dev,
		bindAddr: bindAddr,
		ring:     history.NewRing(cfg.HistoryCapacity),
		probes:   []collector.ProbeResult{},
		daemons:  []collector.DaemonStatus{},
	}
}

// SetBindAddr records the resolved listen address shown in /healthz and /api/stats.
func (s *State) SetBindAddr(addr string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.bindAddr = addr
}

// CollectFast refreshes battery, system, network counters, Wi-Fi, Tailscale, and daemons.
func (s *State) CollectFast(ctx context.Context) {
	now := time.Now().UTC()
	var errs []string

	batt, battErr := collector.ReadBattery("", "")
	if battErr != nil {
		errs = append(errs, "battery: "+battErr.Error())
	}

	sys, sysErr := collector.ReadSystemStats("", "")
	if sysErr != nil {
		errs = append(errs, "system: "+sysErr.Error())
	}

	netMap, netErr := collector.ReadNetDev("")
	if netErr != nil {
		errs = append(errs, "netdev: "+netErr.Error())
	}

	ts, tsErr := collector.ReadTailscale(ctx, s.cfg.TailscaleSocket, now)
	if tsErr != nil {
		errs = append(errs, "tailscale: "+tsErr.Error())
	}

	wifi := collector.ReadWifiStats(ctx)

	var accaCfg collector.ACCAConfig
	if battErr == nil {
		accaCfg = batt.ACCA
	} else if parsed, err := collector.ParseACCAConfigFile(collector.DefaultACCAConfigPath); err == nil {
		accaCfg = parsed
	}
	daemons := collector.ReadDaemons("", s.device, accaCfg)
	wd := collector.ReadWatchdog("", "", "", "", now)

	s.mu.Lock()
	defer s.mu.Unlock()

	var networkStats collector.NetworkStats
	networkStats.Wifi = wifi
	if netErr == nil {
		dt := now.Sub(s.prevNetAt)
		tsIf := netMap["tailscale0"]
		wlanIf := netMap["wlan0"]
		if !s.prevNetAt.IsZero() && dt > 0 {
			if prev, ok := s.prevNet["tailscale0"]; ok {
				tsIf = collector.ComputeRates(prev, tsIf, dt)
			}
			if prev, ok := s.prevNet["wlan0"]; ok {
				wlanIf = collector.ComputeRates(prev, wlanIf, dt)
			}
		}
		networkStats.Tailscale = tsIf
		networkStats.Wlan = wlanIf
		s.prevNet = netMap
		s.prevNetAt = now
	}

	if battErr == nil {
		s.battery = &batt
	} else {
		s.battery = nil
	}
	if sysErr == nil {
		s.system = &sys
	} else {
		s.system = nil
	}
	if tsErr == nil {
		s.tailscale = &ts
	} else {
		s.tailscale = nil
	}
	s.network = networkStats
	s.daemons = daemons
	s.watchdog = &wd
	s.errors = errs
	s.updatedAt = now

	sampleInterval := time.Duration(s.cfg.PollIntervalSeconds) * time.Second
	if sampleInterval <= 0 {
		sampleInterval = 30 * time.Second
	}
	if s.lastSampleAt.IsZero() || now.Sub(s.lastSampleAt) >= sampleInterval {
		sample := history.Sample{
			Timestamp: now.Unix(),
			RxBps:     networkStats.Tailscale.RxBps,
			TxBps:     networkStats.Tailscale.TxBps,
			WlanRxBps: networkStats.Wlan.RxBps,
			WlanTxBps: networkStats.Wlan.TxBps,
		}
		if battErr == nil {
			sample.BatteryPct = batt.CapacityPct
			sample.BatteryTempC = batt.TempC
			sample.ChargerTempC = batt.ChargerTempC
			sample.CurrentMa = batt.CurrentMa
		}
		if sysErr == nil {
			sample.Load1 = sys.Load1
			sample.MemUsedPct = sys.MemUsedPct
		}
		s.ring.Add(sample)
		s.lastSampleAt = now
	}
}

// CollectProbes refreshes configured HTTP intranet probe results.
func (s *State) CollectProbes(ctx context.Context) {
	timeout := time.Duration(s.cfg.ProbeTimeoutSeconds) * time.Second
	results := collector.RunProbes(ctx, s.cfg.Probes, timeout)

	s.mu.Lock()
	s.probes = results
	s.mu.Unlock()
}

// Snapshot builds a StatsResponse for the requested history range ("1h", "6h", "24h").
func (s *State) Snapshot(rangeParam string) StatsResponse {
	now := time.Now().UTC()
	var window time.Duration
	switch rangeParam {
	case "1h":
		window = time.Hour
	case "6h":
		window = 6 * time.Hour
	default:
		window = 24 * time.Hour
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	genTime := s.updatedAt
	if genTime.IsZero() {
		genTime = now
	}

	probesCopy := make([]collector.ProbeResult, len(s.probes))
	copy(probesCopy, s.probes)
	daemonsCopy := make([]collector.DaemonStatus, len(s.daemons))
	copy(daemonsCopy, s.daemons)
	errsCopy := make([]string, len(s.errors))
	copy(errsCopy, s.errors)

	resp := StatsResponse{
		GeneratedAt:     genTime.Format(time.RFC3339),
		GeneratedUnix:   genTime.Unix(),
		BindAddr:        s.bindAddr,
		BindInterface:   s.cfg.BindInterface,
		PollIntervalSec: s.cfg.PollIntervalSeconds,
		Device:          s.device,
		Tailscale:       s.tailscale,
		Battery:         s.battery,
		System:          s.system,
		Network:         s.network,
		Daemons:         daemonsCopy,
		Watchdog:        s.watchdog,
		Probes:          probesCopy,
		History:         s.ring.Query(now.Add(-window).Unix()),
		Errors:          errsCopy,
	}
	resp.Status = computeStatus(resp)
	return resp
}

func computeStatus(r StatsResponse) string {
	if len(r.Errors) > 0 || r.Tailscale == nil || r.Tailscale.BackendState != "Running" {
		return "degraded"
	}
	for _, p := range r.Probes {
		if !p.OK {
			return "degraded"
		}
	}
	if r.Battery != nil && r.Battery.ACCA.Configured {
		if r.Battery.ACCA.CooldownTempC > 0 && r.Battery.TempC >= float64(r.Battery.ACCA.CooldownTempC) {
			return "warn"
		}
		if r.Battery.ACCA.PausePct > 0 && r.Battery.CapacityPct > r.Battery.ACCA.PausePct+2 {
			return "warn"
		}
	}
	return "healthy"
}

// NewHandler wires read-only HTTP endpoints and embedded static web assets.
func NewHandler(state *State, webFS fs.FS) (http.Handler, error) {
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		return nil, fmt.Errorf("sub embedded web fs: %w", err)
	}
	fileSrv := http.FileServer(http.FS(sub))

	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		state.mu.RLock()
		bind := state.bindAddr
		state.mu.RUnlock()

		writeJSON(w, http.StatusOK, map[string]string{
			"status": "ok",
			"bind":   bind,
		})
	})

	mux.HandleFunc("/api/stats", func(w http.ResponseWriter, r *http.Request) {
		resp := state.Snapshot(r.URL.Query().Get("range"))
		writeJSON(w, http.StatusOK, resp)
	})

	mux.HandleFunc("/api/logs", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		source := q.Get("source")
		if source == "" {
			source = "watchdog"
		}
		lines := 0
		if rawLines := q.Get("lines"); rawLines != "" {
			if n, err := strconv.Atoi(rawLines); err == nil {
				lines = n
			}
		}
		payload, err := collector.ReadLog(r.Context(), source, lines, nil)
		if err != nil {
			var unknownErr collector.ErrUnknownLogSource
			if errors.As(err, &unknownErr) {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if q.Get("download") == "1" {
			filename := fmt.Sprintf("%s-%s.log", payload.Source, time.Now().UTC().Format("20060102-150405"))
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
			w.Header().Set("Cache-Control", "no-store, max-age=0")
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(payload.Content + "\n"))
			return
		}
		writeJSON(w, http.StatusOK, payload)
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store, max-age=0")
		fileSrv.ServeHTTP(w, r)
	})

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		mux.ServeHTTP(w, r)
	}), nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

// ResolveInterfaceIPv4 returns the primary IPv4 address assigned to ifaceName.
func ResolveInterfaceIPv4(ifaceName string) (string, error) {
	iface, err := net.InterfaceByName(ifaceName)
	if err != nil {
		return "", err
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return "", err
	}
	for _, a := range addrs {
		ipNet, ok := a.(*net.IPNet)
		if !ok {
			continue
		}
		ip4 := ipNet.IP.To4()
		if ip4 == nil || ip4.IsLoopback() {
			continue
		}
		return ip4.String(), nil
	}
	return "", errors.New("no IPv4 address on interface " + ifaceName)
}

// WaitForInterfaceIPv4 polls until ifaceName has an IPv4 address or ctx is canceled.
func WaitForInterfaceIPv4(ctx context.Context, ifaceName string, port int, retryEvery time.Duration) (string, error) {
	if retryEvery <= 0 {
		retryEvery = 2 * time.Second
	}
	for {
		if ip, err := ResolveInterfaceIPv4(ifaceName); err == nil {
			return net.JoinHostPort(ip, strconv.Itoa(port)), nil
		}
		select {
		case <-ctx.Done():
			return "", fmt.Errorf("waiting for %s IPv4: %w", ifaceName, ctx.Err())
		case <-time.After(retryEvery):
		}
	}
}
