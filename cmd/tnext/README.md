# tnext — Tailscale 源码级扩展

这是 Tailscale 官方源码仓库 `v1.106.5` 上**新增的一个命令**，不修改任何既有文件。`git diff` 对上游为空，全部改动只存在于 `cmd/tnext/`。

上游：https://github.com/tailscale/tailscale/tree/v1.106.5  
提交：`9427c4b`

## 增加了什么

在真实 Tailscale 源码树内编译出的 `tnext`：

- `tsnet` 独立节点或本机 `LocalAPI` 两种模式；
- 设备总览、在线状态、直连/DERP、流量；
- 浏览器内嵌 VNC（noVNC + WebSocket 代理）；
- 原生 RDP `.rdp` 文件；
- Wake-on-LAN 魔术包；
- 远程关机 / 重启 / 睡眠（目标机运行 `tnext-agent`）；
- 端口探测、HTTP 服务直达；
- 只读文件浏览（`-files` 白名单、拒符号链接/穿越、20 MB 上限）；
- 活动审计、令牌登录、CSP/HttpOnly/nosniff。

## 构建

在 Tailscale 源码根目录：

```bash
go build -trimpath -ldflags "-s -w" -o tnext ./cmd/tnext
```

也可以同时构建上游原有命令，行为完全不变：

```bash
go build -o tailscaled ./cmd/tailscaled
go build -o tailscale  ./cmd/tailscale
```

## 运行

接管本机已登录的 Tailscale：

```bash
./tnext -addr 127.0.0.1:3290 -files "D:/共享/只读资料"
```

作为独立节点加入 tailnet：

```bash
TS_AUTHKEY=tskey-auth-xxxx \
./tnext -tsnet -hostname tnext -token "$TNEXT_TOKEN" -files "D:/共享"
```

首次启动若没有 auth key，会在页面给出 Tailscale `AuthURL`，登录后状态保存到 `-state` 目录。

## 远程关机 / 重启 / 睡眠

电源动作不能靠 WoL 反向实现，必须由目标机上的代理执行。新增 `cmd/tnext-agent`：

```bash
# 目标机（Windows / Linux / macOS）
TS_AUTHKEY=tskey-auth-xxxx \
./tnext-agent -hostname my-pc-agent -port 8088 -token "$TNEXT_AGENT_TOKEN"

# 网关侧（与 agent 使用同一个 token）
export TNEXT_AGENT_TOKEN="至少16字符"
./tnext -tsnet -hostname tnext -token "$TNEXT_TOKEN" \
  -agent-token "$TNEXT_AGENT_TOKEN" -agent-port 8088
```

之后在设备抽屉点「关机 / 重启 / 睡眠」，会先二次确认，再由网关把固定动作 POST 到
`http://<tailnet-IP>:8088/power`。agent 只接受 `shutdown`、`reboot`、`sleep` 三个动作，
不接受任何自定义命令。

- Windows：`shutdown /s|/r /t 0`；睡眠用 `rundll32 powrprof.dll,SetSuspendState`
- Linux：`systemctl poweroff|reboot|suspend`
- macOS：`osascript` 关机/重启；`pmset sleepnow` 睡眠

验证时加 `-dry-run`，只记录不执行。**关机/重启是不可逆操作，先在测试机验证。**

## 边界

- 不修改上游 `tailscaled`、`tailscale` 或任何既有源码。
- 只读文件：无写入/上传/删除；单文件 20 MB。
- 远程桌面不保存密码、不代登录；目标机必须已开启 VNC/RDP。
- WoL 仅同一广播域；关机/睡眠依赖目标机已安装并运行 `tnext-agent`，且网关与 agent 共享 token。
- 令牌不写日志；未设置 `-token` 时默认只监听回环，适合本机使用。

## 许可证

继承上游 Tailscale BSD 3-Clause；新增代码同样按 BSD 3-Clause 发布。
