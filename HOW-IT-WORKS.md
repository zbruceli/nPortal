# How nPortal works

Implementation notes for people who want to understand, change or extend nPortal. To install and run it, see the [README](README.md).

## Data sources

nPortal only makes outbound requests. It needs to reach port 30003 (JSON-RPC) on each of your nodes.

| Data | Source | Refresh |
|---|---|---|
| Node status, height, version, relay count | Your node's JSON-RPC (`getnodestate`), spread across the interval, with one retry on timeout | 7 min (`-interval`) |
| Neighbor list | `getneighbor` on your node | 10 min |
| Network height and version | NKN mainnet seed RPC nodes | 5 min |
| Wallet balance | `getbalancebyaddr` (your healthy nodes first, then seed nodes, then nknscan.net) | 10 min |
| Mining history | `openapi.nkn.org` (incremental; the first sync goes back up to one year), falling back to nknscan.net | 10 min |
| Global node count | nknscan.net, falling back to an estimate from DHT ID density | 15 min |
| NKN price | CoinGecko | 5 min |

## How rewards are matched to nodes

Each NKN coinbase transaction records the public key of the node that mined the block. nPortal reads your wallets' coinbase transactions from `openapi.nkn.org` and matches them to your nodes by each node's `publicKey` (from `getnodestate`). Nothing needs to be linked by hand.

A wallet's new rewards are saved only when the whole fetch succeeds, so a failed fetch never leaves gaps in the history.

### When openapi.nkn.org is down

nPortal tries openapi first on every check. If it fails, the wallet's address page on nknscan.net supplies the rewards, and the signer of each block comes from the public seed nodes (`getheader`), so your own nodes get no extra load. The saved records are the same either way.

nknscan lists 25 transactions per page, and nPortal waits 5 seconds between pages. A routine check needs one page; catching up after a long outage can take a few minutes. One sync reads at most 40 pages (1,000 rewards). If that isn't enough, the wallet page says "older rewards still to load", and the rest is filled in once openapi works again.

nknscan gets part of its data from openapi, so a wide enough outage can affect both. The wallet then shows a warning and keeps its saved history.

## Node status and alerts

| Status | Meaning |
|---|---|
| Mining | `syncState` is `PERSIST_FINISHED` |
| Syncing, waiting, pruning, generating ID | The node is up but not mining yet |
| Unreachable | Two checks in a row got no answer (about 14 minutes at the default interval). After a single miss the previous status is kept, with a note. |
| Error | The node answered with an RPC error |

Warnings are also raised when a node is more than 10 blocks behind the network, has fewer than 5 neighbors, or is attached to a wallet whose data failed to load. Thresholds and polling intervals are constants at the top of `monitor.go`.

## Storage (SQLite)

Everything lives in one file, `<data dir>/portal.db`, in WAL mode. The driver is pure Go (`modernc.org/sqlite`), so no CGO is needed.

| Table | Contents | Retention |
|---|---|---|
| `nodes` | your nodes (host, port, name, region) and each node's last known public key and version | permanent |
| `wallets` | your wallets | permanent |
| `rewards` | coinbase rewards per wallet, with the signer key | permanent (deleted with the wallet) |
| `node_samples` | one sample per node per check: ok, status, height, relay count, neighbors, uptime | 30 days |
| `network_samples` | network height, version, global node count and price | 1 year |

## Security

- Optional HTTP basic auth (`-auth`), compared in constant time. nPortal logs a warning if it listens beyond localhost without it.
- Cross-origin writes are rejected: every non-GET request must come from the same origin, and POST/PUT/PATCH must be JSON. A malicious page can't change your settings even when nPortal runs on localhost without auth.
- A strict Content Security Policy with no inline scripts.

## Code layout

```
main.go     flags, HTTP server, embedded static UI, basic auth, CSRF guard
store.go    SQLite schema and queries
nkn.go      NKN JSON-RPC client and external APIs (openapi, CoinGecko)
nknscan.go  backup source for wallet balance and rewards
monitor.go  background polling, node status, alert rules
api.go      JSON API used by the UI
web/        index.html, app.js, style.css, icons (no build step)
brand/      logo, colors, social preview, README screenshots
docs/       landing page (GitHub Pages, served from docs/)
```

The UI is plain JavaScript: a hash router, inline SVG charts and no dependencies. `web/theme.js` runs before the page draws and sets `data-theme` on `<html>` from the saved choice (Auto, Light or Dark, kept in the browser's local storage). Colors are CSS variables in `style.css`, with one dark block for "Dark" and an identical one for "Auto" on a dark system. Static files are embedded in the binary and served with content-hash cache busting.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/overview` | Everything the dashboard shows |
| POST | `/api/refresh` | Check all nodes and wallets now |
| GET | `/api/network/history` | Daily network snapshots (90 days) |
| POST | `/api/nodes` | Add a node: `{"host", "name", "region"}` |
| GET | `/api/nodes/{id}?range=24h\|7d\|30d` | Node details, history, neighbors and rewards |
| PUT, DELETE | `/api/nodes/{id}` | Edit or remove a node |
| POST | `/api/wallets` | Add a wallet: `{"address", "name"}` |
| GET | `/api/wallets/{addr}?page=N` | Wallet details and a page of 20 rewards |
| PUT, DELETE | `/api/wallets/{addr}` | Rename or remove a wallet |

## Screenshots and brand assets

The README screenshots come from the real UI fed with invented data (`brand/screenshots/mock.js`). After a UI change, re-render them with:

```bash
./brand/screenshots/render.sh
```

Run `./brand/screenshots/render.sh serve` to browse the demo instead. Logos and icons are covered in [brand/README.md](brand/README.md).
