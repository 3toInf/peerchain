# Peerchain

English · [简体中文](README.zh-CN.md)

Expose a local TCP service through a public host when the machine running the service has no public IP. Peerchain runs as a single Go binary on each host. It embeds SSH, so neither host needs an SSH daemon or a system login for the tunnel.

[Quick start](#quick-start) · [Multiple ports](#multiple-ports) · [Configuration](#configuration) · [Daemon mode](#daemon-mode) · [CLI reference](#cli-reference) · [Operations](#operations) · [Troubleshooting](#troubleshooting) · [Development](#development)

## How it works

**A** runs the private service and initiates the tunnel. **B** accepts the tunnel and listens for external connections. External users connect with their usual TCP clients.

```text
Tunnel setup     A (client) ──── outbound SSH ────▶ B (server) :7000

Application      External user ◀──▶ B :8080 ◀══ SSH channel ══▶ A 127.0.0.1:3000
```

Each incoming TCP connection gets its own channel on the shared SSH connection. Peerchain copies bytes in both directions, preserves TCP half-closes, and leaves HTTP headers and TLS handshakes intact. The service on A sees a local source address. Peerchain does not forward the original client's IP.

> [!WARNING]
> **Every mapped port on B listens on all IPv4 interfaces (`0.0.0.0`).** Anyone who can reach a mapped port can connect to the service. SSH authenticates A and B and encrypts traffic between them. Use application authentication and end-to-end TLS where needed. A service that trusts all loopback connections may be unsafe to expose.

## Quick start

This example forwards **B:8080** to an existing HTTP service on **A:3000**. Replace `192.0.2.10` with B's reachable IP address or hostname throughout.

| Host | What to check before starting |
| --- | --- |
| A · private | The service listens on `127.0.0.1:3000`. A can reach B on TCP port 7000. No inbound tunnel port is required. |
| B · public | TCP ports 7000 and 8080 are available. Allow port 7000 from A and port 8080 from the intended users in the firewall and any cloud security group. |

### 1. Build the binary

From the repository root on Linux with Go 1.26, run the following commands. The [Go module](go.mod) selects Go 1.26.12.

```sh
CGO_ENABLED=0 go build -trimpath -o peerchain ./cmd/peerchain
./peerchain --help
```

Copy `peerchain` to both hosts. Build separately for each CPU architecture if they differ. Run the remaining commands from the directory containing the binary on each host.

### 2. Generate keys and exchange public keys

On **B**, generate the server identity.

```sh
./peerchain keygen --output server
```

On **A**, generate the client identity.

```sh
./peerchain keygen --output client
```

Exchange only the `.pub` files over a trusted channel. Verify the following files are in place before starting either process.

| Host | Keep private on this host | Copy from the other host |
| --- | --- | --- |
| B | `server.key` | `client.pub` |
| A | `client.key` | `server.pub` |

Peerchain generates Ed25519 keys and refuses to overwrite existing files. Keep private keys at mode `0600` and protect the pinned public keys from modification.

### 3. Start the server on B

```sh
./peerchain server \
  --listen 0.0.0.0:7000 \
  --key server.key \
  --authorized-key client.pub \
  --allow-ports 8080
```

Leave this process running. B opens port 7000 immediately. Port 8080 opens only after A authenticates and registers the mapping.

### 4. Start the client on A

Check the local service first, then connect to B.

```sh
curl -i http://127.0.0.1:3000/

./peerchain client \
  --server 192.0.2.10:7000 \
  --key client.key \
  --server-key server.pub \
  --forward 8080:127.0.0.1:3000
```

Look for `registered` with `port=8080` in both logs. Registration confirms the listener is ready. A connects to the local service when a user connects to B.

### 5. Verify from another machine

```sh
curl -i http://192.0.2.10:8080/
```

You should receive a response from A's service. If it uses virtual hosts, include the expected `Host` header. Peerchain passes through the host supplied by the caller.

## Multiple ports

To add HTTPS on B:8443, update the arguments below and restart B, then A. Keep the other flags from the quick start.

| Host | Replacement arguments |
| --- | --- |
| B | `--allow-ports 8080,8443` |
| A | `--forward 8080:127.0.0.1:3000 --forward 8443:127.0.0.1:443` |

Allow TCP port 8443 through B's firewall for the intended users. The HTTPS service on A presents its own certificate. Connect using a hostname covered by that certificate and pointing to B.

## Configuration

Both `server` and `client` accept `--config FILE`. Copy [server.json](examples/server.json) to B and [client.json](examples/client.json) to A alongside their respective keys. Replace `192.0.2.10` with B’s address and remove any mappings you do not intend to expose. The examples configure ports 8080 and 8443.

```sh
# B
./peerchain server --config server.json

# A
./peerchain client --config client.json --log-level debug
```

- Use one JSON object per host. Field names match the flags without the leading `--`. Use numbers in `"allow-ports": [8080, 8443]`, strings in `"forward": ["8080:127.0.0.1:3000"]`, and a boolean for `"daemon"`. Other values are strings.
- Explicit flags override file settings, which override defaults. Providing any `--forward` flags replaces the whole file list. Use `--daemon=false` to override `"daemon": true`.
- Relative key and log paths in JSON resolve from the file’s directory. Paths on the command line resolve from the working directory. With `--config /dev/stdin`, use absolute paths in JSON to avoid resolving them under `/dev`.
- Unknown, duplicate, or wrong-role fields fail at startup. Restart the affected process to apply changes.

## Daemon mode

On Linux, add `--daemon` to either command with or without a configuration file. Run these commands instead of the foreground examples.

```sh
# B
./peerchain server --config server.json --daemon

# A
./peerchain client --config client.json --daemon --log-file client.log
```

The launcher prints the background PID and log path, then exits. For example, `peerchain client ready pid=12345 log=client.log`.

| Status | Meaning |
| --- | --- |
| `ready` | B bound its tunnel port, or A registered all mappings. |
| `retrying` | A's first connection attempt failed temporarily. It keeps retrying in the background. Check the log for `registered` before using the mapped ports. |
| Nonzero exit | Startup failed. Check the reported error and log for invalid keys, port conflicts, or rejected mappings. The launcher waits up to 35 seconds for the child’s startup response. |

The launcher reads the configuration once and sends the merged settings to the child over a private Unix socket. Changes take effect on restart.

Log files must be regular files, separate from the configuration and both keys. Peerchain checks file identity, including symbolic and hard links, and rejects FIFOs, devices, and directories.

Daemon logs append to `peerchain-server.log` or `peerchain-client.log` in the launch directory unless you set `--log-file`. Stop a daemon with `kill -TERM PID`, replacing `PID` with the printed process ID. Daemon mode does not install a service or restart an exited process.

## CLI reference

Run `./peerchain <command> --help` for command-specific help. Flags are required unless a default is shown.

| Command | Flag | Meaning |
| --- | --- | --- |
| `keygen` | `--output PREFIX` | Create `PREFIX.key` and `PREFIX.pub`. |
| `server` | `--listen HOST:PORT` | Tunnel listener only. Defaults to `0.0.0.0:7000`. |
| `server` | `--authorized-key FILE` | A's public key. |
| `server` | `--allow-ports LIST` | Comma-separated public TCP ports, without spaces or duplicates. |
| `client` | `--server HOST:PORT` | B's tunnel endpoint. |
| `client` | `--server-key FILE` | B's pinned public key. |
| `client` | `--forward PORT:IP:PORT` | Public port on B, IPv4 loopback address on A, target port on A. Repeat for each mapping. |
| `server`, `client` | `--key FILE` | This host's private key. |
| `server`, `client` | `--config FILE` | Optional JSON file. |
| `server`, `client` | `--daemon` | Detach on Linux. Defaults to foreground. |
| `server`, `client` | `--log-file FILE` | Append logs to a file. Foreground logging defaults to stderr. |
| All | `--log-level LEVEL` | `debug`, `info` (default), `warn`, or `error`. |

Ports must be in the range 1–65535. Each public port can appear only once per client. Use a numeric address in `127.0.0.0/8` for the target, such as `127.0.0.1`. Hostnames, LAN addresses, IPv6 targets, and UDP are unsupported.

## Operations

- **Session model.** B accepts one active tunnel. It rejects shell sessions, remote commands, and direct SSH TCP forwarding. Packet loss on the shared TCP connection can delay multiple channels.
- **Timeouts.** The TCP dial, SSH handshake, and local target dial each have a 10-second timeout. Forwarded connections have no idle timeout.
- **Recovery.** Both peers check for a heartbeat every 15 seconds. Three missed intervals close the tunnel. B releases its mapped ports. A retries after 1, 2, 4, 8, 16, then 30 seconds, capped at 30 seconds, and registers its mappings again. External clients must reconnect.
- **Shutdown and changes.** Ctrl+C or SIGTERM closes listeners and active connections. Restart the affected processes after changing keys or mappings.

## Troubleshooting

Add `--log-level debug` on either host for per-connection events.

| Symptom or log message | What to check |
| --- | --- |
| `tunnel disconnected` before registration | Check B's address, tunnel listener, and firewall. A must be able to reach the tunnel port. |
| `peer public key mismatch` or `unable to authenticate` | Verify the public keys against the trusted originals. Check that each host uses its own private key and the other host's public key. |
| `mapping rejected` | Check B's allowlist, port availability, and bind permissions. A rolls back earlier registrations and exits. Correct the cause and restart A. |
| `target unavailable` | Connect to the target directly on A. Check the service address and port. Other connections can continue. |
| `registered` but external connections time out | Check inbound access to the mapped port on B, including cloud firewall rules. Changing `--listen` only affects the tunnel. |
| `already connected` | Check for another running client. After a network interruption, allow the old session to expire. |

## Development

Run the tests in an isolated environment. Integration tests and the benchmark bind temporary ports on all IPv4 interfaces.

```sh
go test ./...
go test -race ./...
go vet ./...
```

The [integration tests](cmd/peerchain/integration_test.go) cover HTTP, TLS, WebSocket frames, concurrent streams, half-closes, authentication, rollback, transport loss, and server restart. To also keep a WebSocket idle across four heartbeat intervals, run the 65-second check.

```sh
PEERCHAIN_LONG_TEST=1 go test -count=1 -run TestWebSocket ./cmd/peerchain
```

### Loopback benchmark

Build the binary in the repository root first. The [benchmark](scripts/bench.py) uses Linux and Python 3 to start two Peerchain processes and an echo service, verify payloads, sample memory, and check port release after shutdown.

```sh
python3 scripts/bench.py
```

One Linux amd64 run using a static Go 1.26.12 build produced the following results.

| Measurement | Result |
| --- | ---: |
| 1,000 round trips with 64-byte payloads, median | 215.1 µs |
| Same sample, p95 | 1,310.6 µs |
| 64 × 1 MiB echoes, payload counted once | 447.18 MiB/s |
| 100 concurrent streams, 64 KiB each | 100/100 matched |
| Resident memory with 100 streams open | A 25.6 MiB, B 26.1 MiB |

These measurements include Python overhead and reflect a single host's loopback network. Measure on your deployment network to estimate real-world throughput and latency.
