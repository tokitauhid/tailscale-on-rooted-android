package collector

import (
	"context"
	"net/http"
	"net/url"
	"sync"
	"time"

	"tailscale-dash/internal/config"
)

// ProbeResult captures the outcome of a single HTTP reachability check.
type ProbeResult struct {
	Name       string `json:"name"`
	Endpoint   string `json:"endpoint"`
	Subnet     string `json:"subnet"`
	OK         bool   `json:"ok"`
	StatusCode int    `json:"status_code"`
	StatusText string `json:"status_text"`
	LatencyMs  *int64 `json:"latency_ms"`
	Error      string `json:"error,omitempty"`
	CheckedAt  string `json:"checked_at"`
}

// RunProbes executes concurrent HTTP HEAD (with GET fallback on 405) checks across targets.
func RunProbes(ctx context.Context, targets []config.ProbeTarget, timeout time.Duration) []ProbeResult {
	results := make([]ProbeResult, len(targets))
	if len(targets) == 0 {
		return results
	}
	if timeout <= 0 {
		timeout = 3 * time.Second
	}

	client := &http.Client{
		Timeout: timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func(idx int, t config.ProbeTarget) {
			defer wg.Done()
			results[idx] = probeOne(ctx, client, t)
		}(i, target)
	}
	wg.Wait()
	return results
}

func probeOne(ctx context.Context, client *http.Client, target config.ProbeTarget) ProbeResult {
	res := ProbeResult{
		Name:      target.Name,
		Endpoint:  displayEndpoint(target.URL),
		Subnet:    target.Subnet,
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
	}

	start := time.Now()
	resp, err := doProbeRequest(ctx, client, http.MethodHead, target.URL)
	if err == nil && resp.StatusCode == http.StatusMethodNotAllowed {
		_ = resp.Body.Close()
		start = time.Now()
		resp, err = doProbeRequest(ctx, client, http.MethodGet, target.URL)
	}

	elapsed := time.Since(start).Milliseconds()
	if err != nil {
		res.StatusText = "Error"
		res.Error = err.Error()
		return res
	}
	defer resp.Body.Close()

	res.StatusCode = resp.StatusCode
	res.StatusText = http.StatusText(resp.StatusCode)
	if res.StatusText == "" {
		res.StatusText = "HTTP"
	}
	res.StatusText = formatStatusCodeText(resp.StatusCode, res.StatusText)
	res.OK = resp.StatusCode >= 200 && resp.StatusCode < 400
	lat := elapsed
	res.LatencyMs = &lat
	return res
}

func doProbeRequest(ctx context.Context, client *http.Client, method, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "tailscale-dash-probe/1.0")
	return client.Do(req)
}

func displayEndpoint(rawURL string) string {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return rawURL
	}
	if u.Port() != "" {
		return u.Host
	}
	switch u.Scheme {
	case "https":
		return u.Host + ":443"
	case "http":
		return u.Host + ":80"
	default:
		return u.Host
	}
}

func formatStatusCodeText(code int, text string) string {
	return httpStatusPrefix(code) + " " + text
}

func httpStatusPrefix(code int) string {
	if code <= 0 {
		return "0"
	}
	return string([]byte{
		byte('0' + (code/100)%10),
		byte('0' + (code/10)%10),
		byte('0' + code%10),
	})
}
