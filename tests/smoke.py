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
    codex, dsh = request(env, "agents")
    assert codex["agent"] == "codex"
    assert dsh["agent"] == "deepseek" and dsh["bridge_ready"] is False
    for old in ("ask", "wait", "auth", "cancel", "revoke"):
        assert request(env, old, code=2)["code"] == "INVALID_ARGUMENT"
    assert request(env, "connect", "--agent", "other", code=1)["code"] == "AGENT_UNSUPPORTED"
    with service(env, command="demo"):
        assert request(env, "send", "--to", "me", "--one-way", "hi")["status"] == "sent"
        assert request(env, "connect", code=1)["code"] == "AGENT_UNSUPPORTED"
        assert request(env, "sessions") == []


def markdown(env, home):
    args = ("send", "--to", "me", "--one-way", "--stdin")
    text = "**完成**\r\n\r\n- [x] 测试  \n- `a < b && b > c`\n"
    post = {"zh_cn": {"content": [[{"tag": "md", "text": text}]]}}
    sent = request(env, *args, data=text)
    assert sent["delivery"] == "confirmed" and not sent.get("file_sent")
    assert json.loads((home / "post-body").read_bytes()) == post
    assert request(env, "send", "--group", "Team", "--stdin", data=text)["status"] == "sent"
    assert json.loads((home / "group-post").read_bytes()) == post
    boundary = "**ok**" + "a" * (16384 - 6)
    assert request(env, *args, data=boundary)["delivery"] == "confirmed"
    assert json.loads((home / "post-body").read_bytes())["zh_cn"]["content"][0][0]["text"] == boundary
    # A missing chat ID cannot confirm a post or justify a plain-text resend.
    count = (home / "sends").read_bytes()
    (home / "bad-receipt").touch()
    failure = request(env, *args, data=text, code=1)
    (home / "bad-receipt").unlink()
    assert failure["code"] == "SEND_UNCONFIRMED" and failure["delivery"] == "uncertain"
    assert (home / "posts").read_text().splitlines() == ["ou_owner bot"] * 3
    assert (home / "sends").read_bytes() == count
    print("Markdown passed: exact post, group, 16 KiB boundary, uncertain receipt")


def mentions(env, home):
    args = ("send", "--group", "Team", "--at", "张三")
    sends = home / "group-sends"
    lookups = home / "member-lookups"
    before = sends.read_text()
    assert not lookups.exists()
    text = "**评审完成**\r\n\n- 请确认 @备注\n"
    result = request(env, *args, "--at", "Li Si", "--at", "ou_zhang", "--stdin", data=text)
    assert result["delivery"] == "confirmed"
    assert json.loads((home / "group-post").read_bytes()) == {"zh_cn": {"content": [
        [{"tag": "at", "user_id": "ou_zhang"}, {"tag": "text", "text": " "},
         {"tag": "at", "user_id": "ou_lisi"}],
        [{"tag": "md", "text": text}],
    ]}}
    assert lookups.read_text() == "queried\n"
    assert request(env, "send", "--group", "oc_team", "--at", "ou_sam2", "hello")["status"] == "sent"
    assert json.loads((home / "group-post").read_bytes()) == {"zh_cn": {"content": [
        [{"tag": "at", "user_id": "ou_sam2"}], [{"tag": "text", "text": "hello"}],
    ]}}
    for target, code in (("Sam", "AMBIGUOUS_MEMBER"), ("Li", "MEMBER_NOT_FOUND"),
                         ("ou_absent", "MEMBER_NOT_FOUND")):
        failed = request(env, *args, "--at", target, "do not send", code=1)
        assert failed["code"] == code and failed["delivery"] == "failed"
    assert request(env, *args, '<at user_id="all"></at>', code=1)["code"] == "INLINE_MENTION"
    (home / "fail-members").touch()
    assert request(env, *args, "do not send", code=1)["code"] == "MEMBER_LOOKUP_FAILED"
    (home / "fail-members").unlink()
    assert sends.read_text() == before + "post\npost\n"
    print("Group mentions passed: native post, plain text, Markdown, deduplication, no partial sends")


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
    assert request(env, "send", "--to", "me", "--one-way", "--file", str(home), code=2)["code"] == "INVALID_FILE"

    long_text = "# 评审\r\n" + "原文\n" * 24000 + "尾部空格  \n\n"
    sent = request(env, "send", "--to", "me", "--one-way", "--stdin", data=long_text)
    assert sent["file_sent"] and "request_id" not in sent
    assert json.loads(meta.read_text())["file_name"] == "message.md"
    assert uploaded.read_bytes() == long_text.encode()
    assert request(env, "send", "--to", "me", "--one-way", "--stdin", data=long_text)["file_sent"]
    assert uploaded.read_bytes() == long_text.encode()
    assert len(receipts.read_text().splitlines()) == 3
    (home / "fail-upload").touch()
    assert request(env, "send", "--to", "me", "--one-way", "--file", str(report), code=1)["code"] == "FILE_UPLOAD_FAILED"
    (home / "fail-upload").unlink()
    assert len(receipts.read_text().splitlines()) == 3
    assert "stage=upload reason=cli_exit" in client(env, "logs", "-n", "1")
    for marker, command, expected, fields in (
        ("fail-search", args, "SEARCH_FAILED",
         'stage=search reason=api_error api_code=99991679 api_message="missing scope" trace_id=20260520-0a1b2c3d'),
        ("fail-send", (*args, "--department", "sales"), "SEND_UNCONFIRMED",
         'stage=send_file reason=api_error api_code=230001 api_message="Invalid parameter" trace_id=20261224150147ABCDEF'),
        ("bad-receipt", ("send","--to", "me", "--one-way","--agent", "codex", "--file", str(report)), "SEND_UNCONFIRMED",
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
        sent = request(env, "send", "--to", recipient, "--one-way", "--stdin", data=long_text)
        assert sent["file_sent"] and (home / "upload-role").read_text().strip() == role
        assert uploaded.read_bytes() == long_text.encode()
    log = client(env, "logs", "-n", "200")
    assert all(x not in log for x in (str(report), report.name, "原文", "file_fixture", "ou_sam2",
                                      "user@example.org", "PRIVATE", "private-hint", "cli_secret", "om_secret"))
    print("Files passed: binary upload, ambiguous recipient, long Markdown, self-send, failure")


def images(env, home):
    png = base64.b64decode("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII=")
    photo = home / "private.PNG"
    photo.write_bytes(png)
    images_sent = home / "images-sent"
    files_sent = home / "files-sent"
    prior = files_sent.read_bytes()
    args = ("send", "--to", "sam@example.com", "--file", str(photo))
    for command in (args, ("send","--to", "me", "--one-way","--file", str(photo))):
        result = request(env, *command)
        assert result["image_sent"] and result["file_sent"] and result["status"] == "sent"
        assert (home / "upload").read_bytes() == png
    assert images_sent.read_text().splitlines() == ["ou_sam2 user", "ou_owner bot"]
    assert request(env, "send", "--group", "Team", "--file", str(photo))["image_sent"]
    assert json.loads((home / "group-image").read_text()) == {"image_key": "img_fixture"}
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


def codex_path(env, home):
    # A long-running service launched by DSH has no Codex on its PATH.
    folder = home / "codex only"
    folder.mkdir()
    binary = folder / "codex"
    binary.write_text("""#!/bin/sh
set -eu
test "$1" = app-server
test "$(command -v codex)" = "$0"
read -r init
echo '{"id":1,"result":{}}'
read -r initialized
read -r thread
echo '{"id":2,"result":{"thread":{"id":"not-a-real-thread"}}}'
""")
    binary.chmod(0o700)
    caller = dict(env, PATH=f"{folder}:{env['PATH']}", CODEX_THREAD_ID="10000000-0000-4000-9000-000000000000")
    assert not shutil.which("codex", path=env["PATH"])
    assert request(caller, "agents", "init", "codex")["components"]["codex"] == "ready"
    assert request(caller, "agents")[0]["status"] == "ready"
    # Reaching thread/read proves app-server launched. Stop before approval.
    for args in [("connect",), ("send", "--to", "me", "content")]:
        assert request(caller, *args, code=1)["code"] == "SESSION_UNAVAILABLE"
    assert request(dict(caller, PATH=env["PATH"]), "connect", code=1)["code"] == "AGENT_UNAVAILABLE"


def feishu(env, home):
    cli = home / "lark-cli"
    shutil.copyfile(ROOT / "tests/fixtures/lark-cli.sh", cli)
    cli.chmod(0o700)
    assert shutil.which("lark-cli", path=env["PATH"]) == str(cli)
    assert request(env,"channels","--json") == [dict(channel="feishu",default=True,binding="unbound",status="unbound",capabilities=["send","reply","search","file","group","mention"],max_file_bytes=30000000)]
    assert request(env,"sessions","--json") == []
    assert "暂无有效授权" in client(env,"sessions","--json=false")
    assert request(env, "doctor", "--via", "feishu")["checks"] == dict(search=True, send=True, send_user=True, reply=True, group=True)
    client(env,"doctor","--via","invalid",code=1)

    assert request(env, "status")["status"] == "stopped"
    assert request(env, "config")["channels"] == {}
    assert request(env, "config")["idle_timeout"] == "30m"
    assert not (home / ".mazai/config.json").exists()
    assert request(env, "init") == {"status": "ready"}
    assert not (home / ".agents").exists()
    assert request(env, "channels", "init", "feishu", data="yes\n", code=1)["status"] == "error"
    for args in (("send", "--via", "demo", "--to", "me", "--one-way", "test"),
                 ("send", "--to", "me", "--one-way", "unbound")):
        blocked = subprocess.run([BINARY, *args], env=env, capture_output=True, timeout=5)
        assert blocked.returncode != 0
        assert not (home / "sends").exists()
        assert not (home / ".mazai/config.json").exists()

    with service(env, "--live", bind=True) as (proc, console):
        status = request(env, "status")
        assert status["authorization_ttl"] == "24h0m0s"
        assert status["idle_timeout"] == "30m0s"
        assert status["protocol"] == 6
        codex_path(env, home)
        config = home / ".mazai/config.json"
        before = config.stat().st_mtime_ns
        assert request(env, "channels", "init", "feishu")["status"] == "bound"
        assert config.stat().st_mtime_ns == before
        assert request(env,"sessions","--json")==[]
        assert request(env,"disconnect","--all")["status"]=="disconnected"
        for owner in ("me", "Test", "OWNER@example.com"):
            blocked = request(env, "send", "--agent", "other", "--to", owner, "private", code=1)
            assert blocked["code"] == "AGENT_UNSUPPORTED"
        assert not (home / "sends").exists() and not (home / "listener").exists()
        send = ("send", "--to", "Sam", "test")
        assert request(env, "status")["connected"] is False
        assert request(env, *send, code=1)["code"] == "AMBIGUOUS_RECIPIENT"
        sent = request(env, "send", "--to", "Sam", "--department", "sales", "test")
        assert sent["status"] == "sent"
        with terminal(env, "send", "--json=false", "--to", "Sam", "test") as (sender, select):
            assert "test" in sender.stderr.readline() and "sales" in sender.stderr.readline()
            select("2")
            assert "已发送" in sender.communicate(timeout=5)[0]
        assert request(env, "status")["connected"] is False
        assert request(env, "disconnect", code=1)["code"] == "UNKNOWN_SESSION"
        assert request(env, "send", "--to", "me", "--one-way", "test")["status"] == "sent"
        assert request(env, "channels", "remove", "feishu", data="yes\n", code=1)["status"] == "error"
        assert request(env, "status")["bound_channels"] == 1
        markdown(env, home)
        files(env, home)
        images(env, home)
        assert request(env, "send", "--group", "Team", "hello")["status"] == "sent"
        assert json.loads((home / "group-text").read_text()) == {"text": "hello"}
        mentions(env, home)
        report = home / "team.md"
        report.write_text("original report")
        assert request(env, "send", "--group", "oc_team", "--file", str(report))["file_sent"]
        assert (home / "upload").read_text() == "original report"
        assert json.loads((home / "group-file").read_text()) == {"file_key": "file_fixture"}
        report.write_text("must not leave")
        for target in ("oc_dm", "oc_external"):
            assert request(env, "send", "--group", target, "--file", str(report), code=1)["code"] == "GROUP_UNAVAILABLE"
        assert (home / "upload").read_text() == "original report"
        for flag in ("--to", "--department"):
            client(env, "send", "--group", "Team", flag, "Sam", "test", code=2)
        assert not (home / "listener").exists()

    assert request(env,"channels","--json")[0]["status"]=="idle"
    table=client(env,"channels","--json=false")
    assert "feishu" in table and "bound" in table and "ou_owner" not in table
    assert request(env,"status")["status"]=="stopped"
    # A fresh service has lost all grants. Completion must never start a dialog
    # or a listener, even when it has to start the service itself.
    try:
        sent = request(env, "send", "--to", "me", "--one-way", "--agent", "codex", "--via", "feishu", "done")
        assert sent == {"status": "sent", "delivery": "confirmed", "channel":"feishu"}, sent
        assert not (home / "listener").exists()
        assert request(env, "status")["connected"] is False
        assert (home / "sends").read_text().count("sent") == 4
        assert "agent=codex event=send state=sent" in client(env, "logs")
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
            results = list(pool.map(lambda _: request(plain, "send", "--to", "me", "--one-way", "hi"), range(4)))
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
        client(env, "send", "--to", "me", "--one-way", "blocked", code=1)
        assert proc.wait(timeout=4) != 0

    with terminal(env, "channels", "init", "feishu") as (proc, console):
        assert "替换原绑定" in proc.stderr.readline()
        assert "yes" in proc.stderr.readline()
        console("yes")
        output, _ = proc.communicate(timeout=5)
        assert proc.returncode == 0 and json.loads(output)["status"] == "bound"
    cfg = home / ".mazai/config.json"
    assert cfg.stat().st_mode & 0o777 == 0o600
    saved = json.loads(cfg.read_text())
    assert saved["channels"]["feishu"]["owner"] == "ou_other"
    assert saved["idle_timeout"] == "30m"
    masked = client(env, "config", "--json")
    assert "ou_other" not in masked and "cli_demo" not in masked
    assert json.loads(masked)["default_channel"] == "feishu"
    assert request(env, "channels", "set-default", "feishu", "--json")["status"] == "default_set"
    assert request(env, "channels", "set-default", "missing", code=1)["code"] == "CHANNEL_UNAVAILABLE"
    saved["authorization_ttl"] = "2h"
    saved["idle_timeout"] = "15m"
    cfg.write_text(json.dumps(saved))
    with service(env, "--live"):
        status = request(env, "status")
        assert status["authorization_ttl"] == "2h0m0s"
        assert status["idle_timeout"] == "15m0s"
    assert request(env, "channels", "remove", "feishu", data="yes\n", code=1)["status"] == "error"
    with terminal(env, "channels", "remove", "feishu") as (proc, console):
        assert "移除" in proc.stderr.readline()
        console("yes")
        assert json.loads(proc.communicate(timeout=5)[0])["status"] == "removed"
    assert request(env, "channels")[0]["status"] == "unbound"
    with terminal(env, "channels", "init", "feishu") as (proc, console):
        assert "飞书账号" in proc.stderr.readline()
        console("yes")
        assert json.loads(proc.communicate(timeout=5)[0])["status"] == "bound"
    current = json.loads(cfg.read_text())
    assert current["channels"]["feishu"] == saved["channels"]["feishu"]
    assert current["authorization_ttl"] == "2h"
    assert current["idle_timeout"] == "15m"
    current["channels"]["feishu"]["owner"] = "broken"
    cfg.write_text(json.dumps(current))
    assert request(env, "channels")[0]["status"] == "error"
    print("Fake Feishu passed: binding, send, auto-start, identity change, config, channel management")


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
        feishu(env, Path(tmp))
