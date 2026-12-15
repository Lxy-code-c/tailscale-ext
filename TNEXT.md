# Tailscale Ext

本仓库是 `tailscale/tailscale` v1.106.5 的源码分支，只新增 `cmd/tnext`，**未修改任何上游文件**。

- 扩展源码与说明：[`cmd/tnext/README.md`](cmd/tnext/README.md)
- 上游版本：`v1.106.5`（commit `9427c4b`）
- 差异证明：`git diff v1.106.5..tnext-v1.0.0 --stat` 只显示新增文件

```bash
go build -trimpath -ldflags "-s -w" -o tnext ./cmd/tnext
./tnext -addr 127.0.0.1:3290 -files "D:/共享/只读资料"
```

扩展能力：设备总览、VNC、RDP、WoL、端口探测、只读文件、活动审计、令牌网关。  
上游 `tailscaled` / `tailscale` 原样保留，构建与行为不变。
