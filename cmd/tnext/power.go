package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

var powerActions = map[string]bool{"shutdown": true, "reboot": true, "sleep": true}

func validPowerAction(action string) bool { return powerActions[action] }

// powerTarget 把固定动作 POST 给目标机上的 tnext-agent。网关本身不执行系统命令，
// 也不会把用户输入拼进命令；目标机 agent 只接受 shutdown/reboot/sleep 三个动作。
func powerTarget(ctx context.Context, dial dialFunc, ip string, port int, token, action string) (map[string]any, error) {
	if !validPowerAction(action) {
		return nil, errors.New("只支持 shutdown / reboot / sleep")
	}
	if token == "" {
		return nil, errors.New("未配置 tnext-agent 令牌")
	}
	if !isTailnetIP(ip) {
		return nil, errors.New("目标不是 Tailnet/私有网段，拒绝操作")
	}
	if port <= 0 || port > 65535 {
		return nil, errors.New("agent 端口无效")
	}
	body, _ := json.Marshal(map[string]string{"action": action})
	url := "http://" + net.JoinHostPort(ip, fmt.Sprintf("%d", port)) + "/power"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("authorization", "Bearer "+token)

	tr := &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			return dial(ctx, addr, 6*time.Second)
		},
	}
	client := &http.Client{Transport: tr, Timeout: 12 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("连接目标 tnext-agent 失败：%w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("agent 返回 %d：%s", resp.StatusCode, strings.TrimSpace(string(data)))
	}
	out := map[string]any{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, fmt.Errorf("agent 响应无效：%w", err)
	}
	return out, nil
}
