"""Print only a digest for before/after checks on the dedicated demo."""
import hashlib
import json
import os
import pathlib
import re
import subprocess
import sys
import time
from urllib.request import build_opener, ProxyHandler, Request, HTTPRedirectHandler

project = os.environ["SYNAPSE_DEMO_COMPOSE_PROJECT"]
env = os.environ["SYNAPSE_DEMO_ENV_FILE"]
if not re.fullmatch(r"ft11-gl-[a-z0-9]+", project):
    raise SystemExit("Use a dedicated demo")
settings = dict(line.split("=", 1) for line in pathlib.Path(env).read_text().splitlines()
                if "=" in line and not line.startswith("#"))


class RejectRedirects(HTTPRedirectHandler):
    def redirect_request(self, *args):
        raise RuntimeError("Unexpected redirect")


local = build_opener(ProxyHandler({}), RejectRedirects())


def read(path, method="GET", data=None):
    if path == "keys":
        request = Request("http://127.0.0.1:8080/keys", headers={"Host": "portal.localhost:8080"})
    else:
        request = Request("http://127.0.0.1:8929/api/v4/projects/" + path,
                          method=method, data=json.dumps(data).encode() if data else None,
                          headers={"Content-Type": "application/json", "Host": "gitlab.localhost:8929",
                                   "PRIVATE-TOKEN": settings["SYNAPSE_GITLAB_TOKEN"]})
    with local.open(request, timeout=15) as response:
        return json.load(response) if method == "GET" else response.status


def query(sql):
    return subprocess.check_output(["docker", "compose", "-p", project, "--env-file", env,
                                    "-f", "deployments/compose.yaml", "exec", "-T", "db",
                                    "psql", "-X", "-U", "synapse", "-Atc", sql], text=True)


if sys.argv[1:] == ["--resend"]:
    info = query("""SELECT r.remote_id,r.hook_id FROM gitlab_repositories r
                    JOIN project_events e USING(project_id) JOIN projects p ON p.id=e.project_id
                    WHERE e.kind='gitlab.push' AND p.name LIKE 'Test %'
                    ORDER BY e.seq DESC LIMIT 1""").strip()
    remote, hook = info.split("|")
    base = f"{remote}/hooks/{hook}"
    endpoint = base + "/events"
    project_info = read(remote)
    assert project_info["path_with_namespace"].startswith("synapse-demo/p-")
    original = read(base)
    assert original["url"].startswith("http://portal.localhost:8080/hooks/gitlab/")
    branch = "resend-" + str(time.time_ns())
    expected = "refs/heads/" + branch

    def wait_for_event(previous=None):
        for _ in range(30):
            for event in read(endpoint):
                if event["id"] != previous and event["request_data"].get("ref") == expected:
                    assert str(event["response_status"]) == "204"
                    return event["id"]
            time.sleep(1)
        raise SystemExit("Delivery not found in GitLab history")

    try:
        read(base, "PUT", dict(url=original["url"], log_successful_deliveries=True))
        read(remote + "/repository/commits", "POST", dict(
            branch=branch, start_branch="main", commit_message="Delivery check",
            actions=[dict(action="create", file_path=branch+".txt", content="demo")]))
        event_id = wait_for_event()
        count = f"SELECT count(*) FROM project_events WHERE kind='gitlab.push' AND gitlab_ref LIKE '{expected}%'"
        assert query(count).strip() == "1"
        read(f"{endpoint}/{int(event_id)}/resend", "POST")
        wait_for_event(event_id)
        assert query(count).strip() == "1"
        print("OK real webhook redelivery, no duplicate")
    finally:
        read(base, "PUT", dict(url=original["url"],
                              log_successful_deliveries=original.get("log_successful_deliveries", False)))
    sys.exit(0)

state = [read("keys")]
for table in ("users", "projects", "project_memberships", "pages", "gitlab_users", "project_events"):
    state.append(query(f"SELECT md5(jsonb_agg(to_jsonb(t) ORDER BY to_jsonb(t))::text) FROM {table} t"))
links = query("SELECT project_id,binding,remote_id,hook_id FROM gitlab_repositories ORDER BY project_id")
if not links.strip():
    raise SystemExit("No repository")
state.append(links)
for row in links.splitlines():
    _, _, remote, hook = row.split("|")
    repo = read(remote)
    assert repo["visibility"] == "private"
    assert str(read(remote + "/hooks/" + hook)["id"]) == hook
    state.append([repo["path_with_namespace"],
                  sorted((m["id"], m["access_level"]) for m in read(remote + "/members/all?per_page=100")),
                  sorted((b["name"], b["commit"]["id"]) for b in read(remote + "/repository/branches?per_page=100"))])
print(hashlib.sha256(json.dumps(state, sort_keys=True).encode()).hexdigest())
