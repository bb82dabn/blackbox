"""Run four disposable BlackBox containers on an isolated Linux CI runner."""
import json
import secrets
import subprocess
import time
from contextlib import ExitStack
from http.cookiejar import CookieJar
from urllib.request import build_opener, HTTPCookieProcessor, Request
from urllib.error import URLError

FLEET = "/api/v1/fleet/"


def docker(*args):
    return subprocess.check_output(["docker", *args], text=True).strip()


class Node:
    def __init__(self, index, stack):
        self.name = f"bb-test-{index}"
        addr = f"127.0.0.1:{18700 + index}"
        self.url = "http://" + addr
        self.client = build_opener(HTTPCookieProcessor(CookieJar()))
        self.csrf = ""
        self.cid = docker("run", "-d", "--network", "host", "--read-only",
                          "--tmpfs", "/tmp", "--cap-drop", "ALL",
                          "--security-opt", "no-new-privileges:true",
                          "-e", "BLACKBOX_ADDR=" + addr,
                          "-e", "BLACKBOX_BASE_URL=" + self.url,
                          "-e", "BLACKBOX_DOCKER_ENABLED=false",
                          "blackbox:ci")
        stack.callback(docker, "rm", "-fv", self.cid)
        for _ in range(60):
            try:
                self.request("/api/setup/status")
                break
            except URLError:
                time.sleep(1)
        else:
            raise RuntimeError(f"{self.name} did not start")
        token = docker("exec", self.cid, "cat", "/data/setup.token")
        self.csrf = self.request("/api/setup/init", {
            "setup_token": token, "username": "admin",
            "password": secrets.token_urlsafe(24), "installation_name": self.name
        })["csrf_token"]
        self.request("/api/setup/complete", {})
        print(self.name, "setup complete", flush=True)

    def request(self, path, body=None, method=None):
        headers = {"Content-Type": "application/json", "Origin": self.url,
                   "X-CSRF-Token": self.csrf}
        data = None if body is None else json.dumps(body).encode()
        req = Request(self.url + path, data, headers, method=method)
        with self.client.open(req, timeout=15) as response:
            return json.load(response)

    def join(self, master):
        invite = master.request(FLEET + "invitations", {"note": self.name})
        pending = self.request(FLEET + "connect", {
            "master_url": master.url, "name": self.name,
            "invitation_code": invite["invitation"]["code"]
        })
        eid = pending["enrollment_id"]
        requests = master.request(FLEET + "enrollments")["enrollments"]
        match = next(item for item in requests if item["id"] == eid)
        if not pending["verification_phrase"] or match["verification_phrase"] != pending["verification_phrase"]:
            raise RuntimeError("Enrollment verification failed")
        master.request(FLEET + "enrollments/" + eid + "/approve", {"name": self.name})
        if self.request(FLEET + "connect/status")["status"] != "approved":
            raise RuntimeError("Member approval failed")
        print(self.name, "joined", flush=True)


def samples(master, previous):
    for _ in range(60):
        cards = master.request(FLEET + "overview")["hosts"]
        current = {c["host"]["id"]: c["latest_sample"]["ts"]
                   for c in cards if c["latest_sample"] and c["sample_age_ms"] < 30000}
        if len(cards) == len(current) == 4 and all(current.get(k, 0) > v for k, v in previous.items()):
            return current
        time.sleep(2)
    raise RuntimeError(f"Only {len(current)} fresh hosts among {len(cards)} cards or stalled samples")


if __name__ == "__main__":
    with ExitStack() as stack:
        master = Node(0, stack)
        master.request(FLEET + "settings", {"fleet_mode": "master"}, "PUT")
        for index in range(1, 4):
            Node(index, stack).join(master)
        before = samples(master, {})
        print("Four hosts reporting. Restarting master.", flush=True)
        docker("stop", master.cid)
        time.sleep(12)
        docker("start", master.cid)
        time.sleep(5)
        samples(master, before)
        print("Four distinct hosts reporting newer samples after restart.")
