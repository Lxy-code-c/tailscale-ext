package main

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

var allowedPower = map[string]bool{"shutdown": true, "reboot": true, "sleep": true}

func validAction(a string) bool { return allowedPower[a] }

func powerCommand(action string) (string, []string, error) {
	if !validAction(action) {
		return "", nil, errors.New("只支持 shutdown / reboot / sleep")
	}
	switch runtime.GOOS {
	case "windows":
		switch action {
		case "shutdown":
			return "shutdown.exe", []string{"/s", "/t", "0"}, nil
		case "reboot":
			return "shutdown.exe", []string{"/r", "/t", "0"}, nil
		case "sleep":
			return "rundll32.exe", []string{"powrprof.dll,SetSuspendState", "0,1,0"}, nil
		}
	case "linux":
		switch action {
		case "shutdown":
			return "systemctl", []string{"poweroff"}, nil
		case "reboot":
			return "systemctl", []string{"reboot"}, nil
		case "sleep":
			return "systemctl", []string{"suspend"}, nil
		}
	case "darwin":
		switch action {
		case "shutdown":
			return "osascript", []string{"-e", `tell application "System Events" to shut down`}, nil
		case "reboot":
			return "osascript", []string{"-e", `tell application "System Events" to restart`}, nil
		case "sleep":
			return "pmset", []string{"sleepnow"}, nil
		}
	}
	return "", nil, fmt.Errorf("当前平台 %s 不支持该动作", runtime.GOOS)
}

// runPower 只执行上面白名单里的固定命令，不拼接任何外部输入。
func runPower(ctx context.Context, action string) (string, error) {
	name, args, err := powerCommand(action)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if len(text) > 300 {
		text = text[:300]
	}
	if err != nil {
		if text == "" {
			return "", err
		}
		return text, err
	}
	return text, nil
}
