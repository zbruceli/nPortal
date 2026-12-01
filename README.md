<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/nportal-logo-dark.svg">
    <img src="brand/nportal-logo.svg" alt="nPortal" height="56">
  </picture>
</h1>

**Every NKN node you run, on one page you host.**

nPortal is a small, self-hosted dashboard for NKN mainnet miners. It checks your mining nodes every couple of minutes, tracks the rewards they earn, and tells you when one goes offline or falls behind.

![nPortal](brand/social-preview.png)

- **One static binary** (about 10 MB). It contains the web UI and a pure-Go SQLite driver, so there is no CGO, no runtime to install and no separate database server.
- **Light on resources**: about 30 MB of RAM and almost no CPU. The SQLite file stays small: node history is one row per node per check (every 2 minutes by default), kept for 30 days.
- **No frontend framework or build step**: the UI is one HTML file, one JS file and one CSS file.

## Features

- **Dashboard**: NKN price, global node count, your share of the network, 30-day mining income (NKN and USD), wallet balance, a daily income chart, recent rewards, and tables of your nodes and wallets.
- **Nodes**: add, edit or remove a node by IP address or hostname (`ip` or `ip:port`, default RPC port 30003). Name and region are optional. For each node you see:
  - status (mining, syncing, waiting, generating ID, unreachable, …)
  - software version and block height, plus how far it lags the network
  - relay throughput in messages per hour, both since start and over the last hour
  - number of neighbors, uptime, and blocks proposed
  - 30-day rewards and the last reward
- **Node page**: overview details, relay-throughput and neighbor charts for 24h, 7d or 30d (offline periods are shaded), 30-day income, the node's rewards, and its live neighbor list.
- **Wallets**: add, rename or remove a beneficiary wallet. Only the public `NKN…` address is needed.
- **Wallet page**: balance, value, 30-day income, rewards broken down by node, and the full mining history with paging.
- **Alerts**: a banner for nodes that are unreachable or returning errors, and warnings for nodes that are syncing, generating an ID, behind the network, short on neighbors, or attached to a wallet whose data failed to load. A node is marked unreachable only after two checks in a row get no answer.

### How rewards are matched to nodes

Each NKN coinbase transaction records the public key of the node that mined the block. The portal reads your wallets' coinbase transactions from `openapi.nkn.org` and matches them to your nodes by each node's `publicKey` (from `getnodestate`). Nothing needs to be linked by hand: add a node and its beneficiary wallet, and the node's rewards appear.

## Data sources

| Data | Source | Refresh |
|---|---|---|
| Node status, height, version, relay count | Your node's JSON-RPC (`getnodestate`) on port 30003, spread across the interval, one retry on timeout | 2 min (`-interval`) |
| Neighbor list | `getneighbor` on your node | 10 min |
| Network height and version | NKN mainnet seed RPC nodes | 5 min |
| Wallet balance | `getbalancebyaddr` (your healthy nodes first, then seed nodes) | 10 min |
| Mining history | `openapi.nkn.org` (incremental; the first sync goes back up to one year) | 10 min |
| Global node count | nknscan.net estimate, falling back to an estimate from DHT ID density | 15 min |
| NKN price | CoinGecko | 5 min |

The portal makes outbound requests only. It needs to reach port 30003 on each node, so open that port to the machine running the portal. nknd normally exposes it already.

## Storage (SQLite)

Everything lives in one file, `<data dir>/portal.db`, in WAL mode:

| Table | Contents | Retention |
|---|---|---|
| `nodes` | your nodes (host, port, name, region) and each node's last known public key and version | permanent |
| `wallets` | your wallets | permanent |
| `rewards` | coinbase rewards per wallet, with the signer key | permanent (deleted with the wallet) |
| `node_samples` | status sample per node per check: ok, status, height, relay count, neighbors, uptime | 30 days |
| `network_samples` | network height, version, global node count and price every 5 min | 1 year |

To back up, run `sqlite3 data/portal.db ".backup backup.db"`, or copy the file while the portal is stopped. You can also inspect the data with any SQLite tool.

## Run

```bash
go build -o nportal .
```

```bash
./nportal
```

Then open http://127.0.0.1:8080.

| Flag | Env | Default | |
|---|---|---|---|
| `-listen` | `PORTAL_LISTEN` | `127.0.0.1:8080` | Use `0.0.0.0:8080` to reach it from other machines |
| `-data` | `PORTAL_DATA` | `./data` | Directory that holds `portal.db` |
| `-auth` | `PORTAL_AUTH` | (none) | `user:password` for HTTP basic auth |
| `-interval` | `PORTAL_INTERVAL` | `2m` | How often each node is checked (minimum `30s`) |

**On a server reachable from the network, always set `-auth`**, and ideally put it behind HTTPS (for example Caddy or nginx), or reach it through an SSH tunnel:

```bash
ssh -L 8080:127.0.0.1:8080 you@server
```

The portal also rejects cross-origin writes, so a malicious web page can't change your settings even when the portal runs on localhost without auth.

### Docker

The image is about 11 MB: a static binary plus CA certificates on `scratch`. It runs as a non-root user and keeps the database in the `/data` volume.

With Docker Compose (requires basic auth, since the port is published):

```bash
echo 'PORTAL_AUTH=admin:a-strong-password' > .env
```

```bash
docker compose up -d
```

Or with plain Docker:

```bash
docker build -t nportal .
```

```bash
docker run -d --name nportal --restart unless-stopped -p 8080:8080 -e PORTAL_AUTH=admin:a-strong-password -v nportal-data:/data nportal
```

The image builds for both amd64 and arm64, so it also runs on a Raspberry Pi or an ARM cloud VM. To back up, copy `portal.db` out of the volume, for example with `docker cp nportal:/data/portal.db .`. Stop the container first so the copy is consistent.

### Cross-compile

```bash
make linux-amd64
```

```bash
make linux-arm64
```

Each target builds a static binary in `dist/`. `make` alone builds for the current machine.

### systemd (Linux server)

```ini
# /etc/systemd/system/nportal.service
[Unit]
Description=nPortal
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/opt/nportal/nportal -listen 127.0.0.1:8080 -data /var/lib/nportal
Environment=PORTAL_AUTH=admin:change-me
DynamicUser=yes
StateDirectory=nportal
Restart=on-failure
MemoryMax=128M

[Install]
WantedBy=multi-user.target
```

```bash
sudo systemctl enable --now nportal
```

## Code layout

```
main.go     flags, HTTP server, static UI (embedded), basic auth, CSRF guard
store.go    SQLite schema and queries (nodes, wallets, rewards, samples)
nkn.go      NKN JSON-RPC client and external APIs (openapi, nknscan, CoinGecko)
monitor.go  background polling, node status, alert rules
api.go      JSON API used by the UI
web/        index.html, app.js, style.css, icons (no build step)
brand/      logo, colors, social preview and the script that renders the PNGs
docs/       landing page (GitHub Pages: serve from the docs/ folder)
```

Alert thresholds and polling intervals are constants at the top of `monitor.go`.

### API

`GET /api/overview` · `GET /api/nodes/{id}?range=24h|7d|30d` · `POST /api/nodes` · `PUT /api/nodes/{id}` · `DELETE /api/nodes/{id}` · `GET /api/wallets/{addr}?page=N` · `POST /api/wallets` · `PUT /api/wallets/{addr}` · `DELETE /api/wallets/{addr}` · `GET /api/network/history` · `POST /api/refresh`
