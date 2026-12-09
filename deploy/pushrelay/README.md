# Running a push relay

The push relay ([docs/PUSH.md, "The relay"](../../docs/PUSH.md#the-relay)) sends Apple's pushes for every hub that
serves an app, with the APNs key of the developer team that signs the app. Apple delivers a team's pushes only to that
team's apps, so only the team that ships an app runs a relay for it; a hub operator needs none and sets
`FH_PUSH_RELAY` to the team's relay.

It runs as its own compose project: the relay and a Cloudflare tunnel, no published port, the server's address hidden
behind Cloudflare. It holds the APNs key and nothing else: no hub data, nothing written to disk, restarts independent
of any hub.

Below, `push.example.com` stands for the relay's host name and `/opt/pushrelay` for its folder.

## 1. The source

```sh
sudo git clone https://github.com/devXpro/family-hub /opt/pushrelay/src
cd /opt/pushrelay/src && sudo git checkout v<release>     # the hub release to run the relay from
cd deploy/pushrelay
```

Everything below happens in `deploy/pushrelay`. `.env`, `secrets/` and `tunnel/` are the operator's own files and are
ignored by git.

## 2. The APNs key

In the developer portal (Certificates, Identifiers & Profiles → Keys), make a key with Apple Push Notifications
service enabled and download its `.p8` once. Note its key id and the team id (10 characters each).

```sh
sudo install -d -o 10100 -g 10100 -m 0500 secrets
sudo install -o 10100 -g 10100 -m 0400 /path/to/AuthKey_ABCDE12345.p8 secrets/apns.p8
cp .env.example .env      # then set PUSHRELAY_APNS_KEY_ID and PUSHRELAY_APNS_TEAM_ID
```

The relay runs as user 10100 and refuses to start unless the key belongs to that user, is a regular file of mode 0400
or 0600, and holds an ECDSA P-256 key. Its content is never logged. Keep a copy of the `.p8` in a password manager:
Apple does not hand it out again.

A key limited to one environment (the portal's "Production" or "Sandbox") serves that one only. Set
`PUSHRELAY_ENVS` to what the key serves (default `production`, the App Store's and TestFlight's): pushes to another
environment are refused with 403 `env` before they reach Apple, and hubs refuse to register devices of it.

## 3. The tunnel

A locally-managed tunnel: its credentials file lives here, and Cloudflare routes the host name to it. Run the first
three commands on any machine with [`cloudflared`](https://developers.cloudflare.com/cloudflare-one/connections/connect-networks/downloads/)
installed and the domain's zone in your Cloudflare account:

```sh
cloudflared tunnel login                                   # opens a browser; writes ~/.cloudflared/cert.pem
cloudflared tunnel create pushrelay                        # prints the tunnel's id; writes ~/.cloudflared/<id>.json
cloudflared tunnel route dns pushrelay push.example.com    # a proxied CNAME to <id>.cfargotunnel.com
```

Then, on the server, in `deploy/pushrelay`:

```sh
sudo install -d -o 10101 -g 10101 -m 0500 tunnel
sudo install -o 10101 -g 10101 -m 0400 /path/to/<id>.json tunnel/credentials.json
```

and `tunnel/config.yml` (owner 10101, mode 0400). cloudflared runs as user 10101, apart from the relay's 10100: it
reads the tunnel's files and nothing of the APNs key.

```yaml
tunnel: <id>
credentials-file: /etc/cloudflared/credentials.json
ingress:
  - hostname: push.example.com
    service: http://relay:8080
  - service: http_status:404
```

`cert.pem` manages every tunnel of the account: it is not needed on the server, so keep it off it.

Hubs call the relay from servers, not browsers: leave Bot Fight Mode and challenge pages off for this host name, or
their requests never reach it.

## 4. Start

```sh
sudo docker compose up -d --build
```

## 5. Checks after start

```sh
sudo docker compose ps                         # relay healthy, cloudflared up
sudo docker compose logs relay | tail -n 5     # "push relay serving" with the key id and the topics
sudo docker compose logs cloudflared | grep -i "registered tunnel connection"
curl -s https://push.example.com/healthz       # ok
curl -s https://push.example.com/v1/info       # {"version":"…","topics":[…],"envs":["production"]}
curl -s -X POST https://push.example.com/v1/send   # 401 {"error":"unauthorized",…}: the route works, nothing sent
```

The first real push proves the key: a hub's test call (`POST /api/me/devices/{device}/test`) rings, and the relay's
log has a line `push` with `status` 200. A line `Apple refuses the relay's key` (the hub sees 502 `refused`) is Apple
refusing the key for every push (`InvalidProviderToken`, `MissingProviderToken`, `BadCertificate`, or
`ExpiredProviderToken` with a fresh token): the key, its id, the team id or the relay's clock is wrong. A line
`Apple refuses the relay's key for this environment` (the hub sees 403 `env`) is only a push to an environment the key
does not serve; anyone can cause it, and it says nothing about the key unless `PUSHRELAY_ENVS` lists that
environment.

## Operating it

- **Logs**: one line per push with the time, the first 8 bytes of the SHA-256 of the hub's key (`hub`) and of the
  device token (`token`), the topic, the push type, the environment and Apple's status and reason. Never a payload or
  a whole token.
- **Update**: `git pull` (or check out the new release), set `PUSHRELAY_VERSION`, then `sudo docker compose up -d
  --build`. Hubs retry what a restart interrupts.
- **A new key**: put it in `secrets/apns.p8` as above, change `PUSHRELAY_APNS_KEY_ID`, `sudo docker compose up -d`.
  Revoke the old key in the portal after that.
- **Limits** ([docs/PUSH.md, "Limits"](../../docs/PUSH.md#limits)): 429 `rate_limited` with `Retry-After`. Its
  tables are capped, so a flood is refused instead of filling the relay's memory; while one is full, new addresses,
  hubs or devices get 429 for up to a minute. A line `an address blocked for an hour` or `a hub blocked for an hour`
  means that most of its pushes named device tokens Apple does not know (`BadDeviceToken`). A rate-limiting rule on
  `/v1/send` in Cloudflare, well above one request a second per IP, keeps the bulk of a flood away from the relay.
- **Subnet**: the relay trusts `CF-Connecting-IP` only from its own Docker network, `PUSHRELAY_SUBNET`
  (10.229.0.0/24 by default). Change it in `.env` only if it collides with another network on the host.
