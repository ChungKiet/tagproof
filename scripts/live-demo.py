"""Run a temporary TagProof session on loopback. No host mounts, no Tunnel."""
import argparse
import http.client
import json
import os
from pathlib import Path
import secrets
import subprocess
import sys
import time

REPO = Path(__file__).resolve().parents[1]
IMAGE = "tagproof:live-demo"
PORT = 18376


def docker(*args, **options):
    return subprocess.run(["docker", *args], check=True, **options)


def get(path):
    conn = http.client.HTTPConnection("127.0.0.1", PORT, timeout=4)
    try:
        conn.request("GET", path)
        response = conn.getresponse()
        response.read()
        return response.status
    finally:
        conn.close()


def verify(name):
    info = json.loads(docker("inspect", name, capture_output=True).stdout)[0]
    host = info["HostConfig"]
    expected = {"Memory": 4 * 1024**3, "NanoCpus": 2 * 10**9, "PidsLimit": 1024, "ReadonlyRootfs": True}
    if any(host[k] != v for k, v in expected.items()):
        raise RuntimeError("Missing resource limit or writable filesystem")
    if info["Config"]["User"] != "pwuser" or any(m["Type"] != "tmpfs" for m in info["Mounts"]):
        raise RuntimeError("Unexpected account or persistent storage")
    if host["PortBindings"] != {"8080/tcp": [{"HostIp": "127.0.0.1", "HostPort": str(PORT)}]}:
        raise RuntimeError("Unexpected published port")
    for path, allowed in {"/demo": [200], "/audit": [200], "/projects": [302,303],
                          "/api/projects": [401], "/signup": [404]}.items():
        status = get(path)
        if status not in allowed:
            raise RuntimeError(f"{path} returned {status}")
        print(path, status)
    print("Loopback only, non-root, 2 CPUs, 4 GiB, 1024 PIDs, temporary storage.")


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--check", action="store_true", help="Run smoke tests and stop")
    parser.add_argument("--build", action="store_true", help="Build the Docker image from this checkout")
    parser.add_argument("--free-audit", action="store_true", help="Use approved domains and Turnstile on loopback")
    args = parser.parse_args()
    mode = ["-e", "TAGPROOF_PUBLIC_AUDIT=1"]
    if args.free_audit:
        mode = ["-e", "TAGPROOF_FREE_AUDIT=1"]
        for key in ("TAGPROOF_PUBLIC_URL", "TAGPROOF_TURNSTILE_SITE_KEY",
                    "TAGPROOF_TURNSTILE_SECRET", "TAGPROOF_AUDIT_HOSTS"):
            if not os.getenv(key, "").strip():
                raise RuntimeError(f"Missing {key}")
            mode.extend(["-e", key])
    if args.build:
        docker("build", "-t", IMAGE, ".", cwd=REPO)
    name = "tagproof-session-" + secrets.token_hex(6)
    network = name + "-net"
    env = dict(os.environ, TAGPROOF_API_TOKEN=secrets.token_hex(32))
    docker("network", "create", network, stdout=subprocess.DEVNULL)
    try:
        docker("run", "-d", "--rm", "--init", "--name", name, "--network", network,
               "--read-only", "--tmpfs", "/tmp:rw,nosuid,nodev,size=768m,mode=1777",
               "--tmpfs", "/data:rw,noexec,nosuid,nodev,size=768m,mode=1777",
               "--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=1024",
               "--memory=4g", "--memory-swap=4g", "--cpus=2", "--shm-size=512m",
               "-p", f"127.0.0.1:{PORT}:8080", "-e", "TAGPROOF_API_TOKEN",
               *mode, "-e", "HOME=/tmp",
               IMAGE, "tagproof-server", "-workers=1", "-audit-workers=1",
               stdout=subprocess.DEVNULL, env=env)
        for _ in range(40):
            try:
                if get("/healthz") == 200:
                    break
            except (OSError, http.client.HTTPException):
                pass
            time.sleep(.5)
        else:
            raise RuntimeError("Container failed its health check")
        verify(name)
        if get("/audit/status") != (200 if args.free_audit else 404):
            raise RuntimeError("Unexpected free audit availability")
        if args.check:
            # Exercise the actual browser inside the limited container without visiting an external site.
            docker("exec", name, "node", "--input-type=module", "-e", """
                import { chromium } from 'playwright';
                const browser = await chromium.launch();
                try {
                  const page = await browser.newPage();
                  await page.goto('http://127.0.0.1:8080/demo');
                  await page.locator('a[href="/demo/report"]').first().click();
                  await page.locator('#findings').waitFor({ timeout: 10000 });
                  console.log('Browser opened the sample report.');
                } finally { await browser.close(); }
            """)
        else:
            print(f"Open http://127.0.0.1:{PORT}/demo or /audit. Ctrl+C ends the session.", flush=True)
            while True:
                time.sleep(3)
                if get("/healthz") != 200:
                    raise RuntimeError("Session stopped")
    except KeyboardInterrupt:
        pass
    finally:
        # Stop only the disposable container created for this session.
        subprocess.run(["docker", "rm", "-f", name], stdout=subprocess.DEVNULL)
        docker("network", "rm", network, stdout=subprocess.DEVNULL)


if __name__ == "__main__":
    try:
        main()
    except (FileNotFoundError, subprocess.CalledProcessError, RuntimeError, OSError) as error:
        sys.exit(f"Live demo unavailable. Start Docker Desktop and build the image. {error}")
