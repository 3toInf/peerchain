# Peerchain

[English](README.md) · 简体中文

用一个 Go 程序把内网机器 A 的本地 TCP 服务映射到公网机器 B。A 主动连接 B，双方校验固定的 Ed25519 公钥。两端都无需安装或启用系统 SSH 服务。

```text
外部用户 → B:8080  ─┐                     ┌→ A:127.0.0.1:3000
外部用户 → B:8443  ─┴─ B:7000 ← SSH ── A ─┴→ A:127.0.0.1:443
```

**公网暴露范围**　B 的每个业务端口都监听所有 IPv4 接口。能访问该端口的用户可以直接访问对应服务。请先确认本地服务具备所需的认证和加密，再开放端口。SSH 加密覆盖 A 与 B 之间的链路。需要端到端加密时，在业务服务上配置 TLS。

## 构建

在 Linux 上使用 Go 1.26 工具链。在项目根目录执行以下命令，将生成的 `peerchain` 分发到同架构的两台机器。

```sh
CGO_ENABLED=0 go build -trimpath -o peerchain ./cmd/peerchain
./peerchain --help
```

## 启动

1. 在 B 上执行 `./peerchain keygen --output server`，在 A 上执行 `./peerchain keygen --output client`。命令拒绝覆盖同名文件。
2. 通过可信渠道把 `client.pub` 复制到 B，把 `server.pub` 复制到 A。私钥 `*.key` 仅留在生成它的主机，权限为 `0600`。保护本地公钥文件，避免被替换。
3. 在 B 上允许 A 连接隧道端口 7000，并按实际业务开放外部访问端口。用以下命令启动 B。

```sh
./peerchain server --listen 0.0.0.0:7000 \
  --key server.key --authorized-key client.pub \
  --allow-ports 8080,8443
```

4. 在 A 上确认目标服务可用。把示例中的 `192.0.2.10` 换成 B 的公网 IP 或域名，启动 A。

```sh
./peerchain client --server 192.0.2.10:7000 \
  --key client.key --server-key server.pub \
  --forward 8080:127.0.0.1:3000 \
  --forward 8443:127.0.0.1:443
```

5. 如果 A 的 3000 端口运行 HTTP 服务，可以从外部执行 `curl http://192.0.2.10:8080/` 检查转发。仅需一条映射时，移除第二个 `--forward`，同时将 B 的白名单缩小为 `--allow-ports 8080`。

## 配置文件

在 B 上将 [server.json](examples/server.json) 放到密钥所在目录，在 A 上将 [client.json](examples/client.json) 放到密钥所在目录。将 `192.0.2.10` 替换为 B 的实际地址。示例会映射 8080 和 8443，启动前请移除不需要的映射和授权。

```sh
# B
./peerchain server --config server.json

# A
./peerchain client --config client.json --log-level debug
```

- 每台主机使用一个 JSON 对象，字段名与去掉 `--` 的参数名一致。`allow-ports` 使用整数数组，`forward` 使用字符串数组，`daemon` 使用布尔值，其他字段使用字符串。
- 命令行显式参数优先于配置文件，配置文件优先于默认值。只要提供了 `--forward`，命令行映射就会整体替换文件中的列表。使用 `--daemon=false` 可以覆盖文件中的 `"daemon": true`。
- 文件中的密钥和日志相对路径以配置文件所在目录为准。命令行相对路径以启动目录为准。使用 `--config /dev/stdin` 时，建议在 JSON 中使用绝对路径，避免相对路径被解析到 `/dev` 目录。
- 未知字段、重复字段或不适用于当前角色的字段会导致启动失败。修改配置后需重启对应进程。

## 后台运行

Linux 下的 `server` 和 `client` 都支持 `--daemon`，也可直接配合原有命令行参数使用。以下命令与前台启动方式任选其一。

```sh
# B
./peerchain server --config server.json --daemon

# A
./peerchain client --config client.json --daemon --log-file client.log
```

启动命令会输出后台进程的 PID 和日志路径，例如 `peerchain client ready pid=12345 log=client.log`。

| 启动结果 | 含义 |
| --- | --- |
| `ready` | B 已监听隧道端口，或 A 已注册全部映射。 |
| `retrying` | A 首次连接暂时失败，后台进程会继续重试。等日志出现 `registered` 后再访问业务端口。 |
| 非零退出码 | 启动失败。检查密钥、端口占用和映射授权。启动命令最多等待子进程 35 秒以获取启动结果。 |

启动器只读取一次配置文件，合并命令行参数后，通过专用 Unix 套接字将最终配置传给后台进程。修改配置后需要重启。

日志必须写入普通文件，不能与配置文件、私钥或公钥指向同一文件。检查覆盖软链接和硬链接。程序会拒绝使用命名管道、设备或目录作为日志文件。

后台日志默认追加到启动目录中的 `peerchain-server.log` 或 `peerchain-client.log`。可通过 `--log-file` 指定路径。停止时把 `kill -TERM PID` 中的 PID 换成启动时输出的进程号。后台模式不安装系统服务，进程退出后不会自动重启。

## 运行与排错

- `--listen` 只控制隧道入口。业务端口由 A 使用 `--forward 公网端口:本地IPv4回环地址:本地端口` 逐个申请。只接受 1–65535 的端口和 127.0.0.0/8 的目标。B 只接受一个活动隧道，拒绝 SSH 登录、命令执行和正向转发。
- 同一个 SSH 连接为每个外部 TCP 连接建立独立通道。转发保留字节顺序与半关闭语义，不添加来源信息。目标服务看到 A 的本地地址。共享连接丢包时多个通道可能一起等待。
- 公钥不匹配时核对双方公钥文件。端口被拒绝时检查白名单、端口占用及绑定权限。注册失败会撤销本次已注册的映射，客户端退出。修正配置后重新启动。
- 每次 TCP 拨号、SSH 握手及本地拨号各有 10 秒超时。业务连接无空闲超时。目标服务不可达只影响当前连接。
- 每 15 秒做一次心跳检查，连续 3 个周期未等到回复会断开隧道。网络中断后 A 以 1、2、4、8、16、30 秒间隔重试，之后保持 30 秒。连接成功后重新注册端口，已有业务连接需要外部客户端重建。
- 前台日志默认以 info 级别写到标准错误。加 `--log-level debug` 查看连接事件。按 Ctrl+C 或发送 SIGTERM 关闭监听和活动连接。更换密钥或修改映射后需重启对应进程。

## 验证

```sh
go build ./cmd/peerchain
go test ./...
go test -race ./...
go vet ./...
python3 scripts/bench.py
```

集成测试会在本机临时监听随机 IPv4 端口，使用测试专用密钥。性能脚本需要 Linux 和 Python 3，单独启动两个 Peerchain 进程和一个回显服务，结束时检查退出状态和端口释放。在隔离测试环境运行，避免其他主机访问测试端口。

设置 `PEERCHAIN_LONG_TEST=1 go test -count=1 -run TestWebSocket ./cmd/peerchain` 可额外检查 WebSocket 在空闲 65 秒、跨过四个心跳周期后能否继续双向传输。

### 本机性能基线

Linux amd64、Go 1.26.12、静态构建，使用上述脚本在同一主机的 IPv4 回环接口上测得一次样本。

| 指标 | 测量结果 |
| --- | ---: |
| 64 字节回显，1,000 次往返中位数 | 215.1 µs |
| 同一组往返的 P95 | 1,310.6 µs |
| 64 次 1 MiB 回显，有效载荷仅计一次 | 447.18 MiB/s |
| 100 条并发连接，每条回显 64 KiB | 100/100 数据一致 |
| 并发回显完成且连接仍打开时的常驻内存 | A 25.6 MiB，B 26.1 MiB |

该样本包含 Python 回显和测量开销。内存数据为采样时刻的 RSS，实际跨主机吞吐量和延迟需在部署网络中重新测量。
