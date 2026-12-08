package collector

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"sort"
	"strings"
	"time"
)

const DefaultTailscaleSocket = "/data/adb/tailscale/tailscaled.sock"

// RouteInfo describes an advertised Tailscale subnet or exit route.
type RouteInfo struct {
	CIDR   string `json:"cidr"`
	Kind   string `json:"kind"`
	Status string `json:"status"`
}

// PeerInfo summarizes a peer on the tailnet.
type PeerInfo struct {
	HostName       string `json:"host_name"`
	OS             string `json:"os"`
	IPv4           string `json:"ipv4"`
	Online         bool   `json:"online"`
	Active         bool   `json:"active"`
	Path           string `json:"path"`
	Relay          string `json:"relay"`
	CurAddr        string `json:"cur_addr"`
	RxBytes        int64  `json:"rx_bytes"`
	TxBytes        int64  `json:"tx_bytes"`
	LastSeen       string `json:"last_seen"`
	ExitNodeOption bool   `json:"exit_node_option"`
}

// TailscaleStats captures local node, route, and peer state from tailscaled LocalAPI.
type TailscaleStats struct {
	Version         string      `json:"version"`
	TUN             bool        `json:"tun"`
	BackendState    string      `json:"backend_state"`
	TailnetName     string      `json:"tailnet_name"`
	HostName        string      `json:"host_name"`
	IPv4            string      `json:"ipv4"`
	TailscaleIPs    []string    `json:"tailscale_ips"`
	Online          bool        `json:"online"`
	Relay           string      `json:"relay"`
	RxBytes         int64       `json:"rx_bytes"`
	TxBytes         int64       `json:"tx_bytes"`
	ExitNodeOffered bool        `json:"exit_node_offered"`
	SubnetCount     int         `json:"subnet_count"`
	Routes          []RouteInfo `json:"routes"`
	PeersTotal      int         `json:"peers_total"`
	PeersOnline     int         `json:"peers_online"`
	PeersActive     int         `json:"peers_active"`
	Peers           []PeerInfo  `json:"peers"`
}

type localAPIStatus struct {
	Version        string `json:"Version"`
	TUN            bool   `json:"TUN"`
	BackendState   string `json:"BackendState"`
	CurrentTailnet *struct {
		Name           string `json:"Name"`
		MagicDNSSuffix string `json:"MagicDNSSuffix"`
	} `json:"CurrentTailnet"`
	Self *localAPIPeer            `json:"Self"`
	Peer map[string]*localAPIPeer `json:"Peer"`
}

type localAPIPeer struct {
	HostName       string   `json:"HostName"`
	DNSName        string   `json:"DNSName"`
	OS             string   `json:"OS"`
	TailscaleIPs   []string `json:"TailscaleIPs"`
	AllowedIPs     []string `json:"AllowedIPs"`
	PrimaryRoutes  []string `json:"PrimaryRoutes"`
	Online         bool     `json:"Online"`
	Active         bool     `json:"Active"`
	CurAddr        string   `json:"CurAddr"`
	Relay          string   `json:"Relay"`
	RxBytes        int64    `json:"RxBytes"`
	TxBytes        int64    `json:"TxBytes"`
	LastSeen       string   `json:"LastSeen"`
	ExitNodeOption bool     `json:"ExitNodeOption"`
}

// ReadTailscale queries tailscaled LocalAPI over Unix domain socket (read-only).
func ReadTailscale(ctx context.Context, socketPath string, now time.Time) (TailscaleStats, error) {
	if socketPath == "" {
		socketPath = DefaultTailscaleSocket
	}

	transport := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(dialCtx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(dialCtx, "unix", socketPath)
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{
		Transport: transport,
		Timeout:   3 * time.Second,
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://local-tailscaled.sock/localapi/v0/status", nil)
	if err != nil {
		return TailscaleStats{}, err
	}
	req.Host = "local-tailscaled.sock"

	resp, err := client.Do(req)
	if err != nil {
		return TailscaleStats{}, fmt.Errorf("tailscaled localapi request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return TailscaleStats{}, fmt.Errorf("tailscaled localapi status %d", resp.StatusCode)
	}

	var raw localAPIStatus
	if err := json.NewDecoder(resp.Body).Decode(&raw); err != nil {
		return TailscaleStats{}, fmt.Errorf("decode tailscaled status: %w", err)
	}

	return buildTailscaleStats(raw, now), nil
}

func buildTailscaleStats(raw localAPIStatus, now time.Time) TailscaleStats {
	stats := TailscaleStats{
		Version:      raw.Version,
		TUN:          raw.TUN,
		BackendState: raw.BackendState,
		Routes:       []RouteInfo{},
		Peers:        []PeerInfo{},
	}
	if raw.CurrentTailnet != nil {
		stats.TailnetName = raw.CurrentTailnet.Name
	}

	if raw.Self != nil {
		stats.HostName = raw.Self.HostName
		stats.TailscaleIPs = append([]string(nil), raw.Self.TailscaleIPs...)
		stats.IPv4 = pickIPv4(raw.Self.TailscaleIPs)
		stats.Online = raw.Self.Online
		stats.Relay = raw.Self.Relay
		stats.RxBytes = raw.Self.RxBytes
		stats.TxBytes = raw.Self.TxBytes

		primarySet := make(map[string]bool, len(raw.Self.PrimaryRoutes))
		for _, r := range raw.Self.PrimaryRoutes {
			primarySet[r] = true
		}

		var exitV4, exitV6 bool
		for _, cidr := range raw.Self.AllowedIPs {
			if cidr == "0.0.0.0/0" {
				exitV4 = true
				continue
			}
			if cidr == "::/0" {
				exitV6 = true
				continue
			}
			p, err := netip.ParsePrefix(cidr)
			if err != nil {
				continue
			}
			// Ignore node /32 and /128 host prefixes; only list subnet routes.
			if p.IsSingleIP() {
				continue
			}
			stats.SubnetCount++
			status := "Approved"
			kind := "Subnet route"
			if primarySet[cidr] {
				kind = "Primary subnet"
				status = "Primary subnet · Approved"
			} else {
				status = "Subnet · Approved"
			}
			stats.Routes = append(stats.Routes, RouteInfo{
				CIDR:   cidr,
				Kind:   kind,
				Status: status,
			})
		}
		if exitV4 || exitV6 {
			stats.ExitNodeOffered = true
			cidr := "0.0.0.0/0"
			if exitV4 && exitV6 {
				cidr = "0.0.0.0/0, ::/0"
			} else if exitV6 {
				cidr = "::/0"
			}
			stats.Routes = append(stats.Routes, RouteInfo{
				CIDR:   cidr,
				Kind:   "Exit node",
				Status: "Exit node · Offered",
			})
		}
	}

	for _, p := range raw.Peer {
		if p == nil {
			continue
		}
		stats.PeersTotal++
		if p.Online {
			stats.PeersOnline++
		}
		isActive := p.Online && (p.Active || p.CurAddr != "" || p.RxBytes > 0 || p.TxBytes > 0)
		if isActive {
			stats.PeersActive++
		}

		osLabel := p.OS
		if p.ExitNodeOption && osLabel != "" {
			osLabel = osLabel + " · exit"
		}
		stats.Peers = append(stats.Peers, PeerInfo{
			HostName:       p.HostName,
			OS:             osLabel,
			IPv4:           pickIPv4(p.TailscaleIPs),
			Online:         p.Online,
			Active:         isActive,
			Path:           formatPeerPath(p, now),
			Relay:          p.Relay,
			CurAddr:        p.CurAddr,
			RxBytes:        p.RxBytes,
			TxBytes:        p.TxBytes,
			LastSeen:       p.LastSeen,
			ExitNodeOption: p.ExitNodeOption,
		})
	}

	sort.Slice(stats.Peers, func(i, j int) bool {
		a, b := stats.Peers[i], stats.Peers[j]
		if a.Online != b.Online {
			return a.Online
		}
		if a.Active != b.Active {
			return a.Active
		}
		if (a.TxBytes + a.RxBytes) != (b.TxBytes + b.RxBytes) {
			return (a.TxBytes + a.RxBytes) > (b.TxBytes + b.RxBytes)
		}
		return strings.ToLower(a.HostName) < strings.ToLower(b.HostName)
	})

	return stats
}

func pickIPv4(ips []string) string {
	for _, ip := range ips {
		addr, err := netip.ParseAddr(ip)
		if err == nil && addr.Is4() {
			return addr.String()
		}
	}
	if len(ips) > 0 {
		return ips[0]
	}
	return ""
}

func formatPeerPath(p *localAPIPeer, now time.Time) string {
	if !p.Online {
		if p.LastSeen != "" {
			if t, err := time.Parse(time.RFC3339, p.LastSeen); err == nil {
				return "Offline · " + formatAge(now.Sub(t))
			}
		}
		return "Offline"
	}

	prefix := "Idle"
	if p.Active || p.CurAddr != "" {
		prefix = "Active"
	}
	switch {
	case p.CurAddr != "":
		return prefix + " · Direct"
	case p.Relay != "":
		return prefix + " · DERP " + p.Relay
	default:
		return prefix
	}
}

func formatAge(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
