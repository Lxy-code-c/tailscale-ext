package main

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

var portNames = map[int]string{
	22: "SSH", 23: "Telnet", 53: "DNS", 80: "HTTP", 443: "HTTPS", 445: "SMB",
	3000: "HTTP 开发", 3389: "RDP", 5000: "HTTP 开发", 5900: "VNC",
	8000: "HTTP 开发", 8080: "HTTP 代理", 8443: "HTTPS 备用", 9100: "打印机",
}

var allowedPorts = []int{22, 23, 53, 80, 443, 445, 3000, 3389, 5000, 5900, 8000, 8080, 8443, 9100}

func portMap() map[int]string { return portNames }
func allowedPortsList() []int { return allowedPorts }

func validatePorts(ports []int) ([]int, error) {
	if len(ports) == 0 {
		return nil, errors.New("请至少选择一个端口")
	}
	if len(ports) > 12 {
		return nil, errors.New("一次最多 12 个端口")
	}
	seen := map[int]bool{}
	var out []int
	for _, p := range ports {
		ok := false
		for _, a := range allowedPorts {
			if p == a {
				ok = true
				break
			}
		}
		if !ok {
			return nil, fmt.Errorf("端口 %d 不在允许列表", p)
		}
		if !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out, nil
}

func probePort(ctx context.Context, dial dialFunc, ip string, port int, timeout time.Duration) map[string]any {
	start := time.Now()
	conn, err := dial(ctx, net.JoinHostPort(ip, strconv.Itoa(port)), timeout)
	res := map[string]any{"ip": ip, "port": port, "service": portNames[port], "ms": time.Since(start).Milliseconds(), "open": err == nil}
	if err != nil {
		res["error"] = err.Error()
		return res
	}
	defer conn.Close()
	res["open"] = true
	conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
	buf := make([]byte, 160)
	n, _ := conn.Read(buf)
	if n > 0 {
		res["banner"] = strings.Map(func(r rune) rune {
			if r >= 32 && r < 127 {
				return r
			}
			return ' '
		}, string(buf[:n]))
	}
	if port == 80 || port == 3000 || port == 5000 || port == 8000 || port == 8080 {
		fmt.Fprintf(conn, "HEAD / HTTP/1.0\r\nHost: %s\r\nUser-Agent: TailscaleExt/1.0\r\n\r\n", ip)
		conn.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
		n2, _ := conn.Read(buf)
		if n2 > 0 {
			res["banner"] = strings.Map(func(r rune) rune {
				if r >= 32 && r < 127 {
					return r
				}
				return ' '
			}, string(buf[:n2]))
		}
	}
	return res
}

func probeDevice(ctx context.Context, dial dialFunc, ip string, ports []int) ([]map[string]any, error) {
	if !isTailnetIP(ip) {
		return nil, errors.New("目标不是 Tailscale/私有网段，拒绝探测")
	}
	out := make([]map[string]any, len(ports))
	limit := 4
	if len(ports) < limit {
		limit = len(ports)
	}
	sem := make(chan struct{}, limit)
	var wg sync.WaitGroup
	for i, p := range ports {
		wg.Add(1)
		go func(i, p int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			out[i] = probePort(ctx, dial, ip, p, 1200*time.Millisecond)
		}(i, p)
	}
	wg.Wait()
	return out, nil
}

func magicPacket(mac string) ([]byte, error) {
	clean := strings.NewReplacer(":", "", "-", "", ".", "").Replace(strings.TrimSpace(mac))
	if len(clean) != 12 {
		return nil, errors.New("MAC 必须是 12 位十六进制")
	}
	hw, err := hex.DecodeString(clean)
	if err != nil {
		return nil, errors.New("MAC 含非法字符")
	}
	pkt := make([]byte, 6+16*6)
	for i := 0; i < 6; i++ {
		pkt[i] = 0xff
	}
	for i := 0; i < 16; i++ {
		copy(pkt[6+i*6:], hw)
	}
	return pkt, nil
}

func sendWOL(mac, targetIP string) error {
	pkt, err := magicPacket(mac)
	if err != nil {
		return err
	}
	var firstErr error
	sent := false
	for _, addr := range []string{"255.255.255.255:9", "255.255.255.255:7", net.JoinHostPort(targetIP, "9")} {
		conn, err := net.Dial("udp", addr)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		_, err = conn.Write(pkt)
		conn.Close()
		if err == nil {
			sent = true
		} else if firstErr == nil {
			firstErr = err
		}
	}
	if sent {
		return nil
	}
	return firstErr
}

func waitReachable(ctx context.Context, dial dialFunc, ip string, port int, timeout time.Duration) (bool, int) {
	start := time.Now()
	deadline := start.Add(timeout)
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		conn, err := dial(ctx, net.JoinHostPort(ip, strconv.Itoa(port)), 1200*time.Millisecond)
		if err == nil {
			conn.Close()
			return true, int(time.Since(start).Seconds())
		}
		if time.Now().After(deadline) {
			return false, int(time.Since(start).Seconds())
		}
		select {
		case <-ctx.Done():
			return false, int(time.Since(start).Seconds())
		case <-ticker.C:
		}
	}
}
