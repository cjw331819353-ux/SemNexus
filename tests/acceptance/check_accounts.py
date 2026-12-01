"""從真正的 web nginx 進入兩層代理，驗收本地帳號、角色、單次邀請與 OIDC。"""

import secrets
import sys
from urllib.parse import urlsplit

import httpx
import psycopg

BASE = "http://localhost/api/v1/"
HEADERS = {"X-SemNexus-Client": "console"}
DB = "postgres://semnexus:semnexus@postgres:5432/semnexus"


def browser() -> httpx.Client:
    """每個測試瀏覽器有獨立的 Cookie jar，經管理端公開網址訪問服務。"""
    return httpx.Client(base_url=BASE, headers=HEADERS, timeout=15)


def expect(response: httpx.Response, status: int = 200) -> httpx.Response:
    """回報不含查詢憑據的路徑與失敗狀態，避免記錄授權碼。"""
    assert response.status_code == status, (response.request.method, response.request.url.path,
                                            response.status_code, response.reason_phrase)
    return response


def signed(client: httpx.Client, result: httpx.Response) -> dict:
    """仿照管理端取得 session，送回 CSRF 標頭並檢查 HttpOnly Cookie。"""
    session = expect(result).json()
    assert session["user"] and session["csrf_token"] and session["sso_enabled"]
    assert "HttpOnly" in result.headers["set-cookie"] and "SameSite=Lax" in result.headers["set-cookie"]
    client.headers["X-CSRF-Token"] = session["csrf_token"]
    return session["user"]


def activate(client: httpx.Client, link: str, password: str) -> httpx.Response:
    """從交給使用者的片段取出一次性憑據，透過 POST 設定密碼。"""
    return client.post("auth/activate", json={"token": urlsplit(link).fragment, "password": password})


def local_checks(admin: httpx.Client, invite: str) -> None:
    """驗證帳號啟用、密碼、角色、跨服務 CSRF、停用、登出、逾期與重設。"""
    admin_password = secrets.token_urlsafe(24)
    assert signed(admin, activate(admin, invite, admin_password))["username"] == "admin"
    expect(activate(browser(), invite, admin_password), 422)
    expect(admin.get("auth/accounts"))
    expect(httpx.post(BASE + "auth/login", json={"username": "admin", "password": admin_password}), 403)
    expect(httpx.get(BASE + "auth/accounts", headers={"X-API-Key": "dev-admin-key"}), 401)
    for path in ("domains", "datasources"):
        expect(httpx.get(BASE + path, headers={"X-API-Key": "dev-reader-key"}))
        expect(admin.get(path, headers={"X-API-Key": "invalid"}), 401)
        expect(httpx.get(BASE + path), 401)
    link = expect(admin.post("auth/accounts", json={"username": "Analyst", "role": "reader"}), 201).json()["url"]
    member = browser()
    password = secrets.token_urlsafe(24)
    me = signed(member, activate(member, link, password))
    assert me["username"] == "analyst" and me["role"] == "reader"
    for path, backend in (("domains", "go"), ("datasources", "python")):
        assert expect(member.get(path)).headers["X-SemNexus-Backend"] == backend
        expect(member.post(path, json={}, headers={"X-CSRF-Token": ""}), 403)
    expect(member.post("domains", json={"code": "trial", "name": "驗收"}), 403)
    expect(member.post("datasources/missing:test"), 403)
    account_path = "auth/accounts/" + me["id"]
    expect(admin.patch(account_path, json={"role": "admin"}))
    expect(member.post("domains", json={"code": "trial", "name": "驗收"}), 201)
    expect(member.post("datasources/missing:test"), 404)
    expect(member.get("auth/accounts"))
    expect(admin.patch(account_path, json={"enabled": False}))
    for path in ("domains", "datasources"):
        expect(member.get(path), 401)
    expect(member.post("auth/login", json={"username": "analyst", "password": password}), 401)
    expect(admin.patch(account_path, json={"enabled": True, "role": "reader"}))
    expect(member.get("domains"), 401)
    signed(member, member.post("auth/login", json={"username": "ANALYST", "password": password}))
    old = member.cookies.get("semnexus_session")
    expect(member.post("auth/logout"), 204)
    for path in ("domains", "datasources"):
        expect(httpx.get(BASE + path, cookies={"semnexus_session": old}), 401)
    for _ in range(5):
        expect(member.post("auth/login", json={"username": "analyst", "password": "wrong"}), 401)
    expect(member.post("auth/login", json={"username": "analyst", "password": password}), 401)
    stale = expect(admin.post(account_path + "/invitation")).json()["url"]
    current = expect(admin.post(account_path + "/invitation")).json()["url"]
    expect(activate(member, stale, password), 422)
    signed(member, activate(member, current, secrets.token_urlsafe(24)))
    expect(browser().post("auth/login", json={"username": "analyst", "password": password}), 401)
    with psycopg.connect(DB) as db:
        db.execute("UPDATE console_sessions SET expires_at=now() WHERE account_id=%s", [me["id"]])
    for path in ("domains", "datasources"):
        expect(member.get(path), 401)


def authorize(client: httpx.Client, case: str = "", path: str = "/datasources") -> str:
    """走實際 discovery 和授權端點，保留瀏覽器的 state Cookie 及 IdP 回呼。"""
    url = expect(client.post("auth/oidc/start", json={"return_path": path})).json()["url"]
    auth = expect(client.get(url + ("&fixture_case=" + case if case else "")), 302)
    return auth.headers["location"]


def oidc_checks(admin: httpx.Client) -> None:
    """驗證 PKCE 與回呼、不同瀏覽器、Token 聲明、重複登入、身分隔離與角色持久化。"""
    sso = browser()
    callback = authorize(sso)
    assert expect(browser().get(callback), 303).headers["location"].endswith("/login?sso=failed")
    assert expect(sso.get(callback), 303).headers["location"] == "http://localhost/datasources"
    session = expect(sso.get("auth/session")).json()
    user = session["user"]
    assert user["display_name"] == "admin" and user["username"] is None and user["role"] == "reader"
    assert user["subject"] == "test-employee-17" and user["issuer"] == "http://127.0.0.1:9876"
    sso.headers["X-CSRF-Token"] = session["csrf_token"]
    expect(sso.get("domains"))
    expect(sso.get("datasources"))
    expect(sso.get("auth/accounts"), 403)
    expect(sso.post("auth/logout"), 204)
    assert expect(sso.get(callback), 303).headers["location"].endswith("/login?sso=failed")
    for case in ("issuer", "audience", "expired", "nonce", "signature"):
        assert expect(sso.get(authorize(sso, case)), 303).headers["location"].endswith("/login?sso=failed")
        assert expect(sso.get("auth/session")).json()["user"] is None
    path = "auth/accounts/" + user["id"]
    expect(admin.patch(path, json={"role": "writer"}))
    assert expect(sso.get(authorize(sso, path="//example.test")), 303).headers["location"] == "http://localhost/"
    same = expect(sso.get("auth/session")).json()["user"]
    assert same["id"] == user["id"] and same["role"] == "writer"
    expect(admin.post(path + "/invitation"), 409)
    expect(admin.patch(path, json={"enabled": False}))
    assert expect(sso.get(authorize(sso)), 303).headers["location"].endswith("/login?sso=failed")
    expect(sso.get("datasources"), 401)


if __name__ == "__main__":
    with browser() as administrator:
        link = sys.stdin.readline().strip()
        if sys.argv[1:] == ["--recover"]:
            assert signed(administrator, activate(administrator, link, secrets.token_urlsafe(24)))["role"] == "admin"
            print("PASS operator recovery for an established local administrator")
            sys.exit(0)
        local_checks(administrator, link)
        print("PASS local accounts, session lifecycle, roles, CSRF and API clients", flush=True)
        oidc_checks(administrator)
        print("PASS OIDC discovery, PKCE, callback, ID Token validation and identity binding")
