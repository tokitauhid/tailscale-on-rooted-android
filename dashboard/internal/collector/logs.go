package collector

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	maxLogReadBytes = 256 * 1024
	defaultLogLines = 200
	minLogLines     = 10
	maxLogLines     = 1000
	maxLogcatLines  = 500
)

type logSourceSpec struct {
	Label       string
	DefaultPath string
}

var allowedLogSources = map[string]logSourceSpec{
	"watchdog":    {Label: "Watchdog (gateway-watchdog.log)", DefaultPath: "/data/adb/gateway-watchdog/watchdog.log"},
	"incidents":   {Label: "Incidents (incidents.log)", DefaultPath: "/data/adb/gateway-watchdog/incidents.log"},
	"tailscaled":  {Label: "Tailscale (tailscaled.log)", DefaultPath: "/data/adb/tailscale/run/tailscaled.log"},
	"cloudflared": {Label: "Cloudflared (cloudflared.log)", DefaultPath: "/data/adb/cloudflared/cloudflared.log"},
	"dashboard":   {Label: "Dashboard (dash.log)", DefaultPath: "/data/adb/tailscale-dash/dash.log"},
	"magisk":      {Label: "Magisk (/cache/magisk.log)", DefaultPath: "/cache/magisk.log"},
	"logcat":      {Label: "Android logcat -b all (snapshot)", DefaultPath: ""},
	"dmesg":       {Label: "Kernel ring buffer (dmesg)", DefaultPath: ""},
	"bundle":      {Label: "All Phone Logs Bundle", DefaultPath: ""},
}

var (
	tokenFlagRe = regexp.MustCompile(`(--token[=\s]+)([^\s]+)`)
	jwtTokenRe  = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{24,}`)
)

// LogPayload captures a bounded, token-redacted tail of an allowlisted log source.
type LogPayload struct {
	Source    string `json:"source"`
	Label     string `json:"label"`
	Available bool   `json:"available"`
	SizeBytes int64  `json:"size_bytes"`
	UpdatedAt string `json:"updated_at,omitempty"`
	Truncated bool   `json:"truncated"`
	LineCount int    `json:"line_count"`
	Content   string `json:"content"`
}

// ErrUnknownLogSource indicates a log source outside the hardcoded allowlist.
type ErrUnknownLogSource struct {
	Source string
}

func (e ErrUnknownLogSource) Error() string {
	return fmt.Sprintf("unknown log source %q", e.Source)
}

// ClampLogLines clamps requested line count into [10, 1000] (default 200).
func ClampLogLines(lines int) int {
	if lines <= 0 {
		return defaultLogLines
	}
	if lines < minLogLines {
		return minLogLines
	}
	if lines > maxLogLines {
		return maxLogLines
	}
	return lines
}

// ReadLog returns the last N lines of an allowlisted log source with a 256 KiB cap and secret redaction.
func ReadLog(ctx context.Context, source string, lines int, pathOverrides map[string]string) (LogPayload, error) {
	if source == "" {
		source = "watchdog"
	}
	spec, ok := allowedLogSources[source]
	if !ok {
		return LogPayload{}, ErrUnknownLogSource{Source: source}
	}
	lines = ClampLogLines(lines)

	if source == "logcat" {
		return readLogcat(ctx, spec.Label, lines)
	}
	if source == "dmesg" {
		return readDmesg(ctx, spec.Label, lines)
	}
	if source == "bundle" {
		return readBundle(ctx, spec.Label, lines, pathOverrides)
	}

	path := spec.DefaultPath
	if pathOverrides != nil {
		if ov, exists := pathOverrides[source]; exists && ov != "" {
			path = ov
		}
	}

	return readLogFile(source, spec.Label, path, lines)
}

func readLogFile(source, label, path string, lines int) (LogPayload, error) {
	payload := LogPayload{
		Source: source,
		Label:  label,
	}

	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return payload, nil
		}
		return payload, err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return payload, err
	}

	payload.Available = true
	payload.SizeBytes = info.Size()
	payload.UpdatedAt = info.ModTime().UTC().Format(time.RFC3339)

	startOffset := int64(0)
	if info.Size() > maxLogReadBytes {
		startOffset = info.Size() - maxLogReadBytes
		payload.Truncated = true
	}
	if startOffset > 0 {
		if _, err := f.Seek(startOffset, io.SeekStart); err != nil {
			return payload, err
		}
	}

	raw, err := io.ReadAll(io.LimitReader(f, maxLogReadBytes))
	if err != nil {
		return payload, err
	}

	// If we seeked into the middle of a line, drop the partial leading fragment.
	if startOffset > 0 {
		if idx := bytes.IndexByte(raw, '\n'); idx >= 0 {
			raw = raw[idx+1:]
		}
	}

	trimmed, count, lineTruncated := tailLines(string(raw), lines)
	if lineTruncated {
		payload.Truncated = true
	}
	payload.LineCount = count
	payload.Content = redactSecrets(trimmed)
	return payload, nil
}

func readLogcat(ctx context.Context, label string, lines int) (LogPayload, error) {
	if lines > maxLogcatLines {
		lines = maxLogcatLines
	}
	return readCmdOutput(ctx, "logcat", label, lines, "/system/bin/logcat", "-b", "all", "-d", "-t", strconv.Itoa(lines), "-v", "threadtime")
}

func readDmesg(ctx context.Context, label string, lines int) (LogPayload, error) {
	if lines > maxLogcatLines {
		lines = maxLogcatLines
	}
	return readCmdOutput(ctx, "dmesg", label, lines, "/system/bin/dmesg")
}

func readCmdOutput(ctx context.Context, source, label string, lines int, bin string, args ...string) (LogPayload, error) {
	payload := LogPayload{
		Source: source,
		Label:  label,
	}

	cmdCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cmdCtx, bin, args...)
	out, err := cmd.Output()
	if err != nil {
		return payload, nil
	}

	payload.Available = true
	payload.SizeBytes = int64(len(out))
	payload.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if len(out) > maxLogReadBytes {
		out = out[len(out)-maxLogReadBytes:]
		if idx := bytes.IndexByte(out, '\n'); idx >= 0 {
			out = out[idx+1:]
		}
		payload.Truncated = true
	}

	trimmed, count, lineTruncated := tailLines(string(out), lines)
	if lineTruncated {
		payload.Truncated = true
	}
	payload.LineCount = count
	payload.Content = redactSecrets(trimmed)
	return payload, nil
}

func readBundle(ctx context.Context, label string, lines int, pathOverrides map[string]string) (LogPayload, error) {
	perSource := lines
	if perSource > 150 {
		perSource = 150
	}
	order := []string{"watchdog", "incidents", "tailscaled", "cloudflared", "magisk", "dashboard", "logcat", "dmesg"}
	var b strings.Builder
	totalLines := 0
	var totalBytes int64
	anyTruncated := false
	anyAvailable := false

	for _, src := range order {
		p, err := ReadLog(ctx, src, perSource, pathOverrides)
		if err != nil || !p.Available {
			continue
		}
		anyAvailable = true
		totalBytes += p.SizeBytes
		if p.Truncated {
			anyTruncated = true
		}
		totalLines += p.LineCount
		if b.Len() > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "===== %s (%d lines) =====\n%s", p.Label, p.LineCount, p.Content)
	}

	return LogPayload{
		Source:    "bundle",
		Label:     label,
		Available: anyAvailable,
		SizeBytes: totalBytes,
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		Truncated: anyTruncated,
		LineCount: totalLines,
		Content:   redactSecrets(b.String()),
	}, nil
}

func tailLines(s string, max int) (string, int, bool) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.TrimRight(s, "\n")
	if s == "" {
		return "", 0, false
	}
	all := strings.Split(s, "\n")
	truncated := false
	if len(all) > max {
		all = all[len(all)-max:]
		truncated = true
	}
	return strings.Join(all, "\n"), len(all), truncated
}

func redactSecrets(s string) string {
	s = tokenFlagRe.ReplaceAllString(s, `${1}[REDACTED]`)
	s = jwtTokenRe.ReplaceAllString(s, `[REDACTED]`)
	return s
}
