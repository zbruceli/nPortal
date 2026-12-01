<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="brand/nportal-logo-dark.svg">
    <img src="brand/nportal-logo.svg" alt="nPortal" height="56">
  </picture>
</h1>

**Every NKN node you run, on one page you host.**

nPortal is a small, self-hosted dashboard for NKN mainnet miners. It checks your nodes every few minutes, tracks the rewards they earn, and tells you when one goes offline or falls behind.

<picture><source media="(prefers-color-scheme: dark)" srcset="brand/screenshots/dashboard-dark.png"><img src="brand/screenshots/dashboard-light.png" alt="nPortal dashboard"></picture>

## Features

- **Dashboard**: NKN price, global node count, your share of the network, 30-day income, wallet balances, and alerts for nodes that need attention.
- **Nodes**: add nodes by IP address, with an optional name and region. See each node's status, software version, block height, relay throughput, neighbors, uptime and rewards.
- **Wallets**: add your payout wallets by public address to see balances and full mining history. Rewards are matched to the node that mined them automatically.
- **Light and dark themes**: follows your system by default, or pick one with the switch in the header.
- **Small**: one ~10 MB binary with the UI and SQLite built in. It uses about 30 MB of RAM and works on a laptop, a Raspberry Pi or a cloud server.

<table>
  <tr><th>Node details</th><th>Wallet details</th><th>On a phone</th></tr>
  <tr>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="brand/screenshots/node-dark.png"><img src="brand/screenshots/node-light.png" alt="Node page"></picture></td>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="brand/screenshots/wallet-dark.png"><img src="brand/screenshots/wallet-light.png" alt="Wallet page"></picture></td>
    <td><picture><source media="(prefers-color-scheme: dark)" srcset="brand/screenshots/phone-dark.png"><img src="brand/screenshots/phone-light.png" alt="Phone view"></picture></td>
  </tr>
</table>

<sub>Screenshots use invented demo data.</sub>

## Install and run

nPortal needs to reach port 30003 on each node, which nknd opens by default.

### Docker Compose (recommended)

```bash
git clone https://github.com/zbruceli/nPortal.git
```

```bash
cd nPortal
```

Choose a username and password for the portal:

```bash
echo 'PORTAL_AUTH=admin:a-strong-password' > .env
```

```bash
docker compose up -d
```

Open `http://<your-machine>:8080` and sign in. To use another port, add `PORTAL_PORT=8090` to `.env`.

### Docker

```bash
docker build -t nportal .
```

```bash
docker run -d --name nportal --restart unless-stopped -p 8080:8080 -e PORTAL_AUTH=admin:a-strong-password -v nportal-data:/data nportal
```

### From source

Requires Go 1.26 or newer.

```bash
go build -o nportal .
```

```bash
./nportal
```

Open http://127.0.0.1:8080. To build for a server, run `make linux-amd64` or `make linux-arm64`; the binary lands in `dist/`.

## First steps

1. Click **Add Node** and paste one or more node IPs (`ip` or `ip:port`).
2. Click **Add Wallet** and paste your beneficiary address (`NKN…`). Only the public address is needed.

The first wallet sync loads up to a year of rewards, which can take a minute.

## Configuration

| Flag | Environment | Default | |
|---|---|---|---|
| `-listen` | `PORTAL_LISTEN` | `127.0.0.1:8080` | Use `0.0.0.0:8080` to allow other machines |
| `-data` | `PORTAL_DATA` | `./data` | Folder that holds `portal.db` |
| `-auth` | `PORTAL_AUTH` | none | `user:password` for basic auth |
| `-interval` | `PORTAL_INTERVAL` | `7m` | How often each node is checked (minimum `30s`). Shorter catches outages sooner but puts more load on your nodes. |

**If nPortal is reachable from a network, always set a password.** For access over the internet, put it behind HTTPS (for example Caddy or nginx) or use an SSH tunnel:

```bash
ssh -L 8080:127.0.0.1:8080 you@server
```

## Run as a service (systemd)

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

## Back up

All data is in one SQLite file, `portal.db`.

```bash
sqlite3 data/portal.db ".backup backup.db"
```

With Docker Compose, stop nPortal so the copy is consistent, then copy the file out:

```bash
docker compose stop
```

```bash
docker cp "$(docker compose ps -aq nportal)":/data/portal.db .
```

With plain Docker, use `docker stop nportal` and `docker cp nportal:/data/portal.db .` instead.

## Learn more

[HOW-IT-WORKS.md](HOW-IT-WORKS.md) covers data sources, reward matching, alert rules, storage, security, the code layout and the API.
