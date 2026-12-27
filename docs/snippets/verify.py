"""Verify the Family Hub identity headers in a Python module (docs/CONTRACT.md, "Identity" and "App API").

Self-test against the Go-signed test vectors next to this file, in a throwaway virtual environment:

    python3 -m venv /tmp/fh-verify-venv
    /tmp/fh-verify-venv/bin/pip install 'pyjwt>=2.8' 'cryptography>=42'
    /tmp/fh-verify-venv/bin/python verify.py vector.json

In a module: build one Verifier at start with Verifier.from_env() and call verify() on every request except the
health check and the public sub-path, with the X-Hub-Identity header, the request's method, its raw target (path and
query exactly as on the request line), its raw body and the scope of the endpoint ("mcp", "status", "setup",
"delete", "app", "outbox", "requests" or "live"). Below <http.api>/public/ call verify_public() with the X-Hub-Public header instead:
that token names nobody, so authorize such a request by what it carries (e.g. a capability). Answer IdentityError
with 401 and an empty body. Take the account only from claims["acc"], and the native app of scope "app" from
claims["app"]. Never authorize on the Mcp-Method, Mcp-Name or Mcp-Param-* headers: the identity covers the body, not
them.
"""

import base64
import hashlib
import json
import os
import sys
import tempfile
import threading
import time

import jwt  # PyJWT, with the cryptography package for EdDSA

TTL, SKEW, REPLAY_WINDOW, MAX_TOKEN = 60, 5, 120, 8 << 10
STRING_CLAIMS = ("iss", "aud", "sub", "acc", "name", "role", "clt", "scp", "app", "jti", "htm", "htu", "bh")


class IdentityError(Exception):
    """The request carries no valid identity. The message is for logs at DEBUG only, never for the answer."""


def body_hash(body: bytes) -> str:
    return base64.urlsafe_b64encode(hashlib.sha256(body).digest()).rstrip(b"=").decode()


class Verifier:
    def __init__(self, jwks_file: str, issuer: str, module_id: str, now=time.time):
        self._jwks_file, self._issuer, self._module_id, self._now = jwks_file, issuer, module_id, now
        self._lock = threading.Lock()
        self._keys, self._stamp, self._loaded_at = {}, None, 0.0
        self._seen = {}
        with self._lock:
            self._reload(force=True)

    @classmethod
    def from_env(cls) -> "Verifier":
        return cls(os.environ["HUB_JWKS_FILE"], os.environ["HUB_ISSUER"], os.environ["HUB_MODULE_ID"])

    def _reload(self, force: bool) -> None:
        st = os.stat(self._jwks_file)
        stamp = (st.st_mtime_ns, st.st_size)
        if not force and stamp == self._stamp:
            return
        with open(self._jwks_file, encoding="utf-8") as f:
            doc = json.load(f)
        keys = {}
        for k in doc.get("keys", []):
            if (k.get("kty"), k.get("crv")) != ("OKP", "Ed25519") or not k.get("kid"):
                continue
            if k.get("use", "sig") != "sig" or k.get("alg", "EdDSA") != "EdDSA":
                continue
            try:
                keys[k["kid"]] = jwt.PyJWK(k, algorithm="EdDSA").key
            except jwt.PyJWTError:
                continue  # one broken key (e.g. a half-written file) must not take the others down
        if not keys:
            raise IdentityError("jwks: no Ed25519 signing key")
        self._keys, self._stamp, self._loaded_at = keys, stamp, self._now()

    def _key(self, kid):
        with self._lock:
            try:
                self._reload(force=False)
            except (OSError, ValueError, IdentityError, jwt.PyJWTError):
                pass  # keep the last good keys while the file is being replaced
            if kid not in self._keys and self._now() - self._loaded_at >= 1:
                try:
                    self._reload(force=True)
                except (OSError, ValueError, IdentityError, jwt.PyJWTError):
                    pass
            if kid not in self._keys:
                raise IdentityError("unknown kid")
            return self._keys[kid]

    def verify(self, token: str, method: str, target: str, body: bytes, scope: str) -> dict:
        """Checks X-Hub-Identity for an endpoint of scope. The claims name the person (sub), the family (acc) and,
        for scope "app", the native app (app). A token of scope "outbox" or "requests" is the hub's own and names
        nobody."""
        if not scope or scope == "public":
            raise IdentityError("the public scope is only accepted in X-Hub-Public")

        def check(c: dict) -> None:
            if c.get("scp") != scope:
                raise IdentityError("scope does not fit the endpoint")
            if scope in ("outbox", "requests"):
                # The outbox and the request channel are about the module as a whole: the hub's token names nobody.
                if c.get("clt") != "hub":
                    raise IdentityError("clt does not fit the scope")
                if any(c.get(k) for k in ("acc", "sub", "name", "role", "app")):
                    raise IdentityError("this token names no account, person or app")
                return
            if not c.get("acc") or not c.get("sub"):
                raise IdentityError("no acc or sub")
            if (c.get("scp") == "app") != (c.get("clt") == "app"):
                raise IdentityError("clt does not fit the scope")
            if (c.get("clt") == "app") != bool(c.get("app")):
                raise IdentityError("app is set without clt app, or missing with it")

        return self._verify(token, method, target, body, check)

    def verify_public(self, token: str, method: str, target: str, body: bytes) -> dict:
        """Checks X-Hub-Public on the public sub-path of the app API: a token of the hub (clt hub, scp public) for
        this very request, naming no person, family or app."""

        def check(c: dict) -> None:
            if c.get("scp") != "public" or c.get("clt") != "hub":
                raise IdentityError("not a public token of the hub")
            if c.get("sub") or c.get("acc") or c.get("app"):
                raise IdentityError("a public token names no person, account or app")

        return self._verify(token, method, target, body, check)

    def _verify(self, token: str, method: str, target: str, body: bytes, check) -> dict:
        if not token or len(token) > MAX_TOKEN:
            raise IdentityError("no identity header")
        try:
            header = jwt.get_unverified_header(token)
        except jwt.PyJWTError as e:
            raise IdentityError(f"header: {e}") from None
        if header.get("alg") != "EdDSA" or header.get("typ", "JWT") != "JWT" or "crit" in header:
            raise IdentityError("bad header")
        key = self._key(header.get("kid"))
        try:
            # PyJWT checks the signature, iss and aud; the time rules of the contract are checked below.
            c = jwt.decode(token, key, algorithms=["EdDSA"], audience=self._module_id, issuer=self._issuer,
                           options={"verify_exp": False, "verify_iat": False, "verify_nbf": False,
                                    "require": ["iss", "aud", "iat", "exp", "jti"]})
        except jwt.PyJWTError as e:
            raise IdentityError(str(e)) from None
        if not isinstance(c.get("aud"), str):
            raise IdentityError("aud must be one string, the module id")  # PyJWT would also accept a list
        if any(k in c and not isinstance(c[k], str) for k in STRING_CLAIMS):
            raise IdentityError("a claim that must be a string is not")  # the Go verifier refuses these too

        now = int(self._now())
        iat, exp = c.get("iat"), c.get("exp")
        if not isinstance(iat, int) or not isinstance(exp, int) or not 0 <= exp - iat <= TTL:
            raise IdentityError("exp - iat is not 0-60 s")
        if now < iat - SKEW or now > exp + SKEW:
            raise IdentityError("expired or not yet valid")
        if not c["jti"] or len(c["jti"]) > 128:
            raise IdentityError("bad jti")
        if c.get("htm") != method or c.get("htu") != target:
            raise IdentityError("htm or htu does not match the request")
        if c.get("bh") != body_hash(body):
            raise IdentityError("bh does not match the body")
        check(c)
        with self._lock:
            self._seen = {j: t for j, t in self._seen.items() if now - t <= REPLAY_WINDOW}
            if c["jti"] in self._seen:
                raise IdentityError("replayed jti")
            self._seen[c["jti"]] = now
        return c


def _selftest(path: str) -> None:
    with open(path, encoding="utf-8") as f:
        v = json.load(f)
    with tempfile.TemporaryDirectory() as d:
        jwks = os.path.join(d, "identity.jwks")
        with open(jwks, "w", encoding="utf-8") as f:
            json.dump(v["jwks"], f)

        def at(t, module_id=v["module_id"]):
            return Verifier(jwks, v["issuer"], module_id, now=lambda: t)

        args = (v["token"], v["method"], v["target"], v["body"].encode(), v["scope"])
        ver = at(v["now"])
        claims = ver.verify(*args)
        assert claims["acc"] == "acc_1", claims
        expect_refusal(lambda: ver.verify(*args), "a replay")

        cases = {
            "another body": (v["token"], v["method"], v["target"], b"{}", v["scope"]),
            "another target": (v["token"], v["method"], "/mcp", v["body"].encode(), v["scope"]),
            "another scope": (v["token"], v["method"], v["target"], v["body"].encode(), "status"),
        }
        for name, case in cases.items():
            fresh = at(v["now"])
            expect_refusal(lambda: fresh.verify(*case), name)
        late = at(v["now"] + 3600)
        expect_refusal(lambda: late.verify(*args), "an expired token")
        tok = v["token"]
        forged = tok[:-6] + ("AAAAAA" if not tok.endswith("AAAAAA") else "BBBBBB")
        fresh = at(v["now"])
        expect_refusal(lambda: fresh.verify(forged, *args[1:]), "a forged signature")
        other = at(v["now"], "other")
        expect_refusal(lambda: other.verify(*args), "another audience")

        app = v["app"]
        app_claims = at(v["now"]).verify(app["token"], app["method"], app["target"], app["body"].encode(),
                                         app["scope"])
        assert app_claims["app"] == "desk", app_claims
        pub = v["public"]
        pub_args = (pub["token"], pub["method"], pub["target"], pub["body"].encode())
        pub_claims = at(v["now"]).verify_public(*pub_args)
        assert not (pub_claims.get("sub") or pub_claims.get("acc") or pub_claims.get("app")), pub_claims
        box = v["outbox"]
        box_claims = at(v["now"]).verify(box["token"], box["method"], box["target"], box["body"].encode(),
                                         box["scope"])
        assert box_claims["clt"] == "hub" and not any(
            box_claims.get(k) for k in ("sub", "acc", "name", "role", "app")), box_claims
        req = v["requests"]
        req_claims = at(v["now"]).verify(req["token"], req["method"], req["target"], req["body"].encode(),
                                         req["scope"])
        assert req_claims["scp"] == "requests" and not any(
            req_claims.get(k) for k in ("sub", "acc", "name", "role", "app")), req_claims
        live = v["live"]
        live_claims = at(v["now"]).verify(live["token"], live["method"], live["target"], live["body"].encode(),
                                          live["scope"])
        assert live_claims["scp"] == "live" and live_claims["acc"] == "acc_1", live_claims
        for case in v["refusals"]:
            fresh = at(v["now"])
            case_args = (case["token"], case["method"], case["target"], case["body"].encode())
            if case.get("header") == "public":
                expect_refusal(lambda: fresh.verify_public(*case_args), case["name"])
            else:
                expect_refusal(lambda: fresh.verify(*case_args, case["scope"]), case["name"])
    print("ok: verified", json.dumps(claims, sort_keys=True))


def expect_refusal(fn, what: str) -> None:
    try:
        fn()
    except IdentityError:
        return
    raise AssertionError(f"{what} was accepted")


if __name__ == "__main__":
    _selftest(sys.argv[1] if len(sys.argv) > 1 else os.path.join(os.path.dirname(__file__), "vector.json"))
