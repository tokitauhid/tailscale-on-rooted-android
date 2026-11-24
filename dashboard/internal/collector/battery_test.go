package collector

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadBattery(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"capacity":           "74\n",
		"status":             "Discharging\n",
		"temp":               "305\n",
		"charger_temp":       "321\n",
		"connecter_temp":     "28\n",
		"voltage_now":        "3887000\n",
		"current_now":        "93000\n",
		"charging_enabled":   "0\n",
		"charge_type":        "N/A\n",
		"charge_full":        "2065000\n",
		"charge_full_design": "3640000\n",
	}
	for name, val := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(val), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	accaPath := filepath.Join(dir, "config.txt")
	accaContent := `# ACC config
capacity=(0 101 70 75 false)
temperature=(40 60 90 65)
`
	if err := os.WriteFile(accaPath, []byte(accaContent), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ReadBattery(dir, accaPath)
	if err != nil {
		t.Fatalf("ReadBattery failed: %v", err)
	}
	if got.CapacityPct != 74 {
		t.Fatalf("CapacityPct = %d, want 74", got.CapacityPct)
	}
	if got.Status != "Discharging" {
		t.Fatalf("Status = %q, want Discharging", got.Status)
	}
	if got.TempC != 30.5 {
		t.Fatalf("TempC = %v, want 30.5", got.TempC)
	}
	if got.ChargerTempC != 32.1 {
		t.Fatalf("ChargerTempC = %v, want 32.1", got.ChargerTempC)
	}
	if got.PortTempC != 28.0 {
		t.Fatalf("PortTempC = %v, want 28.0", got.PortTempC)
	}
	if got.VoltageV != 3.89 {
		t.Fatalf("VoltageV = %v, want 3.89", got.VoltageV)
	}
	if got.CurrentMa != -93 {
		t.Fatalf("CurrentMa = %v, want -93", got.CurrentMa)
	}
	if got.ChargingEnabled {
		t.Fatalf("expected ChargingEnabled false")
	}
	if got.ChargeFullMah != 2065 || got.ChargeDesignMah != 3640 {
		t.Fatalf("unexpected mah: %d / %d", got.ChargeFullMah, got.ChargeDesignMah)
	}
	if got.HealthPct != 56.7 {
		t.Fatalf("HealthPct = %v, want 56.7", got.HealthPct)
	}
	if !got.ACCA.Configured || got.ACCA.ResumePct != 70 || got.ACCA.PausePct != 75 || got.ACCA.CooldownTempC != 40 || got.ACCA.MaxTempC != 60 {
		t.Fatalf("unexpected ACCA config: %+v", got.ACCA)
	}
}
