"""Operator bootstrap for an isolated local Compose demo only."""
import argparse
import datetime
import json
import os
import pathlib
import re
import secrets
import subprocess
import urllib.error
import urllib.parse
import urllib.request

project = os.environ["SYNAPSE_DEMO_COMPOSE_PROJECT"]
env_file = pathlib.Path(os.environ["SYNAPSE_DEMO_ENV_FILE"])
if not re.fullmatch(r"ft11-gl-[a-z0-9]+", project) or env_file.stat().st_mode & 0o077:
    raise SystemExit("Use an isolated ft11-gl-* project and private env file")
compose = ["docker", "compose", "--env-file", str(env_file), "-p", project,
           "-f", "deployments/compose.yaml", "-f", "deployments/compose.lab.yaml",
           "-f", "deployments/compose.gitlab.yaml", "exec", "-T"]


def run(*args, data=None):
    return subprocess.check_output(compose + list(args), input=data, text=True).strip()


class LocalOnly(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        raise RuntimeError("Unexpected GitLab redirect")


client = urllib.request.build_opener(urllib.request.ProxyHandler({}), LocalOnly())


def api(method, path, data=None):
    req = urllib.request.Request("http://127.0.0.1:8929/api/v4/" + path,
                                 data=json.dumps(data).encode() if data is not None else None,
                                 headers={"Host": "gitlab.localhost:8929", "PRIVATE-TOKEN": admin,
                                          "Content-Type": "application/json"}, method=method)
    try:
        with client.open(req, timeout=45) as response:
            return json.loads(response.read() or "null")
    except urllib.error.HTTPError as err:
        raise SystemExit(f"GitLab {method} {path.split('?')[0]} HTTP {err.code}") from None


def create_user(name, sub=None):
    data = dict(username=name, name=name, email=name+"@synapse.example.org",
                password=secrets.token_urlsafe(36), skip_confirmation=True,
                projects_limit=0, can_create_group=False)
    if sub:
        data.update(provider="openid_connect", extern_uid=sub)
    return api("POST", "users", data)


def prepare():
    if "SYNAPSE_GITLAB_TOKEN=" in env_file.read_text():
        raise SystemExit("Already configured")
    api("PUT", "application/settings", dict(signup_enabled=False,
        outbound_local_requests_whitelist=["portal.localhost:8080"]))
    operator = api("GET", "user")["id"]
    group = api("POST", "groups", dict(name="synapse-demo", path="synapse-demo",
                visibility="private", project_creation_level="maintainer"))
    bot = create_user("synapse_bot")
    api("POST", f"groups/{group['id']}/members", dict(user_id=bot["id"], access_level=40))
    pat = api("POST", f"users/{bot['id']}/personal_access_tokens",
              dict(name="synapse-demo", scopes=["api"]))
    with env_file.open("a") as f:
        f.write(f"\nSYNAPSE_GITLAB_OPERATOR_ID={operator}\nSYNAPSE_GITLAB_NAMESPACE_ID={group['id']}\nSYNAPSE_GITLAB_TOKEN={pat['token']}\n")


def bind(sub):
    if not re.fullmatch("[a-f0-9]{32}", sub):
        raise SystemExit("Invalid account ID")
    name = "s_" + sub
    found = api("GET", "users?provider=openid_connect&extern_uid="+sub)
    if len(found) > 1:
        raise SystemExit("Ambiguous identity")
    uid = (found[0] if found else create_user(name, sub))["id"]
    user = api("GET", f"users/{uid}")
    if (user["state"] != "active" or user["username"] != name or user["is_admin"]
            or not any(i["provider"] == "openid_connect" and i["extern_uid"] == sub
                       for i in user["identities"])):
        raise SystemExit("Identity mismatch or blocked account")
    sql = f"""BEGIN;
    INSERT INTO gitlab_users(user_id,instance,issuer,remote_id)
    VALUES ('{sub}','http://gitlab.localhost:8929','http://portal.localhost:8080',{int(uid)})
    ON CONFLICT(user_id) DO NOTHING;
    SELECT 1 / count(*) FROM gitlab_users WHERE user_id='{sub}' AND remote_id={int(uid)}
      AND instance='http://gitlab.localhost:8929' AND issuer='http://portal.localhost:8080';
    UPDATE gitlab_repositories SET desired=desired+1,next_attempt=now();
    COMMIT;"""
    run("db", "psql", "-X", "-v", "ON_ERROR_STOP=1", "-U", "synapse", data=sql)
    print("Verified GitLab user", uid)
    return uid


parser = argparse.ArgumentParser()
parser.add_argument("action", choices=["prepare", "bind", "test-bind"])
parser.add_argument("subjects", nargs="*")
args = parser.parse_args()
# The token stays in memory and is revoked even on API failures.
admin = run("gitlab", "gitlab-rails", "runner",
    "t=User.find_by_username!('root').personal_access_tokens.create!(name: 'ft11-operator', scopes: [:api], expires_at: 1.day.from_now); puts t.token").splitlines()[-1]
try:
    if args.action == "prepare":
        prepare()
    else:
        for subject in args.subjects:
            uid = bind(subject)
        if args.action == "test-bind":
            if len(args.subjects) != 2 or not os.environ.get("FT11_TEMP"):
                raise SystemExit("Requires an isolated test directory")
            pat = api("POST", f"users/{uid}/personal_access_tokens",
                      dict(name="ft11-push", scopes=["write_repository"],
                           expires_at=str(datetime.date.today()+datetime.timedelta(days=1))))
            path = pathlib.Path(os.environ["FT11_TEMP"]) / "git-token"
            with os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600), "w") as token:
                token.write(pat["token"])
finally:
    api("DELETE", "personal_access_tokens/self")
