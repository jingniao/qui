#!/usr/bin/env python3
"""Run one real upgrade against fresh systemd services on a GitHub-hosted runner."""

import fcntl
import hashlib
import http.cookiejar
import json
import os
import secrets
import sqlite3
import ssl
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from contextlib import contextmanager
from pathlib import Path

DATABASE = Path("/var/lib/proxy-panel/panel.db")
TOKEN = DATABASE.with_name("setup-token")
CERTIFICATE = "/etc/proxy-panel/tls/server.crt"
ORIGIN = "https://127.0.0.1:22550"
UPDATER = "/usr/local/bin/qui-update"
RELEASES = "https://github.com/jingniao/qui/releases/download"
ENROLLMENT_VERSION = "1.7.4"
INITIAL_AGENT = "1.7.5"
TARGET_AGENT = "1.14.0"
REDACT = []


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def run(*args, quiet=False):
    completed = subprocess.run(args, text=True, encoding="utf-8", errors="replace",
                               stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
    output = completed.stdout
    redactions = REDACT + ([TOKEN.read_text().strip()] if TOKEN.is_file() else [])
    for secret in filter(None, redactions):
        output = output.replace(secret, "[redacted]")
    if not quiet or completed.returncode:
        print(output.rstrip(), flush=True)
    if completed.returncode:
        raise RuntimeError(f"{args[0]} exited {completed.returncode}")
    return completed.stdout.strip()


def wait_for(label, probe, timeout=90):
    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        value = probe()
        if value:
            return value
        time.sleep(2)
    raise RuntimeError(f"Timed out waiting for {label} after {timeout}s")


class Panel:
    username = "acceptance-owner"

    def __init__(self):
        self.password = secrets.token_urlsafe(24)
        REDACT.append(self.password)
        self.opener = urllib.request.build_opener(
            urllib.request.ProxyHandler({}),
            urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=CERTIFICATE)),
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
        )
        self.csrf = ""

    def request(self, path, payload=None):
        data = None if payload is None else json.dumps(payload).encode()
        request = urllib.request.Request(
            ORIGIN + "/api/v1" + path, data=data,
            headers={"Content-Type": "application/json", "Origin": ORIGIN, "X-CSRF-Token": self.csrf},
        )
        try:
            with self.opener.open(request, timeout=60) as response:
                return json.load(response)
        except urllib.error.HTTPError as error:
            detail = error.read().decode(errors="replace")
            raise RuntimeError(f"{request.get_method()} {path}: HTTP {error.code}: {detail}") from None

    def setup(self):
        token = TOKEN.read_text().strip()
        REDACT.append(token)
        result = self.request("/auth/setup", {
            "token": token, "username": self.username, "password": self.password,
            "platformName": "Upgrade acceptance", "timezone": "UTC",
        })
        self.csrf = result["csrfToken"]

    def login(self):
        self.csrf = self.request("/auth/login", {
            "username": self.username, "password": self.password,
        })["csrfToken"]

    def node(self, node_id):
        return self.request(f"/nodes/{node_id}")

    def task(self, task_id, mode):
        tasks = self.request("/agent-updates?page=1&pageSize=20")["items"]
        task, = [task for task in tasks if task["id"] == task_id]
        require(task.get("mode", "worker") == mode, f"Wrong task type: {task}")
        return task

    def attempt(self, task):
        attempts = self.request(f"/agent-updates/{task['id']}/attempts?page=1&pageSize=20")
        attempt, = attempts["items"]
        require(attempts["total"] == 1 and attempt["commandId"] == task["commandId"] and attempt["current"],
                f"An extra attempt was created or the original is no longer current: {attempts}")
        return attempt


def bundle(directory, version):
    return directory / f"proxy-control-{version}-linux-amd64.tar.gz"


def download_release(work, version):
    directory = work / version
    directory.mkdir()
    archive = bundle(directory, version)
    for filename in (archive.name, "SHA256SUMS"):
        run("curl", "-fsSL", "--retry", "2", "-o", str(directory / filename),
            f"{RELEASES}/v{version}/{filename}", quiet=True)
    sums = (directory / "SHA256SUMS").read_text().splitlines()
    digest, = [line.split()[0] for line in sums if line.split()[-1].lstrip("*") == archive.name]
    with archive.open("rb") as content:
        require(hashlib.file_digest(content, "sha256").hexdigest() == digest,
                f"Release v{version} bundle digest differs")
    run("tar", "-xzf", str(archive), "-C", str(directory), quiet=True)
    return directory


def installer(directory, version, script):
    return directory / bundle(directory, version).name.removesuffix(".tar.gz") / "deploy" / "linux" / script


def offline_args(directory, version):
    return ["--version", version, "--bundle", str(bundle(directory, version)),
            "--sums", str(directory / "SHA256SUMS")]


def migration_head():
    with sqlite3.connect(f"{DATABASE.as_uri()}?mode=ro") as db:
        head, = db.execute("SELECT MAX(version) FROM schema_migrations").fetchone()
        return head


def stored_request(mode, command_id):
    with sqlite3.connect(f"{DATABASE.as_uri()}?mode=ro") as db:
        if mode == "worker":
            row = db.execute("SELECT request_json FROM agent_update_attempts WHERE command_id=?", (command_id,)).fetchone()
        else:
            row = db.execute("SELECT request_json FROM agent_system_update_attempts WHERE attempt_id=?", (command_id,)).fetchone()
        require(row is not None, f"Stored command {command_id} is missing")
        return row[0]


def confirmed_revision(node):
    with sqlite3.connect(f"{DATABASE.as_uri()}?mode=ro") as db:
        revision, = db.execute("SELECT revision FROM node_runtime_state WHERE node_id=?", (node,)).fetchone()
        return revision


def running_system_agent():
    pid = int(run("systemctl", "show", "proxy-agent.service", "-p", "MainPID", "--value", quiet=True))
    executable = Path(f"/proc/{pid}/exe")
    try:
        if pid == 0 or not executable.samefile("/usr/local/bin/proxy-agent"):
            return False
    except FileNotFoundError:
        # The old-state reset can restart the unit while the PID is observed.
        return False
    return str(executable)


def upgrade_panel(panel, directory, version):
    run(UPDATER, "--component", "panel", "--yes", *offline_args(directory, version))
    require(run("/usr/local/bin/proxy-panel", "--version") == f"proxy-panel {version}",
            f"Candidate panel did not install as {version}")
    run("systemctl", "is-active", "proxy-panel.service")
    panel.login()


@contextmanager
def hold_bridge():
    """Delay the real root updater after the Agent deposits its real request."""
    lock_path = Path("/run/qui-acceptance-hold-update.lock")
    dropin = Path("/run/systemd/system/proxy-agent-update.service.d/acceptance.conf")
    dropin.parent.mkdir(parents=True, exist_ok=True)
    with lock_path.open("x") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX)
        dropin.write_text(f"[Service]\nExecStartPre=/usr/bin/flock {lock_path} /usr/bin/true\n")
        run("systemctl", "daemon-reload", quiet=True)
        try:
            yield
        finally:
            dropin.unlink()
            run("systemctl", "daemon-reload", quiet=True)
    lock_path.unlink()


@contextmanager
def hold_agent():
    """Keep the real legacy worker paused while its original task migrates."""
    run("systemctl", "freeze", "proxy-agent.service", quiet=True)
    try:
        yield
    finally:
        run("systemctl", "thaw", "proxy-agent.service", quiet=True)


def save(evidence, name, data):
    (evidence / f"{name}.json").write_text(json.dumps(data, ensure_ascii=False, indent=2) + "\n")
    print(f"{name}: {json.dumps(data, ensure_ascii=False)}")


def verify_before_after(panel, mode, task, request_digest, revision, evidence):
    actual = panel.task(task["id"], mode)
    for key in ("id", "commandId", "nodeId", "revision", "generation"):
        require(actual[key] == task[key], f"{key} changed for the original {mode} task: {actual}")
    require(actual["status"] in ("queued", "running"), f"Task is no longer in flight: {actual}")
    require(actual["revision"] == revision, f"Unexpected revision: {actual}")
    request = stored_request(mode, actual["commandId"])
    require(hashlib.sha256(request).hexdigest() == request_digest, "Original command bytes changed")
    attempt = panel.attempt(actual)
    save(evidence, f"before-resume-{migration_head()[:4]}", {
        "panelMigration": migration_head(), "task": actual, "attempt": attempt, "requestSHA256": request_digest,
    })


def exercise(mode, candidate, sha, candidate_version, evidence, work):
    # The v1.7.5 first-install script creates system-update before enrollment,
    # but that version's enrollment checks reject the directory. Build the
    # v1.7.5 starting point via the supported upgrade of an enrolled Agent.
    enrollment_release = download_release(work, ENROLLMENT_VERSION)
    agent_release = download_release(work, INITIAL_AGENT)
    start_panel = ENROLLMENT_VERSION if mode == "worker" else INITIAL_AGENT
    panel_release = enrollment_release if mode == "worker" else agent_release
    run("bash", str(installer(panel_release, start_panel, "panel-install.sh")), "--yes",
        "--address", "127.0.0.1", "--http-port", "22550", "--grpc-port", "18880",
        *offline_args(panel_release, start_panel))
    require(run("/usr/local/bin/proxy-panel", "--version") == f"proxy-panel {start_panel}",
            "Incorrect starting panel version")
    panel = Panel()
    panel.setup()
    enrollment = panel.request("/nodes/enrollment-token", {"name": f"upgrade-{mode}", "connectHost": "127.0.0.1"})
    node = enrollment["node"]["id"]
    token = enrollment["enrollmentToken"]
    REDACT.append(token)
    run("bash", str(installer(enrollment_release, ENROLLMENT_VERSION, "node-install.sh")),
        *offline_args(enrollment_release, ENROLLMENT_VERSION), "--panel", "127.0.0.1", "--grpc-host", "127.0.0.1",
        "--http-port", "22550", "--grpc-port", str(enrollment["install"]["grpcPort"]),
        "--ca-sha256", enrollment["install"]["caSha256"], "--token", token, "--core", "xray")
    run(UPDATER, "--component", "agent", "--yes", *offline_args(agent_release, INITIAL_AGENT))
    require(run("/usr/local/bin/proxy-agent", "--version") == f"proxy-agent {INITIAL_AGENT}",
            "Incorrect starting Agent version")

    flag = "agentSystemUpdateSupported" if mode == "system" else "agentUpdateSupported"

    def ready():
        status = panel.node(node)
        return status["status"] in ("online", "degraded") and status["agentVersion"] == INITIAL_AGENT and status[flag]

    wait_for(f"{mode} update capability from the actual v{INITIAL_AGENT} Agent", ready)
    revision = panel.request(f"/nodes/{node}/baseline", {"confirmNodeId": node})["revision"]
    wait_for("Agent to confirm baseline revision",
             lambda: panel.node(node)["heartbeat"].get("successful_revision") == revision)
    payload = {"nodeId": node, "confirmNodeId": node, "revision": revision}
    target = TARGET_AGENT
    if mode == "worker":
        # The old importer accepts only the newest published formal release.
        entries = panel.request(f"/agent-releases/{target}/import", {})
        signed, = [entry for entry in entries if entry["signed"]["manifest"]["architecture"] == "amd64"]
        payload["releaseId"] = signed["id"]
    else:
        payload["targetVersion"] = target

    with hold_agent() if mode == "worker" else hold_bridge():
        task = panel.request("/agent-updates", payload)
        command = task["commandId"]
        request_digest = hashlib.sha256(stored_request(mode, command)).hexdigest()
        if mode == "system":
            request_path = Path("/var/lib/proxy-agent/system-update/request.json")

            def dispatched():
                if not request_path.exists():
                    return False
                request = json.loads(request_path.read_text())
                return request["operation"] == "upgrade" and request["taskId"] == task["id"] and request["attemptId"] == command

            wait_for("original complete updater request at the real root bridge", dispatched)
            require(panel.task(task["id"], mode)["status"] == "running", "Panel did not dispatch the original task")
        else:
            verify_before_after(panel, mode, task, request_digest, revision, evidence)
            upgrade_panel(panel, agent_release, INITIAL_AGENT)

        require(migration_head().startswith("0158_"), f"Unexpected v1.7.5 database head: {migration_head()}")
        verify_before_after(panel, mode, task, request_digest, revision, evidence)
        upgrade_panel(panel, candidate, candidate_version)
        require(migration_head().startswith("0170_"), f"Candidate migration head: {migration_head()}")
        verify_before_after(panel, mode, task, request_digest, revision, evidence)

    def completed_task():
        result = panel.task(task["id"], mode)
        require(result["commandId"] == command and result["generation"] == task["generation"],
                f"Original attempt was replaced: {result}")
        if result["status"] == "success":
            return result
        require(result["status"] in ("queued", "running", "unconfirmed"),
                f"Original task reached a failure: {result}")
        return False

    result = wait_for("successful receipt on the original attempt", completed_task, timeout=360)
    attempt = panel.attempt(result)
    require(attempt["status"] == "success" and attempt["generation"] == 1, f"Wrong attempt result: {attempt}")
    save(evidence, "panel-receipt", {"task": result, "attempt": attempt})
    require(confirmed_revision(node) == revision, "The panel's confirmed configuration revision changed")

    if mode == "system":
        receipt = result["systemResult"]
        receipt_path = Path("/var/lib/proxycontrol-install/agent-system-updates") / command / "result.json"
        on_disk = json.loads(receipt_path.read_text())
        require(receipt == attempt["systemResult"] == on_disk, "Root bridge and panel disagree on the receipt")
        require(receipt["taskId"] == task["id"] and receipt["attemptId"] == command and receipt["revision"] == revision
                and receipt["status"] == "success" and receipt["exitCode"] == 0
                and receipt["targetVersion"] == target
                and all(receipt[field]["version"] == target for field in ("bootstrapVersion", "installedVersion", "runningVersion")),
                f"Invalid original system update success receipt: {receipt}")
        require(run("/usr/local/bin/proxy-agent", "--version") == f"proxy-agent {target}", "Bootstrap did not update")
        # Resetting legacy state after ACK can replace the managed supervisor
        # with a direct Agent. Verify the actual systemd process in either case.
        executable = wait_for("systemd Agent after legacy state reset", running_system_agent)
        require(run(executable, "--version") == f"proxy-agent {target}", "The live systemd Agent has the wrong version")
        run("systemctl", "is-active", "proxy-agent.service")
    else:
        run("systemctl", "is-active", "proxy-agent.service")
        running = run("runuser", "-u", "proxy-agent", "--", "/usr/local/bin/proxy-agent",
                      "--config", "/etc/proxy-agent/config.yaml", "--local-agent-status")
        require(running == f"proxy-agent-local-v1 running {target} ready", f"Actual Agent is not ready: {running}")
        receipt = result["result"]
        manifest = signed["signed"]["manifest"]
        require(receipt == attempt["result"] and receipt["id"] == command and receipt["node_id"] == node
                and receipt["revision"] == revision
                and receipt["status"] == "success" and receipt["installed_version"] == target
                and receipt["installed_digest"] == manifest["sha256"]
                and receipt["installed_sequence"] == manifest["sequence"],
                f"Worker receipt does not match the original signed release: {receipt}")
        require(run("/usr/local/bin/proxy-agent", "--version") == f"proxy-agent {INITIAL_AGENT}",
                "Historical worker task unexpectedly replaced the bootstrap")

    history = panel.request("/task-records?page=1&pageSize=20&type=agent&status=success")
    record, = [record for record in history["items"] if record["id"] == task["id"]]
    require(record["mode"] == mode and record["status"] == "success"
            and record["systemResult" if mode == "system" else "result"] == receipt,
            f"Task Record API does not show the original successful receipt: {record}")
    save(evidence, "task-record", record)
    reported_node = panel.node(node)
    save(evidence, "success", {
        "sourceSHA": sha, "panelVersion": candidate_version, "panelMigration": migration_head(),
        "runningAgent": target, "task": result, "attempt": attempt, "confirmedRevision": confirmed_revision(node),
        "panelAgentVersion": reported_node["agentVersion"], "panelHeartbeatRevision": reported_node["heartbeat"].get("successful_revision"),
    })


def main():
    _, mode, candidate, sha, version, evidence = sys.argv
    candidate, evidence = Path(candidate), Path(evidence)
    require(mode in ("system", "worker"), f"Unknown scenario: {mode}")
    require(os.environ.get("GITHUB_ACTIONS") == "true" and os.geteuid() == 0,
            "This acceptance must run as root on a disposable GitHub Actions runner")
    require(not DATABASE.exists() and not Path("/etc/proxy-agent/config.yaml").exists(), "Runner already has QUI installed")
    require((candidate / "source-sha").read_text().strip() == sha, "Candidate bundle source differs")
    evidence.mkdir()
    try:
        with tempfile.TemporaryDirectory(prefix="qui-v175-") as directory:
            exercise(mode, candidate, sha, version, evidence, Path(directory))
    finally:
        journal = subprocess.check_output([
            "journalctl", "--no-pager", "-n", "160", "-o", "short-iso", "-u", "proxy-panel.service",
            "-u", "proxy-agent.service", "-u", "proxy-agent-update.service",
        ], text=True)
        for secret in filter(None, REDACT + ([TOKEN.read_text().strip()] if TOKEN.is_file() else [])):
            journal = journal.replace(secret, "[redacted]")
        (evidence / "journal.log").write_text(journal)


if __name__ == "__main__":
    main()
