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

## 边界

- 不修改上游 `tailscaled`、`tailscale` 或任何既有源码。
- 只读文件：无写入/上传/删除；单文件 20 MB。
- 远程桌面不保存密码、不代登录；目标机必须已开启 VNC/RDP。
- WoL 仅同一广播域。
- 令牌不写日志；未设置 `-token` 时默认只监听回环，适合本机使用。

## 许可证

继承上游 Tailscale BSD 3-Clause；新增代码同样按 BSD 3-Clause 发布。
