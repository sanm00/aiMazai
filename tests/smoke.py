"""Run against the built macOS binary, with no real accounts or network."""

import json
import os
from pathlib import Path
import pty
import shutil
import signal
import subprocess
import tempfile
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
        assert request(env, "send", "--to", "张三", "--stdin", data="审查结果")["demo"]
        key = ask()
        console(f"reply {key} 继续工作")
        assert request(env, "wait", "--wait", "2s", key)["content"] == "继续工作"
        assert status(key) == "consumed"

        key = ask()
        hook = {"hook_event_name": "UserPromptSubmit", "session_id": "trial"}
        client(env, "cancel", "--hook", data=json.dumps(hook))
        assert status(key) == "cancelled"
        console(f"reply {key} ignore")
        assert status(key) == "cancelled"

        expired = request(env, "ask", "--wait", "300ms", "--timeout", "50ms", "expire")
        assert expired["status"] == "expired"
        with terminal(env, "ask", "--wait", "10s", "interrupt") as (proc, _):
            key = json.loads(proc.stderr.readline())["request_id"]
            proc.send_signal(signal.SIGINT)
            assert json.loads(proc.communicate(timeout=4)[0])["status"] == "cancelled"
            assert status(key) == "cancelled"
        key = ask()

    with service(env):
        assert request(env, "wait", key, code=1)["code"] == "UNKNOWN_REQUEST"
    print("Demo passed: send, reply, consume, hook, expiry, SIGINT, restart", flush=True)


def feishu(env, home):
    cli = home / "lark-cli"
    shutil.copyfile(ROOT / "tests/fixtures/lark-cli.sh", cli)
    cli.chmod(0o700)
    assert shutil.which("lark-cli", path=env["PATH"]) == str(cli)
    assert client(env, "doctor").count("预检通过") == 3
    assert not (home / ".mazai/feishu-binding.json").exists()

    with service(env, "--live", bind=True) as (proc, console):
        send = ("send", "--to", "Sam", "test")
        assert request(env, *send, code=1)["code"] == "SESSION_NOT_ALLOWED"
        console("allow trial")
        assert "allow trial" in proc.stdout.readline()
        assert request(env, *send, code=1)["code"] == "AMBIGUOUS_RECIPIENT"
        sent = request(env, "send", "--to", "Sam", "--department", "sales", "test")
        assert sent["status"] == "sent"
        assert request(env, "ask", "--wait", "2s", "ok?")["content"] == "received"
        console("revoke trial")
        assert "revoke trial" in proc.stdout.readline()
        assert request(env, "ask", "--wait", "0", "blocked", code=1)["code"] == "SESSION_NOT_ALLOWED"

    with service(env, "--live") as (proc, console):
        console("allow trial")
        assert "allow trial" in proc.stdout.readline()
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
    print("Fake Feishu passed: doctor, binding, authorization, ambiguity, early reply, identity change")


def timeout(*_):
    raise TimeoutError("Timed out waiting for the test process")


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("Assertions must be enabled for smoke tests")
    signal.signal(signal.SIGALRM, timeout)
    signal.alarm(45)
    with tempfile.TemporaryDirectory(dir="/private/tmp") as tmp:
        env = {"HOME": tmp, "PATH": f"{tmp}:/usr/bin:/bin", "MAZAI_SESSION": "trial"}
        assert client(env, "--version").startswith("mazai ")
        assert not (Path(tmp) / ".mazai").exists()
        demo(env)
        feishu(env, Path(tmp))
