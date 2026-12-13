"""Linux loopback smoke test and performance baseline. Run after go build."""
import asyncio
import contextlib
import os
from pathlib import Path
import socket
import statistics
import subprocess
import tempfile
import time

BIN = Path(__file__).resolve().parents[1] / 'peerchain'
HOST = '127.0.0.1'


def ports():
    with contextlib.ExitStack() as stack:
        sockets = [stack.enter_context(socket.socket()) for _ in range(2)]
        for s in sockets:
            s.bind(('0.0.0.0', 0))
        return [s.getsockname()[1] for s in sockets]


def rss(proc):
    for line in Path(f'/proc/{proc.pid}/status').read_text().splitlines():
        if line.startswith('VmRSS:'):
            return int(line.split()[1]) / 1024
    raise RuntimeError('RSS unavailable')


async def echo(reader, writer):
    try:
        while data := await reader.read(65536):
            writer.write(data)
            await writer.drain()
    finally:
        writer.close()


async def exchange(reader, writer, data):
    writer.write(data)
    await writer.drain()
    if await reader.readexactly(len(data)) != data:
        raise RuntimeError('payload mismatch')


async def measure(port, a, b):
    for _ in range(100):
        if a.poll() is not None or b.poll() is not None:
            raise RuntimeError('peer exited early')
        try:
            reader, writer = await asyncio.open_connection(HOST, port)
            break
        except ConnectionRefusedError:
            await asyncio.sleep(.05)
    else:
        raise RuntimeError('listener unavailable')
    await exchange(reader, writer, b'warmup')
    samples = []
    for _ in range(1000):
        start = time.perf_counter_ns()
        await exchange(reader, writer, b'x' * 64)
        samples.append((time.perf_counter_ns() - start) / 1000)
    print(f'RTT us: median {statistics.median(samples):.1f}, p95 {sorted(samples)[949]:.1f}')
    block = os.urandom(1024 * 1024)
    start = time.perf_counter()
    for _ in range(64):
        await exchange(reader, writer, block)
    print(f'Echo MiB/s: {64 / (time.perf_counter() - start):.2f}')
    writer.close()
    await writer.wait_closed()
    streams = await asyncio.gather(*(asyncio.open_connection(HOST, port) for _ in range(100)))
    await asyncio.gather(*(exchange(r, w, bytes([i]) * 65536)
                           for i, (r, w) in enumerate(streams)))
    print(f'100 streams OK, RSS MiB: A {rss(a):.1f}, B {rss(b):.1f}')
    for _, w in streams:
        w.close()
    await asyncio.gather(*(w.wait_closed() for _, w in streams))


async def main():
    async with await asyncio.start_server(echo, HOST, 0) as listener:
        target = listener.sockets[0].getsockname()[1]
        control, port = ports()
        address = f'{HOST}:{control}'
        with tempfile.TemporaryDirectory() as cwd:
            for name in ['a', 'b']:
                subprocess.run([BIN, 'keygen', '--output', name], cwd=cwd, check=True)
            procs = []
            try:
                procs.append(subprocess.Popen([BIN, 'server', '--listen', address,
                    '--key', 'b.key', '--authorized-key', 'a.pub',
                    '--allow-ports', str(port)], cwd=cwd))
                procs.append(subprocess.Popen([BIN, 'client', '--server', address,
                    '--key', 'a.key', '--server-key', 'b.pub',
                    '--forward', f'{port}:{HOST}:{target}'], cwd=cwd))
                await asyncio.wait_for(measure(port, procs[1], procs[0]), 60)
            finally:
                for proc in reversed(procs):
                    proc.terminate()
                    try:
                        proc.wait(5)
                    except subprocess.TimeoutExpired:
                        proc.kill()
                        proc.wait()
            if any(proc.returncode for proc in procs):
                raise RuntimeError('shutdown failed')
            for p in [control, port]:
                with socket.socket() as sock:
                    sock.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
                    sock.bind(('0.0.0.0', p))


if __name__ == '__main__':
    asyncio.run(main())
