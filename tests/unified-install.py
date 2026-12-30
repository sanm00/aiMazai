"""Exercise the macOS release entry point without accessing a real profile or account."""
import hashlib
import http.server
import json
import socketserver
import threading
import os
import select
import time
from pathlib import Path
import pty
import subprocess
import sys
import tempfile

repo = Path(__file__).resolve().parents[1]
desktop = Path("/Applications/DeepSeek Harness.app/Contents/Resources/runtime/cli/bin/dsh")
release = Path(sys.argv[1]).resolve()


def run(env, executable, *args, success=True):
    master, slave = pty.openpty()
    try:
        with subprocess.Popen([str(executable), *args], cwd=env["HOME"], env=env, stdin=slave,
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True) as proc:
            os.write(master, b"yes\n")
            out, err = proc.communicate(timeout=40)
            assert (proc.returncode == 0) == success, (args, proc.returncode, out, err)
            return json.loads(out.splitlines()[-1])
    finally:
        os.close(master)
        os.close(slave)


def menu(env, launcher, choice):
    master, slave = pty.openpty()
    try:
        with subprocess.Popen([launcher], cwd=env["HOME"], env=env, stdin=slave, stdout=slave,
                              stderr=slave) as proc:
            os.write(master, choice + b"\nn\n")
            output = bytearray()
            deadline = time.monotonic() + 40
            while proc.poll() is None:
                if time.monotonic() > deadline:
                    proc.kill()
                    raise TimeoutError(output)
                if select.select([master], [], [], 0.1)[0]:
                    output.extend(os.read(master, 4096))
            assert proc.returncode == 0, output.decode()
    finally:
        os.close(master)
        os.close(slave)


def check_native_inputs(env, plugins):
    # Exercise both installed entry points without opening a real prompt or
    # starting the service. A native event must never send text or connect.
    requests = []

    class Local(http.server.BaseHTTPRequestHandler):
        def log_message(self, *_):
            pass

        def do_POST(self):
            req = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            requests.append(req)
            self.send_response(200)
            self.end_headers()
            res = {"status": "running", "protocol": 6} if req["Op"] == "status" else {"status": "pending"}
            self.wfile.write(json.dumps(res).encode())

    sock = plugins.parent / "bridge.sock"
    with socketserver.UnixStreamServer(str(sock), Local) as server:
        worker = threading.Thread(target=server.serve_forever)
        worker.start()
        try:
            hooks = json.loads((plugins / "codex/plugins/mazai/hooks/hooks.json").read_text())
            hook, = hooks["hooks"]["UserPromptSubmit"][0]["hooks"]
            assert hook["async"] is True
            prompt = "评审改动，完成后用马仔通知我"
            digest = hashlib.sha256(prompt.encode()).hexdigest()
            common = dict(session_id="10000000-0000-4000-9000-000000000000", cwd=env["HOME"], prompt=prompt)
            for cmd, event, host in [
                (["/bin/sh", "-c", hook["command"]], dict(common, hook_event_name="UserPromptSubmit", turn_id="t"), "codex"),
                ([plugins / "mazai", "_prompt", "deepseek"], dict(common, hook_event_name="agent/inbox/inserted",
                    message="m", instance="i", digest=digest), "deepseek")
            ]:
                requests.clear()
                res = subprocess.run(cmd, env=env, cwd=env["HOME"], input=json.dumps(event), capture_output=True,
                                     text=True, check=True, timeout=5)
                assert not res.stdout and not res.stderr
                assert [r["Op"] for r in requests] == ["status", "prepare"], requests
                assert requests[-1]["Agent"] == host and requests[-1]["early"]["Digest"] == digest
                assert prompt not in json.dumps(requests, ensure_ascii=False)
        finally:
            server.shutdown()
            worker.join()
    sock.unlink()


with tempfile.TemporaryDirectory(dir="/private/tmp") as work:
    home = Path(work)
    env = {"HOME": work, "PATH": f"{home}:/usr/bin:/bin", "DSH_HOME": str(home / ".dsh")}
    profile = home / ".dsh/profiles/desktop"
    profile.mkdir(parents=True)
    manifest = profile / "package.json"
    manifest.write_text('{"name":"test-profile","private":true,"dsh":{"profile":{"bundles":[]}}}')
    # The first run has no application or user session. Later calls must reuse both.
    fixture = (repo / "tests/fixtures/lark-cli.sh").read_text()
    (home / "lark-fixture").write_text("""#!/bin/sh
case "$1 $2" in
  "config init") echo config >> "$HOME/logins"; touch "$HOME/app"; exit 0 ;;
  "auth login") test -f "$HOME/app" || exit 1; echo login >> "$HOME/logins"; touch "$HOME/user"; exit 0 ;;
  "whoami --as") test -f "$HOME/$3" || { test "$3" = bot && test -f "$HOME/app"; } || exit 1 ;;
esac
""" + fixture)
    (home / "lark-fixture").chmod(0o700)
    # Exercise core and host installation without a Feishu CLI on PATH.
    (home / "codex").write_bytes((repo / "tests/fixtures/codex.sh").read_bytes())
    (home / "codex").chmod(0o700)
    launcher = release / "安装马仔.command"
    cli = home / ".local/bin/mazai"
    original = manifest.read_bytes()
    menu(env, launcher, b"")
    assert cli.is_file()
    result = run(dict(env, DSH_SESSION_ID="existing"), cli, "init")
    assert result == {"status": "ready"}
    assert (home / ".mazai").stat().st_mode & 0o777 == 0o700
    assert not (home / ".mazai/bin").exists()
    channel, = run(env, cli, "channels")
    assert channel["channel"] == "feishu" and channel["status"] == "unbound"
    codex, dsh = run(env, cli, "agents")
    assert codex["cli_found"] and codex["status"] == dsh["status"] == "uninitialized"
    run(env, cli, "init", "--agent", "dsh", success=False)
    run(env, cli, "agents", "init", success=False)
    assert not (home / ".agents").exists()
    assert not (home / ".mazai/config.json").exists()
    assert not (home / "logins").exists()
    assert manifest.read_bytes() == original
    assert not (profile / "node_modules").exists()
    # A blocked destination exercises the missing-CLI path without a network request.
    blocked = home / ".mazai/bin"
    blocked.touch()
    assert "bin 目录不可用" in run(env, cli, "channels", "init", "feishu", success=False)["message"]
    blocked.unlink()
    (home / "lark-fixture").rename(home / "lark-cli")
    result = run(env, cli, "channels", "init", "feishu", "--json")
    assert result["status"] == "bound" and all(result["checks"].values())
    config = home / ".mazai/config.json"
    binding = config.read_bytes()
    before = config.stat().st_mtime_ns
    assert run(env, cli, "channels", "init", "feishu")["status"] == "bound"
    assert config.stat().st_mtime_ns == before
    assert manifest.read_bytes() == original
    assert not (home / ".agents").exists()
    assert not (profile / "node_modules").exists()
    (home / "lark-cli").rename(home / "lark-fixture")
    plugins = home / ".mazai/plugins"
    assert not plugins.exists()
    (home / "untrusted").touch()
    menu(env, launcher, b"1")
    assert (plugins / "mazai").resolve() == cli
    skill_root = home / ".agents/skills/mazai"
    codex_root = plugins / "codex/plugins/mazai"
    plugin = json.loads((codex_root / ".codex-plugin/plugin.json").read_text())
    icon = (codex_root / plugin["interface"]["logo"]).read_bytes()
    assert icon == (codex_root / plugin["interface"]["composerIcon"]).read_bytes()
    assert icon == (skill_root / "assets/icon.svg").read_bytes()
    assert plugin["interface"]["displayName"] == "Mazai"
    assert 'display_name: "Mazai"' in (skill_root / "agents/openai.yaml").read_text()
    version = run(env, cli, "--version", "--json")["version"]
    if version.startswith("v"):
        assert version == "v" + plugin["version"]
    check_native_inputs(env, plugins)
    assert not (plugins / "dsh").exists()
    for source in (release / "plugins/codex").rglob("*"):
        if source.is_file():
            assert (plugins / source.relative_to(release / 'plugins')).read_bytes() == source.read_bytes()
    assert run(env, cli, "agents")[0]["status"] == "review_required"
    (home / "untrusted").unlink()
    assert (home / ".agents/skills/mazai/SKILL.md").read_bytes() == (release / "skills/mazai/SKILL.md").read_bytes()
    codex, dsh = run(env, cli, "agents")
    assert codex["status"] == "ready" and dsh["status"] == "uninitialized"
    assert manifest.read_bytes() == original
    assert not (home / ".mazai/bin").exists()
    if desktop.exists():
        menu(env, launcher, b"2")
        spec = json.loads(manifest.read_text())["dependencies"]["mazai"]
        assert spec.startswith("link:")
        assert (profile / spec[5:]).resolve() == plugins / "dsh"
        assert (profile / "node_modules/mazai").resolve() == plugins / "dsh"
        dsh_root = profile / "node_modules/mazai"
        package = json.loads((dsh_root / "package.json").read_text())
        assert package["version"] == plugin["version"]
        assert (dsh_root / package["icon"]).read_bytes() == icon
        for lang in ["zh", "en"]:
            meta = json.loads((dsh_root / f"locale/{lang}.json").read_text())["meta"]
            assert meta["title"] == plugin["interface"]["displayName"]
            assert meta["description"] in plugin["interface"]["longDescription"]
        assert not list(profile.glob("mazai-*.tgz"))
        assert not list(plugins.glob("**/*.tgz"))
        result = run(env, cli, "agents", "init", "codex", "dsh", "--json")
        assert result["components"]["dsh"] == "ready"
        assert run(env, cli, "agents")[1]["status"] == "offline"
        menu(env, launcher, b"3")
        assert (dsh_root / package["icon"]).read_bytes() == icon
        session = profile / "node_modules/mazai/session.js"
        assert home.resolve() in session.resolve().parents
        expected = session.read_bytes()
        session.unlink()
        assert run(env, cli, "agents")[1]["status"] == "uninitialized"
        assert run(env, cli, "agents", "init", "dsh")["components"]["dsh"] == "installed"
        assert session.read_bytes() == expected
        assert run(env, cli, "agents", "init", "dsh")["components"]["dsh"] == "ready"
    else:
        run(env, cli, "agents", "init", "dsh", success=False)
    installed = manifest.read_bytes()
    skill = home / ".agents/skills/mazai/SKILL.md"
    skill.write_text("local changes")
    run(env, cli, "init")
    assert skill.read_text() == "local changes"
    assert manifest.read_bytes() == installed
    assert (home / "logins").read_text().splitlines() == ["config", "login"]
    assert binding == (home / ".mazai/config.json").read_bytes()
    assert not (home / "sends").exists()
    print("Core-only init, skip, Codex and DSH selection, independent Feishu binding passed")
