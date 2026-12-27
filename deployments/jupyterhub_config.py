import asyncio
import logging
import os
import re
import secrets
from urllib.parse import urlsplit

import jwt
from oauthenticator.generic import GenericOAuthenticator
from oauthenticator.oauth2 import OAuthLoginHandler, OAuthLogoutHandler, _deserialize_state, _serialize_state
from tornado.httpclient import HTTPClientError
from tornado.simple_httpclient import SimpleAsyncHTTPClient
from tornado.web import HTTPError
from traitlets import default

issuer = os.environ["SYNAPSE_ISSUER"]
public_url = os.environ["JUPYTERHUB_PUBLIC_URL"]


class OIDCLoginHandler(OAuthLoginHandler):
    def set_state_cookie(self, state_cookie_value):
        state = _deserialize_state(state_cookie_value)
        self.oidc_nonce = secrets.token_urlsafe(32)
        state["oidc_nonce"] = self.oidc_nonce
        super().set_state_cookie(_serialize_state(state))

    def authorize_redirect(self, *args, extra_params=None, **kwargs):
        params = dict(extra_params or {}, nonce=self.oidc_nonce)
        return super().authorize_redirect(*args, extra_params=params, **kwargs)


class PortalAuthenticator(GenericOAuthenticator):
    login_handler = OIDCLoginHandler

    @default("http_client")
    def _default_http_client(self):
        # Use the container resolver. libcurl treats *.localhost as loopback.
        return SimpleAsyncHTTPClient(force_instance=True)

    async def get_token_info(self, handler, params):
        try:
            token_info = await super().get_token_info(handler, params)
        except HTTPClientError:
            raise HTTPError(502, "OIDC token exchange failed") from None
        expected_nonce = _deserialize_state(handler.get_state_cookie()).get("oidc_nonce")
        try:
            token = token_info["id_token"]
            kid = jwt.get_unverified_header(token)["kid"]
            jwks = await self.httpfetch(f"{issuer}/keys", validate_cert=True)
            key_data = next(key for key in jwks["keys"] if key["kid"] == kid)
            claims = jwt.decode(
                token,
                jwt.PyJWK.from_dict(key_data, algorithm="RS256").key,
                algorithms=["RS256"],
                issuer=issuer,
                audience=self.client_id,
                options={"require": ["iss", "aud", "sub", "iat", "exp", "nonce"]},
            )
            if (claims["aud"] not in (self.client_id, [self.client_id])
                    or claims.get("azp", self.client_id) != self.client_id
                    or not expected_nonce
                    or not secrets.compare_digest(claims["nonce"], expected_nonce)):
                raise ValueError("invalid OIDC claims")
        except HTTPClientError:
            raise HTTPError(502, "OIDC key lookup failed") from None
        except (jwt.PyJWTError, KeyError, TypeError, ValueError, StopIteration):
            raise HTTPError(403, "Invalid OIDC identity token") from None
        token_info["verified_subject"] = claims["sub"]
        return token_info

    async def token_to_user(self, token_info):
        try:
            info = await super().token_to_user(token_info)
        except HTTPClientError:
            raise HTTPError(502, "OIDC userinfo lookup failed") from None
        if (info.get("sub") != token_info["verified_subject"]
                or not re.fullmatch(r"[0-9a-f]{32}", token_info["verified_subject"])):
            raise HTTPError(403, "OIDC subject mismatch")
        return info


def hub_username(userinfo):
    return f"u_{userinfo['sub']}"


def reject_spawn(_spawner):
    raise HTTPError(403, "Notebook servers are outside this authentication demo")


def log_request(handler):
    # Request paths are useful for diagnostics. OAuth query strings carry codes.
    logging.getLogger("JupyterHub").info(
        "%s %s %s", handler.get_status(), handler.request.method,
        urlsplit(handler.request.uri).path,
    )


class LabLogoutHandler(OAuthLogoutHandler):
    async def _shutdown_servers(self, user):
        # Hub skips pending spawners and can return before a slow stop finishes.
        try:
            async with asyncio.timeout(150):
                while (server := user.spawners.get("")) and server.pending:
                    await asyncio.sleep(0.25)
            await super()._shutdown_servers(user)
            async with asyncio.timeout(30):
                while (server := user.spawners.get("")) and server.active:
                    await asyncio.sleep(0.25)
        except TimeoutError:
            self._backend_logout_cleanup(user.name)
            raise HTTPError(503, "Lab shutdown incomplete") from None


def configure_lab(c):
    prefix = os.environ["SYNAPSE_LAB_PREFIX"]
    if not re.fullmatch(r"[a-z0-9][a-z0-9_-]*", prefix):
        raise ValueError("Invalid Compose project")

    def prepare_home(spawner):
        match = re.fullmatch(r"u_([0-9a-f]{32})", spawner.user.name)
        if not match:
            raise HTTPError(403, "Invalid Lab identity")
        volume = f"{prefix}-lab-home-{match[1]}"
        spawner.volumes = {volume: "/home/lab"}

    PortalAuthenticator.logout_handler = LabLogoutHandler
    c.JupyterHub.spawner_class = "dockerspawner.DockerSpawner"
    c.JupyterHub.hub_bind_url = "http://0.0.0.0:8081"
    c.JupyterHub.hub_connect_url = "http://hub:8081"
    c.JupyterHub.concurrent_spawn_limit = 2
    c.JupyterHub.cleanup_servers = True
    c.Spawner.pre_spawn_hook = prepare_home
    c.Spawner.default_url = "/lab"
    c.Spawner.start_timeout = 90
    c.Spawner.http_timeout = 30
    c.DockerSpawner.image = os.environ["SYNAPSE_LAB_IMAGE"]
    c.DockerSpawner.pull_policy = "never"
    c.DockerSpawner.network_name = os.environ["SYNAPSE_LAB_NETWORK"]
    c.DockerSpawner.use_internal_ip = True
    c.DockerSpawner.name_template = prefix + "-lab-{username}"
    c.DockerSpawner.remove = True
    c.DockerSpawner.mem_limit = "1G"
    c.DockerSpawner.cpu_limit = 1
    c.DockerSpawner.extra_create_kwargs = {
        "labels": {"synapse.lab.project": prefix},
    }
    c.DockerSpawner.extra_host_config = {
        "cap_drop": ["ALL"],
        "security_opt": ["no-new-privileges"],
        "pids_limit": 256,
    }


c = get_config()  # noqa: F821
c.JupyterHub.authenticator_class = PortalAuthenticator
c.JupyterHub.bind_url = "http://0.0.0.0:8000"
c.JupyterHub.default_url = "/hub/home"
c.JupyterHub.tornado_settings = {"log_function": log_request}
c.JupyterHub.shutdown_on_logout = True
if os.environ.get("SYNAPSE_LAB_ENABLED") == "1":
    configure_lab(c)
else:
    c.Spawner.pre_spawn_hook = reject_spawn

c.PortalAuthenticator.client_id = "jupyterhub"
c.PortalAuthenticator.client_secret = os.environ["JUPYTERHUB_CLIENT_SECRET"]
c.PortalAuthenticator.oauth_callback_url = f"{public_url}/hub/oauth_callback"
c.PortalAuthenticator.authorize_url = f"{issuer}/authorize"
c.PortalAuthenticator.token_url = f"{issuer}/oauth/token"
c.PortalAuthenticator.userdata_url = f"{issuer}/userinfo"
c.PortalAuthenticator.scope = ["openid", "profile"]
c.PortalAuthenticator.username_claim = hub_username
c.PortalAuthenticator.enable_pkce = True
c.PortalAuthenticator.http_request_kwargs = {"follow_redirects": False}
c.PortalAuthenticator.allow_all = True
c.PortalAuthenticator.auto_login = True
c.PortalAuthenticator.logout_redirect_url = issuer + ("/logout/continue" if "1" in (os.getenv("SYNAPSE_GITLAB_LOGOUT"), os.getenv("SYNAPSE_OVERLEAF_LOGOUT")) else "/login")
