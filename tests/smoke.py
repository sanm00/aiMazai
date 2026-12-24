"""Run against the built macOS binary, with no real accounts or network."""

from concurrent.futures import ThreadPoolExecutor
import base64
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
def service(env, *flags, bind=False, command="serve"):
    with terminal(env, command, *flags) as (proc, console):
        if bind:
            assert "飞书账号" in proc.stderr.readline()
            assert "yes" in proc.stderr.readline()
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
        return request(env, "status", key)["status"]

    with service(env, command="demo") as (_, console):
        assert request(env, "auth", "--json", "--via", "demo")["channel"] == "demo"
        assert request(env, "authorize", "--via", "demo")["status"] == "authorized"
        attachment = Path(env["HOME"]) / "test.bin"
        attachment.write_bytes(b"\x00\xff")
        with terminal(env, "ask", "--via", "demo", "--file", str(attachment)) as (proc, _):
            receipt = json.loads(proc.stderr.readline())
            assert receipt["file_sent"]
            console(f"reply {receipt['request_id']} continue")
            reply = json.loads(proc.communicate(timeout=5)[0])
            assert reply["content"] == "continue" and reply["file_sent"]
        for recipient in ("张三", "me"):
            sent = request(env, "send", "--to", recipient, "--stdin", data="审查结果")
            assert sent["demo"] and sent["status"] == "sent" and "request_id" not in sent
        key = ask()
        assert request(env, "status")["pending_requests"] == 1
        assert request(env, "stop", "--session", "trial", code=2)["code"] == "INVALID_ARGUMENT"
        assert request(env, "ask", "--to", "other", "blocked", code=2)["code"] == "ASK_SELF_ONLY"
        snapshot = request(env, "status", key)
        assert snapshot["status"] == "waiting" and snapshot["delivery"] == "confirmed"
        assert snapshot["deadline"] and snapshot["reconnect_until"]
        assert request(env, "status", "--agent", "other", key, code=1)["code"] == "UNKNOWN_REQUEST"
        console(f"reply {key} 继续工作")
        for _ in range(40):
            ready = request(env, "status", key)
            if ready["status"] == "reply_ready":
                break
            time.sleep(.025)
        assert ready["status"] == "reply_ready" and "content" not in ready
        assert ready["reconnect_until"] == snapshot["reconnect_until"]
        display = client(env, "status", "--json=false", key)
        assert "已收到回复" in display and "继续工作" not in display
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

    assert request(env, "status", key, code=1)["code"] == "SERVICE_OFFLINE"
    with service(env):
        assert request(env, "status", key, code=1)["code"] == "UNKNOWN_REQUEST"
        assert request(env, "wait", key, code=1)["code"] == "UNKNOWN_REQUEST"
    print("Demo passed: send, reply, consume, hook, expiry, SIGINT, restart", flush=True)


def conversation(env):
    plain = {k: v for k, v in env.items() if k != "CODEX_THREAD_ID"}
    args = ("--agent", "terminal", "--via", "demo")
    with service(plain, command="demo") as (_, console):
        auth = request(plain, "auth", *args)
        token = auth["grant_id"]
        scope = (*args, "--grant", token)
        assert request(plain, "status", *scope)["ask_authorized"]
        wrong_channel = ("--agent", "terminal", "--via", "feishu", "--grant", token)
        assert request(plain, "ask", *wrong_channel, "blocked", code=1)["code"] == "CHANNEL_UNAVAILABLE"
        first = request(plain, "ask", *scope, "--wait", "0", "review")
        key = first["request_id"]
        assert "grant_id" not in first
        assert request(plain, "ask", *scope, "duplicate", code=1)["code"] == "ASK_IN_PROGRESS"
        assert request(plain, "wait", *args, key, code=1)["code"] == "UNKNOWN_REQUEST"
        assert request(plain, "status", *scope, key)["status"] == "waiting"
        rows = request(plain, "sessions")
        assert len(rows) == 1 and rows[0]["kind"] == "conversation" and rows[0]["waiting"] == 1
        assert token not in json.dumps(rows)
        console(f"reply {key} fix")
        reply = request(plain, "wait", *scope, "--wait", "2s", key)
        assert reply["content"] == "fix" and "grant_id" not in reply
        assert request(plain, "status", *scope)["expires_at"] == auth["expires_at"]
        report = Path(plain["HOME"]) / "report.md"
        report.write_text("result")
        with terminal(plain, "ask", *scope, "--file", str(report)) as (proc, _):
            receipt = json.loads(proc.stderr.readline())
            assert receipt["file_sent"] and receipt["request_id"] != key
            console(f"reply {key} ignore")
            console(f"reply {receipt['request_id']} 结束")
            final = json.loads(proc.communicate(timeout=4)[0])
            assert final["ended"] and final["content"] == "结束"
        assert request(plain, "sessions") == []
        assert request(plain, "ask", *scope, "blocked", code=1)["code"] == "UNKNOWN_GRANT"
        assert request(plain, "ask", *scope, "--to", "Sam", "blocked", code=2)["code"] == "ASK_SELF_ONLY"
        token2 = request(plain, "auth", *args)["grant_id"]
        assert token2 != token
        assert request(plain, "cancel", *args, "--grant", token2)["status"] == "cancelled"
        assert request(plain, "sessions") == []
        limited = request(plain, "auth", *args)["grant_id"]
        short = (*args, "--grant", limited)
        expired = request(plain, "ask", *short, "--timeout", "100ms", "expire")
        assert expired["status"] == "expired"
        assert request(plain, "ask", *short, "old", code=1)["code"] == "UNKNOWN_GRANT"
        log = client(plain, "logs", "-n", "100")
        assert token not in log and token2 not in log
        active = request(plain, "auth", *args)["grant_id"]
    assert request(plain, "ask", *args, "--grant", active, "offline", code=1)["code"] == "SERVICE_OFFLINE"
    with service(plain, command="demo"):
        assert request(plain, "ask", *args, "--grant", active, "old", code=1)["code"] == "UNKNOWN_GRANT"
    print("Conversation passed: multiple turns, owner-only, expiry, end, cancel, restart", flush=True)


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
        for op in ("cancel", "wait", "request_status"):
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
        assert len(request(env, "logs", "-n", "2")) == 2
        filtered = request(env, "logs", "--agent", "cursor", "-n", "3")
        assert len(filtered) == 3 and all("agent=cursor " in line for line in filtered)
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


def files(env, home):
    report = home / "private-报告 v1.pdf"
    report.write_bytes(b"%PDF-1.7\x00\xff\r\n")
    uploaded = home / "upload"
    meta = home / "upload-meta"
    receipts = home / "files-sent"
    args = ("send", "--agent", "codex", "--to", "Sam", "--file", str(report))
    assert request(env, *args, code=1)["code"] == "AMBIGUOUS_RECIPIENT"
    assert not uploaded.exists()
    assert request(env, *args, "--department", "sales")["file_sent"]
    assert uploaded.read_bytes() == report.read_bytes()
    assert json.loads(meta.read_text()) == dict(file_name=report.name, file_type="stream")
    assert receipts.read_text().split()[0] == "ou_sam2"
    assert request(env, "ask", "--to", "Sam", "--file", str(report), code=2)["code"] == "ASK_SELF_ONLY"
    assert request(env, "send", "--to", "me", "--file", str(home), code=2)["code"] == "INVALID_FILE"

    long_text = "# 评审\r\n" + "原文\n" * 24000 + "尾部空格  \n\n"
    sent = request(env, "ask", "--stdin", data=long_text)
    assert sent["file_sent"] and sent["notification_only"] and "request_id" not in sent
    assert json.loads(meta.read_text())["file_name"] == "message.md"
    assert uploaded.read_bytes() == long_text.encode()
    assert request(env, "send", "--to", "me", "--stdin", data=long_text)["file_sent"]
    assert uploaded.read_bytes() == long_text.encode()
    assert len(receipts.read_text().splitlines()) == 3
    (home / "fail-upload").touch()
    assert request(env, "send", "--to", "me", "--file", str(report), code=1)["code"] == "FILE_UPLOAD_FAILED"
    (home / "fail-upload").unlink()
    assert len(receipts.read_text().splitlines()) == 3
    assert "stage=upload reason=cli_exit" in client(env, "logs", "-n", "1")
    for marker, command, expected, fields in (
        ("fail-search", args, "SEARCH_FAILED",
         'stage=search reason=api_error api_code=99991679 api_message="missing scope" trace_id=20260520-0a1b2c3d'),
        ("fail-send", (*args, "--department", "sales"), "SEND_UNCONFIRMED",
         'stage=send_file reason=api_error api_code=230001 api_message="Invalid parameter" trace_id=20261224150147ABCDEF'),
        ("bad-receipt", ("ask", "--agent", "codex", "--file", str(report)), "SEND_UNCONFIRMED",
         "stage=send_file reason=missing_chat_id trace_id=trace-987654"),
    ):
        (home / marker).touch()
        failure = request(env, *command, code=1)
        (home / marker).unlink()
        assert failure["code"] == expected
        assert failure["delivery"] == ("uncertain" if expected == "SEND_UNCONFIRMED" else "failed")
        assert set(failure) == {"status", "code", "channel", "message", "delivery"}, failure
        start, end = request(env, "logs", "--json", "--agent", "codex", "-n", "2")
        assert "state=start ref=" in start and f"state={expected} ref=" in end
        assert start.split(" ref=")[1] == end.split(" ref=")[1].split()[0]
        assert end.endswith(fields), end
    assert len(receipts.read_text().splitlines()) == 5
    for recipient, role in (("Test", "bot"), ("OWNER@example.com", "bot"), ("sam@example.com", "user")):
        sent = request(env, "send", "--to", recipient, "--stdin", data=long_text)
        assert sent["file_sent"] and (home / "upload-role").read_text().strip() == role
        assert uploaded.read_bytes() == long_text.encode()
    log = client(env, "logs", "-n", "200")
    assert all(x not in log for x in (str(report), report.name, "原文", "file_fixture", "ou_sam2",
                                      "user@example.org", "PRIVATE", "private-hint", "cli_secret", "om_secret"))
    print("Files passed: binary upload, ambiguous recipient, long Markdown, one-way ask, failure")


def images(env, home):
    png = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
    photo = home / "private.PNG"
    photo.write_bytes(png)
    images_sent = home / "images-sent"
    files_sent = home / "files-sent"
    prior = files_sent.read_bytes()
    args = ("send", "--to", "sam@example.com", "--file", str(photo))
    for command in (args, ("ask", "--file", str(photo))):
        result = request(env, *command)
        assert result["image_sent"] and result["file_sent"] and result["status"] == "sent"
        assert (home / "upload").read_bytes() == png
    assert images_sent.read_text().splitlines() == ["ou_sam2 user", "ou_owner bot"]
    for marker, code, detail in (
        ("bad-image-key", "FILE_UPLOAD_FAILED", "stage=upload_image reason=invalid_image_key"),
        ("fail-send", "SEND_UNCONFIRMED", "stage=send_image reason=cli_exit"),
    ):
        (home / marker).touch()
        error = request(env, *args, code=1)
        (home / marker).unlink()
        assert error["code"] == code and "image_sent" not in error and "file_sent" not in error
        assert detail in client(env, "logs", "-n", "1")
    assert len(images_sent.read_text().splitlines()) == 3 and files_sent.read_bytes() == prior
    log = client(env, "logs", "-n", "100")
    assert "img_fixture" not in log and photo.name not in log
    photo.write_bytes(b"%PDF-1.7 not an image")
    result = request(env, *args)
    assert result["file_sent"] and "image_sent" not in result and files_sent.read_bytes() != prior
    print("Images passed: inline delivery, user and bot identity, upload and send failures, attachments")


def feishu(env, home):
    cli = home / "lark-cli"
    shutil.copyfile(ROOT / "tests/fixtures/lark-cli.sh", cli)
    cli.chmod(0o700)
    assert shutil.which("lark-cli", path=env["PATH"]) == str(cli)
    assert request(env,"channels","--json") == [dict(channel="feishu",default=True,binding="unbound",status="unbound",capabilities=["send","ask","search","file"],max_file_bytes=30000000)]
    assert request(env,"sessions","--json") == []
    assert "暂无有效授权" in client(env,"sessions","--json=false")
    assert request(env, "doctor", "--via", "feishu")["checks"] == dict(search=True, send=True, send_user=True, ask=True)
    client(env,"doctor","--via","invalid",code=1)
    assert not (home / ".mazai/feishu-binding.json").exists()

    assert request(env, "status")["status"] == "stopped"
    assert request(env, "config")["channels"] == {}
    assert not (home / ".mazai/config.json").exists()
    assert request(env, "init", data="yes\n", code=1)["status"] == "error"
    for args in (("send", "--via", "demo", "--to", "me", "test"),
                 ("send", "--to", "me", "unbound")):
        blocked = subprocess.run([BINARY, *args], env=env, capture_output=True, timeout=5)
        assert blocked.returncode != 0
        assert not (home / "sends").exists()
        assert not (home / ".mazai/feishu-binding.json").exists()

    with service(env, "--live", bind=True) as (proc, console):
        assert request(env,"status")["authorization_ttl"]=="24h0m0s"
        assert request(env,"sessions","--json")==[]
        assert request(env,"revoke","--all")["status"]=="revoked"
        send = ("send", "--to", "Sam", "test")
        assert request(env, "status")["ask_authorized"] is False
        assert request(env, *send, code=1)["code"] == "AMBIGUOUS_RECIPIENT"
        sent = request(env, "send", "--to", "Sam", "--department", "sales", "test")
        assert sent["status"] == "sent"
        with terminal(env, "send", "--json=false", "--to", "Sam", "test") as (sender, select):
            assert "test" in sender.stderr.readline() and "sales" in sender.stderr.readline()
            select("2")
            assert "已发送至" in sender.communicate(timeout=5)[0]
        assert request(env, "status")["ask_authorized"] is False
        assert request(env, "cancel", "--session", "default", code=1)["code"] == "REQUEST_ID_REQUIRED"
        assert request(env, "revoke")["status"] == "revoked"
        assert request(env, "send", "--to", "me", "test")["status"] == "sent"
        assert request(env, "channels", "remove", "feishu", data="yes\n", code=1)["status"] == "error"
        assert request(env, "status")["bound_channels"] == 1
        files(env, home)
        images(env, home)
        assert not (home / "listener").exists()

    assert request(env,"channels","--json")[0]["status"]=="idle"
    table=client(env,"channels","--json=false")
    assert "feishu" in table and "bound" in table and "ou_owner" not in table
    assert request(env,"status")["status"]=="stopped"
    # A fresh service has lost all grants. Completion must never start a dialog
    # or a listener, even when it has to start the service itself.
    try:
        sent = request(env, "ask", "--agent", "codex", "--via", "feishu", "done")
        assert sent == {"status": "sent", "delivery": "confirmed", "notification_only": True, "channel":"feishu"}, sent
        assert not (home / "listener").exists()
        assert request(env, "status")["ask_authorized"] is False
        assert (home / "sends").read_text().count("sent") == 4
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
        assert (home / "sends").read_text().count("sent") == 8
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

    with terminal(env, "init","--via","feishu") as (proc, console):
        assert "替换原绑定" in proc.stderr.readline()
        assert "yes" in proc.stderr.readline()
        console("yes")
        output, _ = proc.communicate(timeout=5)
        assert proc.returncode == 0 and json.loads(output)["status"] == "bound"
    cfg = home / ".mazai/config.json"
    assert cfg.stat().st_mode & 0o777 == 0o600
    saved = json.loads(cfg.read_text())
    assert saved["channels"]["feishu"]["owner"] == "ou_other"
    masked = client(env, "config", "--json")
    assert "ou_other" not in masked and "cli_demo" not in masked
    assert json.loads(masked)["default_channel"] == "feishu"
    assert request(env, "channels", "set-default", "feishu", "--json")["status"] == "default_set"
    assert request(env, "channels", "set-default", "missing", code=1)["code"] == "CHANNEL_UNAVAILABLE"
    saved["authorization_ttl"] = "2h"
    cfg.write_text(json.dumps(saved))
    with service(env, "--live"):
        assert request(env, "status")["authorization_ttl"] == "2h0m0s"
    assert request(env, "channels", "remove", "feishu", data="yes\n", code=1)["status"] == "error"
    with terminal(env, "channels", "remove", "feishu") as (proc, console):
        assert "移除" in proc.stderr.readline()
        console("yes")
        assert json.loads(proc.communicate(timeout=5)[0])["status"] == "removed"
    assert request(env, "channels")[0]["status"] == "unbound"
    with terminal(env, "channels", "add", "feishu") as (proc, console):
        assert "飞书账号" in proc.stderr.readline()
        console("yes")
        assert json.loads(proc.communicate(timeout=5)[0])["status"] == "bound"
    legacy = home / ".mazai/feishu-binding.json"
    legacy.write_text(json.dumps(saved.pop("channels")["feishu"]))
    legacy.chmod(0o600)
    cfg.write_text(json.dumps(saved))
    assert request(env, "channels")[0]["binding"] == "bound" and legacy.exists()
    with terminal(env, "init") as (proc, _):
        assert json.loads(proc.communicate(timeout=5)[0])["status"] == "bound"
    assert not legacy.exists() and legacy.with_suffix(".json.bak").exists()
    migrated = json.loads(cfg.read_text())
    assert migrated["authorization_ttl"] == "2h"
    migrated["channels"]["feishu"]["owner"] = "broken"
    cfg.write_text(json.dumps(migrated))
    assert request(env, "channels")[0]["status"] == "error"
    print("Fake Feishu passed: binding, send, auto-start, identity change, migration, channel management")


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
        conversation(env)
        parallel(env)
        lifecycle(env)
        feishu(env, Path(tmp))
