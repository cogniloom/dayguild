"""Contract checks with a temporary identity provider and in-process HTTPS client."""

import re
import secrets
from urllib.parse import parse_qs, urlsplit

import httpx
import pytest

import dayguild_accounts as accounts

APP = "https://app.example.test"
IAM = "https://accounts.example.test"
USER = ("a" * 32, "Example", "member@example.test")


@pytest.fixture
def anyio_backend():
    return "asyncio"


@pytest.fixture
async def provider(anyio_backend):
    sessions = {}
    authority = accounts.Authority(
        APP, IAM, sessions.get, lambda key: sessions.pop(key, None)
    )
    page = "<title>Dayguild Accounts</title><body data-authority>"
    async with httpx.AsyncClient(
        transport=httpx.ASGITransport(app=authority.routes(page, {})),
        base_url=IAM,
        follow_redirects=False,
    ) as client:
        yield client, sessions


@pytest.mark.parametrize("mode", ["login", "signup"])
@pytest.mark.anyio
async def test_handoff(provider, mode):
    client, sessions = provider
    verifier, state = secrets.token_urlsafe(32), secrets.token_urlsafe(32)
    response = await client.get(
        "/dayguild/authorize",
        params=dict(
            mode=mode, state=state, code_challenge=accounts.challenge_for(verifier)
        ),
    )
    assert response.status_code == 200 and f'data-mode="{mode}"' in response.text
    flow = re.search('data-guild="([^"]+)"', response.text)[1]
    raw = secrets.token_urlsafe(32)
    client.cookies.set(accounts.DASHBOARD_COOKIE, raw, domain="accounts.example.test")
    headers = {
        "origin": IAM,
        "x-workspace-session": accounts.digest("workspace:" + raw),
    }
    body = {"action": "dayguild-confirm", "guild": flow}

    async def approve():
        return await client.post("/account", json=body, headers=headers)

    assert (await approve()).status_code == 403
    sessions[accounts.digest(raw)] = USER
    location = urlsplit((await approve()).json()["redirect"])
    assert location.geturl().split("?")[0] == APP + "/guild/callback"
    query = parse_qs(location.query)
    assert query["state"] == [state]
    grant = {"code": query["code"][0], "code_verifier": verifier}

    async def exchange():
        return await client.post("/dayguild/exchange", json=grant)

    if mode == "login":
        assert (await exchange()).json() == dict(zip(("sub", "name", "email"), USER))
        assert (await exchange()).status_code == 400
    assert (
        await client.post("/dayguild/logout", headers={"origin": APP})
    ).status_code == 303
    assert not sessions
    if mode == "signup":
        assert (await exchange()).status_code == 400


@pytest.mark.parametrize("reason", ["stale", "wrong", "browser", "origin"])
@pytest.mark.anyio
async def test_refused_flow(provider, monkeypatch, reason):
    client, sessions = provider
    now = 100
    monkeypatch.setattr(accounts, "monotonic", lambda: now)
    result = await client.get(
        "/dayguild/authorize",
        params={
            "state": secrets.token_urlsafe(32),
            "mode": "login",
            "code_challenge": secrets.token_urlsafe(32),
        },
    )
    flow = re.search('data-guild="([^"]+)"', result.text)[1]
    raw = secrets.token_urlsafe(32)
    sessions[accounts.digest(raw)] = USER
    client.cookies.set(accounts.DASHBOARD_COOKIE, raw, domain="accounts.example.test")
    if reason == "stale":
        now += accounts.TTL
    if reason == "wrong":
        flow = secrets.token_urlsafe(32)
    if reason == "browser":
        client.cookies.delete(accounts.COOKIE)
    result = await client.post(
        "/account",
        headers={
            "origin": APP if reason == "origin" else IAM,
            "x-workspace-session": accounts.digest("workspace:" + raw),
        },
        json={"action": "dayguild-confirm", "guild": flow},
    )
    assert result.status_code == (403 if reason == "origin" else 400)
    assert "redirect" not in result.json()


def test_bounded_store(monkeypatch):
    now = 0
    monkeypatch.setattr(accounts, "monotonic", lambda: now)
    store = accounts.FlowStore()
    for i in range(4096):
        assert store.add("code", str(i), {}, 60)
    assert not store.add("code", "extra", {}, 60)
    now = 60
    assert store.add("code", "extra", {}, 60)
    assert store.take("code", "1") is None
    assert accounts.FlowStore().take("code", "extra") is None


def test_single_consumer():
    from concurrent.futures import ThreadPoolExecutor

    store = accounts.FlowStore()
    store.add("code", "token", {"value": 1}, 60)
    with ThreadPoolExecutor(4) as pool:
        results = list(pool.map(lambda _: store.take("code", "token"), range(10)))
    assert results.count({"value": 1}) == 1
