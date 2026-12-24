"""Run against the built macOS binary, with no real accounts or network."""

from concurrent.futures import ThreadPoolExecutor
import json
import socket
import os
from pathlib import Path
import pty
import shutil
import signal
import subprocess
import tempfile
import time
from contextlib import contextmanager

ROOT = Path(__file__).resolve().parents[1]
BINARY = str(ROOT / "mazai")


def client(env, *args, data=None, code=0):
    result = subprocess.run(
        [BINARY, *args], text=True, input=data, capture_output=True, env=env, timeout=6
    )
    assert result.returncode == code, (args, result.stdout, result.stderr)
    return result.stdout


def request(env, *args, **kwargs):
    return json.loads(client(env, *args, **kwargs))


@contextmanager
def terminal(env, *args):
    master, slave = pty.openpty()
    try:
        proc = subprocess.Popen(
            [BINARY, *args], env=env, stdin=slave, stdout=subprocess.PIPE,
            stderr=subprocess.PIPE, text=True
        )
        try:
            yield proc, lambda text: os.write(master, (text + "\n").encode())
        finally:
            if proc.poll() is None:
                proc.terminate()
                proc.wait(timeout=4)
    finally:
        os.close(master)
        os.close(slave)


@contextmanager
def service(env, *flags, bind=False):
    with terminal(env, "serve", *flags) as (proc, console):
        if bind:
            assert "飞书账号" in proc.stdout.readline()
            assert "yes" in proc.stdout.readline()
            console("yes")
        assert "就绪" in proc.stdout.readline()
        yield proc, console
        if proc.poll() is None:
            console("quit")
            assert proc.wait(timeout=4) == 0


def demo(env):
    def ask():
        return request(env, "ask", "--via", "demo", "--wait", "0", "ok?")["request_id"]

    def status(key):
        return request(env, "wait", "--wait", "0", key)["status"]

    with service(env) as (_, console):
        assert request(env, "authorize", "--via", "demo")["status"] == "authorized"
        for recipient in ("张三", "me"):
            sent = request(env, "send", "--to", recipient, "--stdin", data="审查结果")
            assert sent["demo"] and sent["status"] == "sent" and "request_id" not in sent
        key = ask()
        console(f"reply {key} 继续工作")
        assert request(env, "wait", "--wait", "2s", key)["content"] == "继续工作"
        assert status(key) == "consumed"

        # Exercise real session routing without the CODEX_THREAD_ID override.
        hook_env = {k: v for k, v in env.items() if k != "CODEX_THREAD_ID"}
        for event in ("UserPromptSubmit", "Interrupt"):
            key = ask()
            hook = {"hook_event_name": event, "session_id": "other"}
            client(hook_env, "cancel", "--hook", data=json.dumps(hook))
            assert status(key) == "waiting"
            hook["session_id"] = "trial"
            client(hook_env, "cancel", "--hook", data=json.dumps(hook))
            assert status(key) == "cancelled"
            console(f"reply {key} ignore")
            assert status(key) == "cancelled"

        expired = request(env, "ask", "--wait", "300ms", "--timeout", "50ms", "expire")
        assert expired["status"] == "expired"
        for sig in (signal.SIGINT, signal.SIGTERM):
            with terminal(env, "ask", "interrupt") as (proc, _):
                key = json.loads(proc.stderr.readline())["request_id"]
                proc.send_signal(sig)
                assert json.loads(proc.communicate(timeout=4)[0])["status"] == "cancelled"
                assert status(key) == "cancelled"
        key = ask()

    with service(env):
        assert request(env, "wait", key, code=1)["code"] == "UNKNOWN_REQUEST"
    print("Demo passed: send, reply, consume, hook, expiry, SIGINT, restart", flush=True)


def parallel(env):
    plain = {k: v for k, v in env.items() if k != "CODEX_THREAD_ID"}
    plain["MAZAI_SESSION"] = "shared-legacy"
    root = Path(env["HOME"]) / ".mazai"
    log = root / "logs/mazai.log"
    with service(plain) as (_, console):
        assert client(plain, "session").strip() == "default"
        assert request(plain, "status")["agent"] == "unknown"
        assert request(env, "status")["agent"] == "codex"
        assert (root / "resume.key").stat().st_mode & 0o777 == 0o600

        def ask(i):
            return request(plain, "ask", "--agent", "cursor", "--wait", "0",
                           f"private-question-{i}")["request_id"]
        with ThreadPoolExecutor(max_workers=4) as pool:
            ids = list(pool.map(ask, range(4)))
        assert len(set(ids)) == 4
        def direct(**fields):
            with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as connection:
                connection.settimeout(3)
                connection.connect(str(root / "bridge.sock"))
                body = json.dumps(dict(Agent="cursor", Session="default", **fields)).encode()
                connection.sendall(b"POST / HTTP/1.0\r\nContent-Length: %d\r\n\r\n" % len(body) + body)
                raw = connection.makefile("rb").read()
                return json.loads(raw.split(b"\r\n\r\n", 1)[1])

        # Direct socket requests must obey the same recipient policy as the CLI.
        for override in (dict(To="Sam"), dict(Department="sales")):
            assert direct(Op="ask", Text="private-question", **override)["code"] == "ASK_SELF_ONLY"
        for op in ("cancel", "wait"):
            assert direct(Op=op, ID=ids[0])["code"] == "RESUME_DENIED"
        assert request(plain, "cancel", "--agent", "cursor", code=1)["code"] == "REQUEST_ID_REQUIRED"
        assert request(plain, "cancel", "--agent", "opencode", ids[0], code=1)["code"] == "UNKNOWN_REQUEST"
        assert request(plain, "wait", "--agent", "opencode", ids[0], code=1)["code"] == "UNKNOWN_REQUEST"
        assert request(plain, "cancel", "--agent", "cursor", ids[1])["status"] == "cancelled"
        for i in reversed(range(4)):
            console(f"reply {ids[i]} private-reply-{i}")
        for i, key in enumerate(ids):
            result = request(plain, "wait", "--agent", "cursor", "--wait", "2s", key)
            if i == 1:
                assert result["status"] == "cancelled" and "content" not in result
            else:
                assert result["content"] == f"private-reply-{i}"
        assert request(env, "send", "--to", "private-person", "private-body")["status"] == "sent"
        assert log.stat().st_mode & 0o777 == 0o600
        output = client(env, "logs", "-n", "100")
        assert "agent=cursor event=ask state=waiting" in output
        assert "agent=codex event=send state=sent" in output
        assert "agent=cursor event=request state=consumed" in output
        assert "private-" not in output and not any(i in output for i in ids)
        assert len(client(env, "logs", "-n", "2").splitlines()) == 2
    assert not (root / "resume.key").exists()
    assert "state=stopped" in client(env, "logs", "-n", "1")
    assert request(env, "status")["status"] == "stopped"
    print("Parallel passed: anonymous ask, scoped cancel, reversed replies, private logs", flush=True)


def lifecycle(env):
    # No hooks. Exercise real process death, a handoff between clients and
    # a continuously attached waiter over the same reconnect interval.
    with service(env) as (_, console):
        grace = request(env, "status")["reconnect_seconds"]
        assert grace == 30
        with terminal(env, "ask", "abandon") as (proc, _):
            abandoned = json.loads(proc.stderr.readline())["request_id"]
            time.sleep(.25)
            proc.kill()
            proc.wait(timeout=4)
        assert request(env, "wait", "--wait", "0", abandoned)["status"] == "waiting"
        console(f"reply {abandoned} discard")

        owner = dict(env, CODEX_THREAD_ID="resume")
        segment = request(owner, "ask", "--wait", "50ms", "resume")
        assert segment["status"] == "waiting"
        key = segment["request_id"]
        with terminal(owner, "wait", key) as (proc, _):
            time.sleep(.25)
            proc.kill()
            proc.wait(timeout=4)
        with terminal(owner, "wait", key) as (proc, _):
            time.sleep(grace + 1)
            assert proc.poll() is None
            console(f"reply {key} keep")
            assert json.loads(proc.communicate(timeout=4)[0])["content"] == "keep"
        result = request(env, "wait", "--wait", "0", abandoned)
        assert result["status"] == "cancelled" and "content" not in result, result
        console(f"reply {abandoned} late")
        assert request(env, "wait", abandoned)["status"] == "cancelled"
    print("Lifecycle passed: SIGKILL, reconnect, buffered reply cleanup, late reply", flush=True)


def feishu(env, home):
    cli = home / "lark-cli"
    shutil.copyfile(ROOT / "tests/fixtures/lark-cli.sh", cli)
    cli.chmod(0o700)
    assert shutil.which("lark-cli", path=env["PATH"]) == str(cli)
    assert client(env, "doctor").count("预检通过") == 3
    assert not (home / ".mazai/feishu-binding.json").exists()

    assert request(env, "status")["status"] == "stopped"
    for args in (("send", "--via", "demo", "--to", "me", "test"),
                 ("send", "--to", "me", "unbound")):
        blocked = subprocess.run([BINARY, *args], env=env, capture_output=True, timeout=5)
        assert blocked.returncode != 0
        assert not (home / "sends").exists()
        assert not (home / ".mazai/feishu-binding.json").exists()

    with service(env, "--live", bind=True) as (proc, console):
        send = ("send", "--to", "Sam", "test")
        assert request(env, "status")["ask_authorized"] is False
        assert request(env, *send, code=1)["code"] == "AMBIGUOUS_RECIPIENT"
        sent = request(env, "send", "--to", "Sam", "--department", "sales", "test")
        assert sent["status"] == "sent"
        assert request(env, "status")["ask_authorized"] is False
        assert request(env, "cancel", "--session", "default", code=1)["code"] == "REQUEST_ID_REQUIRED"
        assert request(env, "revoke")["status"] == "revoked"
        assert request(env, "send", "--session", "default", "--to", "me", "test")["status"] == "sent"
        assert not (home / "listener").exists()

    # A fresh service has lost all grants. Completion must never start a dialog
    # or a listener, even when it has to start the service itself.
    try:
        sent = request(env, "ask", "--agent", "codex", "--via", "feishu", "done")
        assert sent == {"status": "sent", "notification_only": True}, sent
        assert not (home / "listener").exists()
        assert request(env, "status")["ask_authorized"] is False
        assert (home / "sends").read_text().count("sent") == 3
        assert "agent=codex event=ask state=notification_only" in client(env, "logs")
    finally:
        assert request(env, "stop")["status"] == "stopped"
    for _ in range(100):
        if not (home / ".mazai/bridge.sock").exists():
            break
        time.sleep(.02)

    # Cold starts race on a single socket. Check exactly one send per invocation.
    try:
        plain = {k: v for k, v in env.items() if k != "CODEX_THREAD_ID"}
        with ThreadPoolExecutor(max_workers=4) as pool:
            results = list(pool.map(lambda _: request(plain, "send", "--to", "me", "hi"), range(4)))
        assert all(r["status"] == "sent" for r in results)
        assert request(env, "status")["status"] == "running"
        assert not (home / "listener").exists()
        assert (home / "sends").read_text().count("sent") == 7
    finally:
        assert request(env, "stop")["status"] == "stopped"
    for _ in range(100):
        if not (home / ".mazai/bridge.sock").exists():
            break
        time.sleep(.02)
    assert request(env, "status")["status"] == "stopped"
    assert request(env, "stop")["status"] == "stopped"

    with service(env, "--live") as (proc, console):
        (home / "switched").touch()
        client(env, "send", "--to", "me", "blocked", code=1)
        assert proc.wait(timeout=4) != 0

    with terminal(env, "init") as (proc, console):
        assert "替换原绑定" in proc.stdout.readline()
        assert "yes" in proc.stdout.readline()
        console("yes")
        output, _ = proc.communicate(timeout=5)
        assert proc.returncode == 0 and "已绑定" in output
    with service(env, "--live"):
        assert not (home / ".mazai/config.json").exists()
    print("Fake Feishu passed: binding, send, concurrent auto-start, stop, identity change")


def timeout(*_):
    raise TimeoutError("Timed out waiting for the test process")


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("Assertions must be enabled for smoke tests")
    signal.signal(signal.SIGALRM, timeout)
    signal.alarm(95)
    with tempfile.TemporaryDirectory(dir="/private/tmp") as tmp:
        env = {"HOME": tmp, "PATH": f"{tmp}:/usr/bin:/bin", "CODEX_THREAD_ID": "trial"}
        assert client(env, "--version").startswith("mazai ")
        assert not (Path(tmp) / ".mazai").exists()
        demo(env)
        parallel(env)
        lifecycle(env)
        feishu(env, Path(tmp))
