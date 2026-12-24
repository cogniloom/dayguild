"""Contract checks with a temporary identity provider and in-process HTTPS client."""

import re
import secrets
from urllib.parse import parse_qs, urlsplit

import pytest
from starlette.testclient import TestClient

import dayguild_accounts as accounts

APP = "https://app.example.test"
IAM = "https://accounts.example.test"
USER = ("a" * 32, "Example", "member@example.test")


@pytest.fixture
def provider(tmp_path):
    sessions = {}
    authority = accounts.Authority(
        tmp_path, APP, IAM, sessions.get, lambda key: sessions.pop(key, None)
    )
    page = "<title>Dayguild Accounts</title><body data-authority>"
    with TestClient(
        authority.routes(page, {}), base_url=IAM, follow_redirects=False
    ) as client:
        yield client, sessions


@pytest.mark.parametrize("mode", ["login", "signup"])
def test_handoff(provider, mode):
    client, sessions = provider
    verifier, state = secrets.token_urlsafe(32), secrets.token_urlsafe(32)
    response = client.get(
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

    def approve():
        return client.post("/account", json=body, headers=headers)

    assert approve().status_code == 403
    sessions[accounts.digest(raw)] = USER
    location = urlsplit(approve().json()["redirect"])
    assert location.geturl().split("?")[0] == APP + "/guild/callback"
    query = parse_qs(location.query)
    assert query["state"] == [state]
    grant = {"code": query["code"][0], "code_verifier": verifier}

    def exchange():
        return client.post("/dayguild/exchange", json=grant)

    if mode == "login":
        assert exchange().json() == dict(zip(("sub", "name", "email"), USER))
        assert exchange().status_code == 400
    assert client.post("/dayguild/logout", headers={"origin": APP}).status_code == 303
    assert not sessions
    if mode == "signup":
        assert exchange().status_code == 400
