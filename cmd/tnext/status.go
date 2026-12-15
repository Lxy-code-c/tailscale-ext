package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"
)

type User struct {
	Name  string `json:"name"`
	Login string `json:"login"`
}

type Device struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	DNS         string   `json:"dns"`
	OS          string   `json:"os"`
	Online      bool     `json:"online"`
	IPs         []string `json:"ips"`
	IPv4        string   `json:"ipv4"`
	IPv6        string   `json:"ipv6"`
	User        User     `json:"user"`
	Tags        []string `json:"tags"`
	LastSeen    string   `json:"lastSeen"`
	Relay       string   `json:"relay"`
	Direct      bool     `json:"direct"`
	CurAddr     string   `json:"curAddr"`
	ExitNode    bool     `json:"exitNode"`
	RxBytes     int64    `json:"rxBytes"`
	TxBytes     int64    `json:"txBytes"`
	KeyExpiry   string   `json:"keyExpiry"`
	IsSelf      bool     `json:"isSelf"`
	Favorite    bool     `json:"favorite"`
	Note        string   `json:"note"`
	MAC         string   `json:"mac"`
	Country     string   `json:"country,omitempty"`
	City        string   `json:"city,omitempty"`
	PrimaryIPv4 string   `json:"primaryIpv4,omitempty"`
}

type Overview struct {
	Mode         string         `json:"mode"`
	Error        string         `json:"demoReason,omitempty"`
	Tailnet      string         `json:"tailnet"`
	GeneratedAt  string         `json:"generatedAt"`
	Stats        Stats          `json:"stats"`
	Alerts       []Alert        `json:"alerts"`
	Devices      []Device       `json:"devices"`
	Recent       []Activity     `json:"recent"`
	PortMap      map[int]string `json:"portMap"`
	AllowedPorts []int          `json:"allowedPorts"`
	SelfIP       string         `json:"selfIp"`
	AuthURL      string         `json:"authUrl,omitempty"`
	BackendState string         `json:"backendState"`
	Version      string         `json:"version"`
}

type Stats struct {
	Total   int `json:"total"`
	Online  int `json:"online"`
	Offline int `json:"offline"`
	Relayed int `json:"relayed"`
}

type Alert struct {
	Level  string `json:"level"`
	Device string `json:"device"`
	Text   string `json:"text"`
}

type rawStatus struct {
	Version        string `json:"Version"`
	BackendState   string `json:"BackendState"`
	AuthURL        string `json:"AuthURL"`
	MagicDNSSuffix string `json:"MagicDNSSuffix"`
	CurrentTailnet *struct {
		MagicDNSSuffix string `json:"MagicDNSSuffix"`
	} `json:"CurrentTailnet"`
	Self rawPeer            `json:"Self"`
	Peer map[string]rawPeer `json:"Peer"`
	User map[string]rawUser `json:"User"`
}

type rawUser struct {
	LoginName   string `json:"LoginName"`
	DisplayName string `json:"DisplayName"`
}

type rawPeer struct {
	ID            string   `json:"ID"`
	HostName      string   `json:"HostName"`
	DNSName       string   `json:"DNSName"`
	OS            string   `json:"OS"`
	TailscaleIPs  []string `json:"TailscaleIPs"`
	Online        bool     `json:"Online"`
	Relay         string   `json:"Relay"`
	CurAddr       string   `json:"CurAddr"`
	Tags          []string `json:"Tags"`
	UserID        int64    `json:"UserID"`
	LastSeen      string   `json:"LastSeen"`
	RxBytes       int64    `json:"RxBytes"`
	TxBytes       int64    `json:"TxBytes"`
	ExitNode      bool     `json:"ExitNode"`
	KeyExpiry     string   `json:"KeyExpiry"`
	PrimaryRoutes []string `json:"PrimaryRoutes"`
}

type dialFunc func(context.Context, string, time.Duration) (net.Conn, error)

type Source struct {
	mu           sync.RWMutex
	lc           *local.Client
	ts           *tsnet.Server
	mode         string
	errMsg       string
	tailnet      string
	version      string
	authURL      string
	backendState string
}

func newLocalSource() *Source {
	return &Source{lc: &local.Client{}, mode: "local"}
}

func newTSNetSource(s *tsnet.Server, lc *local.Client) *Source {
	return &Source{lc: lc, ts: s, mode: "tsnet"}
}

// dial 在 tsnet 模式下必须走 tsnet 的用户态网络，否则宿主机没有 tailnet 路由，
// 直接 net.Dial 会连到公网或失败。local 模式则交给宿主机 tailscaled 创建的接口。
func (s *Source) dial(ctx context.Context, address string, timeout time.Duration) (net.Conn, error) {
	s.mu.RLock()
	ts := s.ts
	s.mu.RUnlock()
	if ts == nil {
		return net.DialTimeout("tcp", address, timeout)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return ts.Dial(ctx, "tcp", address)
}

func marshalStatus(st *ipnstate.Status) (*rawStatus, error) {
	b, err := json.Marshal(st)
	if err != nil {
		return nil, err
	}
	var r rawStatus
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

func (s *Source) snapshot(ctx context.Context) (*Overview, error) {
	s.mu.RLock()
	lc, mode, errMsg, version := s.lc, s.mode, s.errMsg, s.version
	s.mu.RUnlock()
	if lc == nil {
		return nil, fmt.Errorf("%s", errMsg)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	st, err := lc.Status(ctx)
	if err != nil {
		return nil, fmt.Errorf("读取 Tailscale 状态失败：%w", err)
	}
	r, err := marshalStatus(st)
	if err != nil {
		return nil, err
	}

	store := currentStore()
	devices := []Device{}
	if r.BackendState == "Running" {
		devices = buildDevices(r, store)
	}
	modeOut := mode
	if r.BackendState != "Running" {
		modeOut = "login"
	}
	tailnet := r.MagicDNSSuffix
	if r.CurrentTailnet != nil && r.CurrentTailnet.MagicDNSSuffix != "" {
		tailnet = r.CurrentTailnet.MagicDNSSuffix
	}
	if tailnet == "" {
		tailnet = "tailnet"
	}
	ov := &Overview{
		Mode: modeOut, Error: errMsg, Tailnet: tailnet, GeneratedAt: time.Now().Format(time.RFC3339),
		Stats: statsOf(devices), Alerts: nonNilAlerts(alertsOf(devices)), Devices: devices,
		Recent: nonNilActivity(store.Activity), PortMap: portMap(), AllowedPorts: allowedPortsList(),
		Version: r.Version, BackendState: r.BackendState, AuthURL: r.AuthURL,
	}
	if ov.Version == "" {
		ov.Version = version
	}
	if r.BackendState == "Running" {
		ov.Mode = mode
	} else {
		ov.Mode = "login"
	}
	if len(devices) > 0 {
		ov.SelfIP = devices[0].IPv4
	}
	if len(ov.Recent) > 10 {
		ov.Recent = ov.Recent[:10]
	}
	s.mu.Lock()
	s.tailnet, s.authURL, s.backendState = ov.Tailnet, ov.AuthURL, ov.BackendState
	s.mu.Unlock()
	return ov, nil
}

func buildDevices(r *rawStatus, store *Store) []Device {
	devices := make([]Device, 0, len(r.Peer)+1)
	mk := func(p rawPeer, isSelf bool) Device {
		ips := p.TailscaleIPs
		if ips == nil {
			ips = []string{}
		}
		tags := p.Tags
		if tags == nil {
			tags = []string{}
		}
		d := Device{ID: p.ID, Name: p.HostName, OS: p.OS, Online: p.Online || isSelf, IsSelf: isSelf,
			IPs: ips, Tags: tags, Relay: p.Relay, CurAddr: p.CurAddr,
			Direct: p.CurAddr != "", ExitNode: p.ExitNode, RxBytes: p.RxBytes, TxBytes: p.TxBytes}
		if d.ID == "" {
			d.ID = p.HostName
		}
		if d.Name == "" {
			d.Name = strings.TrimSuffix(p.DNSName, ".")
		}
		if d.Name == "" {
			d.Name = "(未命名)"
		}
		d.DNS = strings.TrimSuffix(p.DNSName, ".")
		for _, ip := range p.TailscaleIPs {
			if strings.Contains(ip, ".") && d.IPv4 == "" {
				d.IPv4 = ip
			}
			if strings.Contains(ip, ":") && d.IPv6 == "" {
				d.IPv6 = ip
			}
		}
		if u, ok := r.User[fmt.Sprint(p.UserID)]; ok {
			d.User = User{Name: u.DisplayName, Login: u.LoginName}
			if d.User.Name == "" {
				d.User.Name = u.LoginName
			}
		}
		if p.LastSeen != "" && !strings.HasPrefix(p.LastSeen, "0001-") {
			if t, err := time.Parse(time.RFC3339Nano, p.LastSeen); err == nil {
				d.LastSeen = t.Format(time.RFC3339)
			}
		}
		if p.KeyExpiry != "" && !strings.HasPrefix(p.KeyExpiry, "0001-") {
			if t, err := time.Parse(time.RFC3339Nano, p.KeyExpiry); err == nil {
				d.KeyExpiry = t.Format(time.RFC3339)
			}
		}
		d.Favorite = store.Favorites[d.ID]
		d.Note = store.Notes[d.ID]
		d.MAC = store.MACs[d.ID]
		d.PrimaryIPv4 = firstIPv4(p.PrimaryRoutes)
		return d
	}
	devices = append(devices, mk(r.Self, true))
	keys := make([]string, 0, len(r.Peer))
	for k := range r.Peer {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		devices = append(devices, mk(r.Peer[k], false))
	}
	sort.SliceStable(devices, func(i, j int) bool {
		if devices[i].IsSelf != devices[j].IsSelf {
			return devices[i].IsSelf
		}
		if devices[i].Online != devices[j].Online {
			return devices[i].Online
		}
		return strings.ToLower(devices[i].Name) < strings.ToLower(devices[j].Name)
	})
	return devices
}

func firstIPv4(prefixes []string) string {
	for _, p := range prefixes {
		if strings.Contains(p, "/") {
			ip := strings.Split(p, "/")[0]
			if strings.Count(ip, ".") == 3 {
				return ip
			}
		}
	}
	return ""
}

func nonNilAlerts(a []Alert) []Alert {
	if a == nil {
		return []Alert{}
	}
	return a
}

func nonNilActivity(a []Activity) []Activity {
	if a == nil {
		return []Activity{}
	}
	return a
}

func statsOf(ds []Device) Stats {
	s := Stats{Total: len(ds)}
	for _, d := range ds {
		if d.Online {
			s.Online++
		} else {
			s.Offline++
		}
		if d.Online && !d.IsSelf && d.Relay != "" {
			s.Relayed++
		}
	}
	return s
}

func alertsOf(ds []Device) []Alert {
	var out []Alert
	for _, d := range ds {
		if !d.Online && !d.IsSelf {
			out = append(out, Alert{"info", d.Name, "设备离线，可能是关机或 Tailscale 未启动"})
		}
		if d.Online && d.Relay != "" && !d.IsSelf {
			out = append(out, Alert{"low", d.Name, "走 DERP 中继 " + d.Relay + "，延迟可能偏高"})
		}
		if d.Online && len(d.Tags) == 0 && !d.IsSelf {
			out = append(out, Alert{"low", d.Name, "没有 tag，建议打标签便于 ACL 管理"})
		}
	}
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

func isTailnetIP(ip string) bool {
	if net.ParseIP(ip) == nil {
		return false
	}
	if strings.Contains(ip, ":") {
		low := strings.ToLower(ip)
		return strings.HasPrefix(low, "fd7a:115c:a1e0:") || strings.HasPrefix(low, "fe80:")
	}
	parts := strings.Split(ip, ".")
	if len(parts) != 4 {
		return false
	}
	if parts[0] == "100" {
		var b int
		fmt.Sscan(parts[1], &b)
		return b >= 64 && b <= 127
	}
	if parts[0] == "10" {
		return true
	}
	if parts[0] == "172" {
		var b int
		fmt.Sscan(parts[1], &b)
		return b >= 16 && b <= 31
	}
	if parts[0] == "192" && parts[1] == "168" {
		return true
	}
	return false
}
