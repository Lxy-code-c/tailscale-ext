package main

import (
	"bytes"
	"encoding/json"
	"testing"
)

const fixture = `{
  "Version":"1.88.4","BackendState":"Running","MagicDNSSuffix":"demo.ts.net",
  "User":{"1":{"LoginName":"lyn@example.com","DisplayName":"Lyn"}},
  "Self":{"ID":"self","HostName":"studio","DNSName":"studio.demo.ts.net.","OS":"linux","TailscaleIPs":["100.64.1.1"],"Online":true,"Tags":["tag:admin"],"UserID":1},
  "Peer":{"p1":{"ID":"p1","HostName":"nas","DNSName":"nas.demo.ts.net.","OS":"linux","TailscaleIPs":["100.64.1.2","fd7a:115c:a1e0::2"],"Online":true,"Relay":"hkg","UserID":1,"LastSeen":"2026-12-14T05:00:00Z","KeyExpiry":"2027-01-01T00:00:00Z","RxBytes":12,"TxBytes":3}}
}`

func TestBuildDevices(t *testing.T) {
	var st rawStatus
	if err := json.Unmarshal([]byte(fixture), &st); err != nil {
		t.Fatal(err)
	}
	if err := initStore(t.TempDir() + "/state.json"); err != nil {
		t.Fatal(err)
	}
	ds := buildDevices(&st, currentStore())
	if len(ds) != 2 {
		t.Fatalf("want 2 got %d", len(ds))
	}
	if !ds[0].IsSelf || ds[0].User.Login != "lyn@example.com" {
		t.Fatalf("self wrong: %+v", ds[0])
	}
	if ds[1].Relay != "hkg" || ds[1].IPv4 != "100.64.1.2" || ds[1].IPv6 == "" {
		t.Fatalf("peer wrong: %+v", ds[1])
	}
	if statsOf(ds).Online != 2 {
		t.Fatal("stats")
	}
}

func TestMagicPacket(t *testing.T) {
	pkt, err := magicPacket("AA:BB:CC:DD:EE:FF")
	if err != nil {
		t.Fatal(err)
	}
	if len(pkt) != 102 {
		t.Fatalf("len=%d", len(pkt))
	}
	if !bytes.Equal(pkt[:6], []byte{255, 255, 255, 255, 255, 255}) {
		t.Fatal("header")
	}
	hw := []byte{0xAA, 0xBB, 0xCC, 0xDD, 0xEE, 0xFF}
	for i := 0; i < 16; i++ {
		if !bytes.Equal(pkt[6+i*6:12+i*6], hw) {
			t.Fatalf("copy %d", i)
		}
	}
	if _, err := magicPacket("not-a-mac"); err == nil {
		t.Fatal("bad mac accepted")
	}
}

func TestTailnetIPGuard(t *testing.T) {
	for _, ip := range []string{"100.64.1.1", "100.127.0.1", "10.0.0.1", "172.20.0.1", "192.168.1.1", "fd7a:115c:a1e0::1"} {
		if !isTailnetIP(ip) {
			t.Fatalf("%s should pass", ip)
		}
	}
	for _, ip := range []string{"8.8.8.8", "127.0.0.1", "172.32.0.1", "1.1.1.1", ""} {
		if isTailnetIP(ip) {
			t.Fatalf("%s should fail", ip)
		}
	}
}

func TestPorts(t *testing.T) {
	if _, err := validatePorts([]int{22, 80}); err != nil {
		t.Fatal(err)
	}
	if _, err := validatePorts([]int{9999}); err == nil {
		t.Fatal("bad port")
	}
	if _, err := validatePorts([]int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13}); err == nil {
		t.Fatal("too many")
	}
}

func TestReadRDP(t *testing.T) {
	if len(portMap()) == 0 || len(allowedPortsList()) == 0 {
		t.Fatal("port map")
	}
}
