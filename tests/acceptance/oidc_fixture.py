"""隔離驗收用的 OIDC 提供者。在回環介面簽發短效測試碼及 RS256 ID Token。"""

import base64
import hashlib
import json
import secrets
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import parse_qs, urlencode, urlsplit

from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.asymmetric import padding, rsa

ISSUER = "http://127.0.0.1:9876"
CLIENT = "semnexus-test"
CALLBACK = "http://localhost/api/v1/auth/oidc/callback"
KEY = rsa.generate_private_key(public_exponent=65537, key_size=2048)
CODES: dict[str, dict] = {}


def b64(value: bytes) -> str:
    """編碼 JWT 片段與 PKCE 雜湊，使用不含填補字元的 base64url。"""
    return base64.urlsafe_b64encode(value).decode().rstrip("=")


def parameters(query: str) -> dict[str, str]:
    """將測試請求的表單或網址查詢解析為單值欄位。"""
    return {key: values[0] for key, values in parse_qs(query).items()}


class Provider(BaseHTTPRequestHandler):
    """模擬 discovery、JWKS、授權與 token 端點。所有狀態只存在單次驗收進程。"""

    def log_message(self, *args):
        """測試輸出只保留驗收結果，避免將一次性授權憑據寫進日誌。"""

    def reply(self, data: dict, status: int = 200):
        """依 OAuth 端點慣例輸出 JSON，讓真實客戶端能解析錯誤與 Token。"""
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(json.dumps(data).encode())

    def do_GET(self):
        """提供探索與簽章公鑰，並以簽發單次 code 模擬已登入公司帳號的瀏覽器。"""
        url = urlsplit(self.path)
        if url.path == "/.well-known/openid-configuration":
            return self.reply({
                "issuer": ISSUER, "authorization_endpoint": ISSUER + "/authorize",
                "token_endpoint": ISSUER + "/token", "jwks_uri": ISSUER + "/keys",
                "id_token_signing_alg_values_supported": ["RS256"],
            })
        if url.path == "/keys":
            numbers = KEY.public_key().public_numbers()
            return self.reply({"keys": [{"kty": "RSA", "kid": "test", "alg": "RS256",
                                         "e": b64(numbers.e.to_bytes(3)), "n": b64(numbers.n.to_bytes(256))}]})
        p = parameters(url.query)
        if (url.path != "/authorize" or p.get("client_id") != CLIENT
                or p.get("redirect_uri") != CALLBACK or p.get("response_type") != "code"
                or p.get("code_challenge_method") != "S256" or "openid" not in p.get("scope", "").split()):
            return self.reply({"error": "invalid_request"}, 400)
        code = secrets.token_urlsafe(32)
        CODES[code] = p
        self.send_response(302)
        self.send_header("Location", CALLBACK + "?" + urlencode({"code": code, "state": p["state"]}))
        self.end_headers()

    def do_POST(self):
        """僅在 client 認證和 PKCE 驗證成功後產生對應本次登入 nonce 的簽章 Token。"""
        p = parameters(self.rfile.read(int(self.headers["Content-Length"])).decode())
        flow = CODES.pop(p.get("code", ""), {})
        basic = "Basic " + base64.b64encode(b"semnexus-test:test-client-secret").decode()
        challenge = b64(hashlib.sha256(p.get("code_verifier", "").encode()).digest())
        if (self.path != "/token" or p.get("redirect_uri") != CALLBACK
                or self.headers.get("Authorization") != basic or flow.get("code_challenge") != challenge):
            return self.reply({"error": "invalid_grant"}, 400)
        now = int(time.time())
        claims = {"iss": ISSUER, "sub": "test-employee-17", "aud": CLIENT, "exp": now + 300,
                  "iat": now, "nonce": flow["nonce"], "name": "admin", "email": "admin@example.test"}
        # 測試不同租戶、錯誤 audience、過期與 nonce 時沿用同一標準簽章流程。
        changes = {"issuer": {"iss": ISSUER + "/other"}, "audience": {"aud": "other"},
                   "expired": {"exp": now - 3600}, "nonce": {"nonce": "other"}}
        claims.update(changes.get(flow.get("fixture_case"), {}))
        header = b64(json.dumps({"alg": "RS256", "kid": "test"}).encode())
        payload = header + "." + b64(json.dumps(claims).encode())
        signature = KEY.sign(payload.encode(), padding.PKCS1v15(), hashes.SHA256())
        if flow.get("fixture_case") == "signature":
            signature = bytes([signature[0] ^ 1]) + signature[1:]
        self.reply({"access_token": secrets.token_urlsafe(), "token_type": "Bearer",
                    "id_token": payload + "." + b64(signature)})


if __name__ == "__main__":
    HTTPServer(("127.0.0.1", 9876), Provider).serve_forever()
