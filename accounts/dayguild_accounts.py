"""Fixed-client Dayguild SSO. Dashboard cookies and memory grants stay local."""

import base64
import hashlib
import hmac
import re
import secrets
from dataclasses import dataclass, field
from threading import Lock
from time import monotonic
from typing import Callable
from urllib.parse import urlencode, urlsplit

from starlette.responses import HTMLResponse, JSONResponse, RedirectResponse
from starlette.routing import Route, Router

DASHBOARD_COOKIE = "__Host-dayguild-account"


HEADERS = {"Cache-Control": "no-store", "Referrer-Policy": "no-referrer"}


def digest(text):
    return hashlib.sha256(text.encode()).hexdigest()


class FlowStore:
    """Atomic one-use grants scoped to this authority instance."""

    def __init__(self):
        self._lock = Lock()
        self._entries = {}

    def add(self, kind, token, data, ttl):
        with self._lock:
            now = monotonic()
            if len(self._entries) >= 4096:
                self._entries = {
                    key: pair for key, pair in self._entries.items() if pair[0] > now
                }
                if len(self._entries) >= 4096:
                    return False
            self._entries[kind, digest(token)] = now + ttl, data
            return True

    def take(self, kind, token, browser=None):
        with self._lock:
            key = kind, digest(token)
            entry = self._entries.get(key)
            if not entry:
                return None
            expires, data = entry
            if expires <= monotonic():
                del self._entries[key]
                return None
            if browser is not None and data["browser"] != browser:
                return None
            del self._entries[key]
            return data


def answer(data, status=200):
    return JSONResponse(data, status, headers=HEADERS)


def fail(error, status):
    return answer({"error": error}, status)


COOKIE = "__Host-dayguild-flow"
TTL = 900
TOKEN = r"[A-Za-z0-9_-]{43}"


def check_origin(value):
    if not re.fullmatch(r"https://[A-Za-z0-9.-]+(:[0-9]{1,5})?", value):
        raise ValueError("Invalid HTTPS origin")
    if urlsplit(value).port == 0:
        raise ValueError("Invalid HTTPS origin port")
    return value


def authorize(auth, request, page, headers):
    params = request.query_params
    state = params.get("state", "")
    challenge = params.get("code_challenge", "")
    if (
        request.method != "GET"
        or len(params.multi_items()) != 3
        or params.get("mode") not in ("signup", "login")
        or not re.fullmatch("[A-Za-z0-9_-]{32,128}", state)
        or not re.fullmatch(TOKEN, challenge)
    ):
        return fail("Invalid authorization request", 400)
    flow = secrets.token_urlsafe(32)
    browser = secrets.token_urlsafe(32)
    if not auth.flows.add(
        "guild-flow",
        flow,
        dict(
            state=state,
            challenge=challenge,
            browser=digest(browser),
            origin=auth.guild_origin,
        ),
        TTL,
    ):
        return fail("Sign-in temporarily unavailable", 503)
    mode = params["mode"]
    title = "Join Dayguild" if mode == "signup" else "Sign in to Dayguild"
    response = HTMLResponse(
        page.replace(
            "<body data-authority>",
            f'<body data-authority data-guild="{flow}" data-mode="{mode}">',
        ).replace("<title>Dayguild Accounts</title>", f"<title>{title}</title>"),
        headers=headers,
    )
    response.set_cookie(
        COOKIE, browser, secure=True, httponly=True, samesite="strict", max_age=TTL
    )
    return response


def confirm(auth, request, body):
    # /account has checked the exact Origin and JSON content type.
    flow = body.get("guild")
    if (
        not auth.guild_origin
        or not isinstance(flow, str)
        or not re.fullmatch(TOKEN, flow)
    ):
        return fail("Invalid request", 400)
    if request.headers.get("x-workspace-session") != workspace_tag(request):
        return fail("Sign in again.", 401)
    session = digest(request.cookies.get(DASHBOARD_COOKIE, ""))
    browser = digest(request.cookies.get(COOKIE, ""))
    if not request.cookies.get(DASHBOARD_COOKIE):
        return fail("Sign in again.", 401)
    row = auth.identity(session)
    if not row:
        return fail("Dayguild requires a signed-in account with a verified email.", 403)
    pending = auth.flows.take("guild-flow", flow, browser)
    if not pending or pending["origin"] != auth.guild_origin:
        return fail("Restart sign-in from Dayguild in this browser.", 400)
    code = secrets.token_urlsafe(32)
    if not auth.flows.add(
        "guild-code",
        code,
        dict(
            session=session,
            sub=row[0],
            challenge=pending["challenge"],
            origin=auth.guild_origin,
        ),
        60,
    ):
        return fail("Sign-in temporarily unavailable", 503)
    url = (
        auth.guild_origin
        + "/guild/callback?"
        + urlencode(dict(code=code, state=pending["state"]))
    )
    result = answer(dict(redirect=url))
    result.delete_cookie(COOKIE, secure=True, httponly=True, samesite="strict")
    return result


async def exchange(auth, request):
    invalid = fail("Invalid grant", 400)
    if (
        request.method != "POST"
        or request.headers.get("content-type", "").split(";")[0] != "application/json"
    ):
        return invalid
    try:
        body = await request.json()
    except (ValueError, RecursionError):
        return invalid
    if not isinstance(body, dict):
        return invalid
    code, verifier = body.get("code"), body.get("code_verifier")
    if not (
        isinstance(code, str)
        and re.fullmatch(TOKEN, code)
        and isinstance(verifier, str)
        and re.fullmatch(r"[a-zA-Z0-9._~-]{43,128}", verifier)
    ):
        return invalid
    challenge = challenge_for(verifier)
    grant = auth.flows.take("guild-code", code)
    if (
        not grant
        or grant["origin"] != auth.guild_origin
        or not hmac.compare_digest(grant["challenge"], challenge)
    ):
        return invalid
    row = auth.identity(grant["session"])
    if not row or row[0] != grant["sub"]:
        return invalid
    return answer(dict(sub=row[0], name=row[1], email=row[2]))


def challenge_for(verifier):
    return (
        base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest())
        .decode()
        .rstrip("=")
    )


def workspace_tag(request):
    return digest("workspace:" + request.cookies.get(DASHBOARD_COOKIE, ""))


@dataclass(frozen=True)
class Authority:
    guild_origin: str
    accounts_origin: str
    identity: Callable[[str], tuple[str, str, str] | None]
    revoke: Callable[[str], None]

    flows: FlowStore = field(default_factory=FlowStore, init=False, repr=False)

    def routes(self, page, headers):
        check_origin(self.guild_origin)
        check_origin(self.accounts_origin)
        if self.guild_origin.lower() == self.accounts_origin.lower():
            raise ValueError("Accounts and Dayguild require separate origins")

        async def start(request):
            return authorize(
                self,
                request,
                page,
                {
                    **headers,
                    "Cache-Control": "no-store",
                    "Referrer-Policy": "no-referrer",
                },
            )

        async def approve(request):
            if (
                request.headers.get("origin") != self.accounts_origin
                or request.headers.get("content-type", "").split(";")[0]
                != "application/json"
            ):
                return fail("Invalid request", 403)
            try:
                body = await request.json()
            except (ValueError, RecursionError):
                return fail("Invalid request", 400)
            if not isinstance(body, dict) or body.get("action") != "dayguild-confirm":
                return fail("Invalid request", 400)
            return confirm(self, request, body)

        async def redeem(request):
            return await exchange(self, request)

        async def logout(request):
            if request.headers.get("origin") != self.guild_origin:
                return fail("Invalid origin", 403)
            old = request.cookies.get(DASHBOARD_COOKIE)
            if old:
                self.revoke(digest(old))
            response = RedirectResponse(
                self.guild_origin + "/", status_code=303, headers=HEADERS
            )
            for name in (DASHBOARD_COOKIE, COOKIE):
                response.delete_cookie(
                    name, secure=True, httponly=True, samesite="strict"
                )
            return response

        return Router(
            routes=[
                Route("/dayguild/authorize", start, methods=["GET"]),
                Route("/account", approve, methods=["POST"]),
                Route("/dayguild/exchange", redeem, methods=["POST"]),
                Route("/dayguild/logout", logout, methods=["POST"]),
            ]
        )
