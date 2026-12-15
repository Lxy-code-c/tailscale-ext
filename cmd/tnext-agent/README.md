# tnext-agent

目标机上的固定动作电源代理，配合 `cmd/tnext` 的「关机 / 重启 / 睡眠」。

它本身是一个真实的 Tailscale `tsnet` 节点，只监听 tailnet 内的 HTTP 端口；不开放公网，不执行任意命令。

## 运行

```bash
TS_AUTHKEY=tskey-auth-xxxx \
TNEXT_AGENT_TOKEN="至少16字符" \
./tnext-agent -hostname my-pc-agent -port 8088
```

首次运行会加入 tailnet；后台能看到 `<hostname>-agent` 节点。网关侧配置同一个 token：

```bash
export TNEXT_AGENT_TOKEN="同一个值"
./tnext -tsnet -hostname tnext -token "$TNEXT_TOKEN" \
  -agent-token "$TNEXT_AGENT_TOKEN" -agent-port 8088
```

## 支持的动作

| action | Windows | Linux | macOS |
| --- | --- | --- | --- |
| `shutdown` | `shutdown /s /t 0` | `systemctl poweroff` | `osascript ... shut down` |
| `reboot` | `shutdown /r /t 0` | `systemctl reboot` | `osascript ... restart` |
| `sleep` | `rundll32 powrprof.dll,SetSuspendState` | `systemctl suspend` | `pmset sleepnow` |

命令是固定二进制 + 固定参数，用户输入不进入命令。除这三个词外一律 422。

## 权限

- Linux 的 `systemctl poweroff/reboot/suspend` 通常需要 root；可用 systemd 服务以 root 运行，或配置精确的 sudo 规则。
- Windows 用当前用户执行 `shutdown.exe`，需有相应关机权限。
- macOS 的 `osascript` 可能弹出自动化授权，首次需允许。

## 鉴权

- `Authorization: Bearer <token>`，常量时间比较。
- token 至少 16 字符；不写日志、不写仓库。
- `/health` 无需鉴权，只返回版本、主机名、平台与 dry-run 标志。

## 验证

```bash
./tnext-agent -dry-run -token 0123456789abcdef   # 仍需 tsnet 登录
go test ./cmd/tnext-agent
```

`-dry-run` 只记录收到的动作，不关你的机器。真实关机前请先在测试机确认。
