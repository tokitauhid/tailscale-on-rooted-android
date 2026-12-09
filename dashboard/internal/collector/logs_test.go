package collector

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadLogAllowlistAndMissing(t *testing.T) {
	if _, err := ReadLog(context.Background(), "../../etc/passwd", 50, nil); !errors.As(err, &ErrUnknownLogSource{}) {
		t.Fatalf("expected ErrUnknownLogSource, got %v", err)
	}

	missingPath := filepath.Join(t.TempDir(), "does-not-exist.log")
	got, err := ReadLog(context.Background(), "watchdog", 50, map[string]string{"watchdog": missingPath})
	if err != nil {
		t.Fatalf("unexpected error for missing file: %v", err)
	}
	if got.Available || got.Content != "" {
		t.Fatalf("expected unavailable empty payload, got %+v", got)
	}
}

func TestReadLogTailTruncationAndRedaction(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "watchdog.log")

	var b strings.Builder
	for i := 1; i <= 150; i++ {
		fmt.Fprintf(&b, "2026-12-09 18:00:00 line=%03d --token eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9_abcdef123456\n", i)
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ReadLog(context.Background(), "watchdog", 25, map[string]string{"watchdog": p})
	if err != nil {
		t.Fatalf("ReadLog failed: %v", err)
	}
	if !got.Available || !got.Truncated || got.LineCount != 25 {
		t.Fatalf("unexpected metadata: %+v", got)
	}
	if strings.Contains(got.Content, "eyJhbGci") {
		t.Fatalf("expected JWT/token to be redacted, got: %s", got.Content)
	}
	if !strings.Contains(got.Content, "--token [REDACTED]") {
		t.Fatalf("expected --token [REDACTED], got: %s", got.Content)
	}
	if !strings.Contains(got.Content, "line=150") || strings.Contains(got.Content, "line=125") {
		t.Fatalf("expected last 25 lines (126..150), got: %s", got.Content)
	}
}

func TestReadLog256KBSeekCap(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "big.log")

	// Write >300 KiB of data
	line := strings.Repeat("A", 100) + "\n"
	var b strings.Builder
	for i := 0; i < 3200; i++ {
		b.WriteString(line)
	}
	if err := os.WriteFile(p, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := ReadLog(context.Background(), "tailscaled", 1000, map[string]string{"tailscaled": p})
	if err != nil {
		t.Fatalf("ReadLog failed: %v", err)
	}
	if !got.Truncated || len(got.Content) > maxLogReadBytes {
		t.Fatalf("expected truncated <= 256KiB, got truncated=%v len=%d", got.Truncated, len(got.Content))
	}
}

func TestReadLogMagiskAndBundle(t *testing.T) {
	dir := t.TempDir()
	wdPath := filepath.Join(dir, "watchdog.log")
	mgPath := filepath.Join(dir, "magisk.log")
	_ = os.WriteFile(wdPath, []byte("2026-12-09 18:00:00 [STATE] HEALTHY\n"), 0o600)
	_ = os.WriteFile(mgPath, []byte("MagiskBoot: --token secret123\n"), 0o600)

	ov := map[string]string{
		"watchdog":    wdPath,
		"magisk":      mgPath,
		"incidents":   filepath.Join(dir, "missing1.log"),
		"tailscaled":  filepath.Join(dir, "missing2.log"),
		"cloudflared": filepath.Join(dir, "missing3.log"),
		"dashboard":   filepath.Join(dir, "missing4.log"),
	}

	mg, err := ReadLog(context.Background(), "magisk", 50, ov)
	if err != nil || !mg.Available || !strings.Contains(mg.Content, "--token [REDACTED]") {
		t.Fatalf("unexpected magisk payload: %+v err=%v", mg, err)
	}

	bundle, err := ReadLog(context.Background(), "bundle", 100, ov)
	if err != nil || !bundle.Available {
		t.Fatalf("unexpected bundle payload: %+v err=%v", bundle, err)
	}
	if !strings.Contains(bundle.Content, "===== Watchdog") || !strings.Contains(bundle.Content, "===== Magisk") {
		t.Fatalf("expected sectioned bundle output, got: %s", bundle.Content)
	}
	if strings.Contains(bundle.Content, "secret123") {
		t.Fatalf("expected secret redacted in bundle")
	}
}
