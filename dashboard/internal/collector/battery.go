package collector

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultBatterySysfsDir = "/sys/class/power_supply/battery"
	DefaultACCAConfigPath  = "/data/adb/vr25/acc-data/config.txt"
)

// ACCAConfig holds thresholds parsed from vr25 ACCA config.txt.
type ACCAConfig struct {
	Configured    bool `json:"configured"`
	ResumePct     int  `json:"resume_pct"`
	PausePct      int  `json:"pause_pct"`
	CooldownTempC int  `json:"cooldown_temp_c"`
	MaxTempC      int  `json:"max_temp_c"`
}

// BatteryStats captures live power supply and ACCA metrics.
type BatteryStats struct {
	CapacityPct     int        `json:"capacity_pct"`
	Status          string     `json:"status"`
	TempC           float64    `json:"temp_c"`
	ChargerTempC    float64    `json:"charger_temp_c"`
	PortTempC       float64    `json:"port_temp_c"`
	VoltageV        float64    `json:"voltage_v"`
	CurrentMa       float64    `json:"current_ma"`
	PowerW          float64    `json:"power_w"`
	ChargingEnabled bool       `json:"charging_enabled"`
	ChargeType      string     `json:"charge_type"`
	ChargeFullMah   int        `json:"charge_full_mah"`
	ChargeDesignMah int        `json:"charge_design_mah"`
	HealthPct       float64    `json:"health_pct"`
	ACCA            ACCAConfig `json:"acca"`
}

// ReadBattery reads battery sysfs values from sysfsDir and ACCA thresholds from accaPath.
func ReadBattery(sysfsDir, accaPath string) (BatteryStats, error) {
	if sysfsDir == "" {
		sysfsDir = DefaultBatterySysfsDir
	}
	if accaPath == "" {
		accaPath = DefaultACCAConfigPath
	}

	var stats BatteryStats

	capVal, err := readSysfsInt(filepath.Join(sysfsDir, "capacity"))
	if err != nil {
		return stats, fmt.Errorf("read capacity: %w", err)
	}
	stats.CapacityPct = capVal

	status, err := readSysfsString(filepath.Join(sysfsDir, "status"))
	if err != nil {
		return stats, fmt.Errorf("read status: %w", err)
	}
	stats.Status = status

	if tempRaw, err := readSysfsFloat(filepath.Join(sysfsDir, "temp")); err == nil {
		stats.TempC = round1(tempRaw / 10.0)
	}
	if chgTempRaw, err := readSysfsFloat(filepath.Join(sysfsDir, "charger_temp")); err == nil {
		stats.ChargerTempC = round1(chgTempRaw / 10.0)
	}
	// Note kernel sysfs spelling: "connecter_temp". It may be reported in °C (e.g. 28) or tenths °C.
	if portTempRaw, err := readSysfsFloat(filepath.Join(sysfsDir, "connecter_temp")); err == nil {
		if portTempRaw > 100 {
			portTempRaw /= 10.0
		}
		stats.PortTempC = round1(portTempRaw)
	}

	if vRaw, err := readSysfsFloat(filepath.Join(sysfsDir, "voltage_now")); err == nil {
		stats.VoltageV = round2(vRaw / 1_000_000.0)
	}
	if cRaw, err := readSysfsFloat(filepath.Join(sysfsDir, "current_now")); err == nil {
		ma := cRaw / 1000.0
		if strings.EqualFold(status, "Discharging") && ma > 0 {
			ma = -ma
		} else if strings.EqualFold(status, "Charging") && ma < 0 {
			ma = -ma
		}
		stats.CurrentMa = math.Round(ma)
	}
	stats.PowerW = round2(stats.VoltageV * (stats.CurrentMa / 1000.0))

	if ce, err := readSysfsString(filepath.Join(sysfsDir, "charging_enabled")); err == nil {
		stats.ChargingEnabled = ce == "1"
	}
	if ct, err := readSysfsString(filepath.Join(sysfsDir, "charge_type")); err == nil {
		stats.ChargeType = ct
	}
	if cf, err := readSysfsInt(filepath.Join(sysfsDir, "charge_full")); err == nil {
		stats.ChargeFullMah = cf / 1000
	}
	if cfd, err := readSysfsInt(filepath.Join(sysfsDir, "charge_full_design")); err == nil {
		stats.ChargeDesignMah = cfd / 1000
	}
	if stats.ChargeDesignMah > 0 && stats.ChargeFullMah > 0 {
		stats.HealthPct = round1(float64(stats.ChargeFullMah) / float64(stats.ChargeDesignMah) * 100.0)
	}

	if acca, err := ParseACCAConfigFile(accaPath); err == nil {
		stats.ACCA = acca
	}

	return stats, nil
}

// ParseACCAConfigFile reads vr25 ACCA config.txt and parses capacity/temperature bands.
func ParseACCAConfigFile(path string) (ACCAConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ACCAConfig{}, err
	}
	return ParseACCAConfig(string(data)), nil
}

// ParseACCAConfig extracts resume/pause capacity and cooldown/max temperature from config text.
func ParseACCAConfig(content string) ACCAConfig {
	var cfg ACCAConfig
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "capacity=(") && strings.Contains(line, ")") {
			inner := line[len("capacity=("):strings.Index(line, ")")]
			fields := strings.Fields(inner)
			if len(fields) >= 4 {
				if resume, err := strconv.Atoi(fields[2]); err == nil {
					cfg.ResumePct = resume
					cfg.Configured = true
				}
				if pause, err := strconv.Atoi(fields[3]); err == nil {
					cfg.PausePct = pause
					cfg.Configured = true
				}
			}
		} else if strings.HasPrefix(line, "temperature=(") && strings.Contains(line, ")") {
			inner := line[len("temperature=("):strings.Index(line, ")")]
			fields := strings.Fields(inner)
			if len(fields) >= 2 {
				if cooldown, err := strconv.Atoi(fields[0]); err == nil {
					cfg.CooldownTempC = cooldown
					cfg.Configured = true
				}
				if maxT, err := strconv.Atoi(fields[1]); err == nil {
					cfg.MaxTempC = maxT
					cfg.Configured = true
				}
			}
		}
	}
	return cfg
}

func readSysfsString(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

func readSysfsInt(path string) (int, error) {
	s, err := readSysfsString(path)
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(s)
}

func readSysfsFloat(path string) (float64, error) {
	s, err := readSysfsString(path)
	if err != nil {
		return 0, err
	}
	return strconv.ParseFloat(s, 64)
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
