package config

import (
	"encoding/json"
	"errors"
	"os"
)

// ProbeTarget defines an HTTP endpoint checked periodically over the gateway's uplink.
type ProbeTarget struct {
	Name   string `json:"name"`
	URL    string `json:"url"`
	Subnet string `json:"subnet"`
}

// Config holds runtime settings for tailscale-dash.
type Config struct {
	Port                int           `json:"port"`
	BindInterface       string        `json:"bind_interface"`
	TailscaleSocket     string        `json:"tailscale_socket"`
	PollIntervalSeconds int           `json:"poll_interval_seconds"`
	ProbeIntervalSeconds int          `json:"probe_interval_seconds"`
	ProbeTimeoutSeconds int           `json:"probe_timeout_seconds"`
	HistoryCapacity     int           `json:"history_capacity"`
	Probes              []ProbeTarget `json:"probes"`
}

// Default returns baseline runtime settings.
func Default() Config {
	return Config{
		Port:                 8080,
		BindInterface:        "tailscale0",
		TailscaleSocket:      "/data/adb/tailscale/tailscaled.sock",
		PollIntervalSeconds:  30,
		ProbeIntervalSeconds: 30,
		ProbeTimeoutSeconds:  3,
		HistoryCapacity:      2880,
		Probes:               nil,
	}
}

// Load reads Config from path, falling back to Default if path is empty or missing.
func Load(path string) (Config, error) {
	cfg := Default()
	if path == "" {
		return cfg, nil
	}

	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return cfg, err
	}

	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, err
	}

	def := Default()
	if cfg.Port <= 0 {
		cfg.Port = def.Port
	}
	if cfg.BindInterface == "" {
		cfg.BindInterface = def.BindInterface
	}
	if cfg.TailscaleSocket == "" {
		cfg.TailscaleSocket = def.TailscaleSocket
	}
	if cfg.PollIntervalSeconds <= 0 {
		cfg.PollIntervalSeconds = def.PollIntervalSeconds
	}
	if cfg.ProbeIntervalSeconds <= 0 {
		cfg.ProbeIntervalSeconds = def.ProbeIntervalSeconds
	}
	if cfg.ProbeTimeoutSeconds <= 0 {
		cfg.ProbeTimeoutSeconds = def.ProbeTimeoutSeconds
	}
	if cfg.HistoryCapacity <= 0 {
		cfg.HistoryCapacity = def.HistoryCapacity
	}
	return cfg, nil
}
