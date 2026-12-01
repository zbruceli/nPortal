// Demo data for README screenshots. Loaded before theme.js and app.js by brand/screenshots/render.sh;
// it replaces fetch('/api/...') with invented data. Nothing here is real: IPs are from the
// documentation ranges (RFC 5737), and keys, addresses and amounts are random.
'use strict';
(() => {
  // ?theme=light|dark picks the theme for a screenshot (theme.js reads it from storage).
  const theme = new URLSearchParams(location.search).get('theme');
  if (theme) localStorage.setItem('nportal.theme', theme);

  let seed = 7;
  const rnd = () => ((seed = (seed * 16807) % 2147483647) / 2147483647);
  const hex = (n) => Array.from({ length: n }, () => '0123456789abcdef'[Math.floor(rnd() * 16)]).join('');
  const b58 = (n) => Array.from({ length: n }, () => '123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz'[Math.floor(rnd() * 58)]).join('');

  const now = Math.floor(Date.now() / 1000);
  const H = 9184420; // network height
  const PER_BLOCK = 4.75e8; // invented reward per block, in 1e-8 NKN
  const network = { height: H, version: 'v2.2.5', globalNodes: 41260, nodesSource: 'nknscan', price: { usd: 0.0384, change24h: 2.6, updated: now }, updated: now, globalUpdated: now };

  const wallets = [
    { address: 'NKN' + b58(33), name: 'Main payout' },
    { address: 'NKN' + b58(33), name: 'Cold storage' },
  ];
  const specs = [
    ['Tokyo-01', 'Asia', '203.0.113.21', 'mining', 61],
    ['Tokyo-02', 'Asia', '203.0.113.22', 'mining', 48],
    ['Frankfurt-01', 'Europe', '198.51.100.14', 'mining', 55],
    ['London-01', 'Europe', '198.51.100.37', 'mining', 42],
    ['Virginia-01', 'US East', '192.0.2.80', 'mining', 52],
    ['Oregon-01', 'US West', '192.0.2.133', 'syncing', 0],
    ['Home-Pi', 'Home', '192.0.2.200', 'mining', 23],
  ];
  const nodes = specs.map(([name, region, host, status, weight], i) => {
    const up = Math.floor((3 + rnd() * 40) * 86400);
    const rate = 180000 + rnd() * 160000;
    const syncing = status !== 'mining';
    return {
      id: 'n' + (i + 1), host, port: 30003, name, region, added: now - 90 * 86400, display: name,
      status, level: syncing ? 'warn' : 'ok', message: syncing ? 'Catching up with the network: 1,842 blocks behind' : '',
      version: 'v2.2.5', publicKey: hex(64), chordId: hex(64), addr: `tcp://${host}:30001`, ledgerMode: 'full',
      height: syncing ? H - 1842 : H - (rnd() < 0.3 ? 1 : 0), lag: syncing ? 1842 : 0, uptime: syncing ? 5400 : up,
      relayCount: Math.floor(rate * up / 3600), relayPerHour: syncing ? 0 : rate, relayRecent: syncing ? 0 : rate * (0.9 + rnd() * 0.2),
      proposals: syncing ? 0 : Math.floor(up / 86400 * 2.1), neighbors: syncing ? 9 : 14 + Math.floor(rnd() * 12), neighborsOut: 8,
      latencyMs: 40 + Math.floor(rnd() * 120), lastSeen: now - 40, lastCheck: now - 40, since: now - (syncing ? 5400 : up),
      weight, wallet: i === 6 ? 1 : 0,
    };
  });

  // Rewards over the last 30 days, weighted by node.
  const rewards = [];
  const totalW = nodes.reduce((s, n) => s + n.weight, 0);
  for (let k = 0; k < 330; k++) {
    let x = rnd() * totalW, n = nodes[0];
    for (const m of nodes) { if ((x -= m.weight) < 0) { n = m; break; } }
    const t = now - Math.floor(rnd() * 30 * 86400) - 600;
    rewards.push({ h: H - Math.floor((now - t) / 21), t, a: PER_BLOCK, pk: n.publicKey, tx: hex(64), w: wallets[n.wallet].address, nodeId: n.id, nodeName: n.name });
  }
  rewards.sort((a, b) => b.t - a.t);

  const daily = (list) => {
    const d0 = new Date(); d0.setUTCHours(0, 0, 0, 0);
    const start = d0.getTime() / 1000 - 29 * 86400;
    const days = Array.from({ length: 30 }, (_, i) => ({ d: new Date((start + i * 86400) * 1000).toISOString().slice(0, 10), a: 0, n: 0 }));
    for (const r of list) { const i = Math.floor((r.t - start) / 86400); if (i >= 0 && i < 30) { days[i].a += r.a; days[i].n++; } }
    return days;
  };
  const agg = (list) => ({ rewards30d: list.reduce((s, r) => s + r.a, 0), blocks30d: list.length, lastReward: list[0] ? list[0].t : 0 });
  const nodeView = (n) => { const { weight, wallet, ...v } = n; return { ...v, ...agg(rewards.filter((r) => r.pk === n.publicKey)) }; };
  const walletView = (w, i) => ({ ...w, added: now - 90 * 86400, balance: [48262.5e8, 12880e8][i], updated: now - 90, syncing: false, historyOk: true, ...agg(rewards.filter((r) => r.w === w.address)) });

  const history = (n, range) => {
    const span = { '24h': 86400, '7d': 7 * 86400, '30d': 30 * 86400 }[range], step = { '24h': 120, '7d': 1800, '30d': 7200 }[range];
    const out = [];
    let relay = n.relayCount - n.relayPerHour * span / 3600;
    for (let t = now - span; t <= now; t += step) {
      const off = t > now - span * 0.62 && t < now - span * 0.6; // one short outage, shaded in the chart
      relay += n.relayPerHour * step / 3600 * (0.8 + rnd() * 0.4);
      out.push(off ? { t, ok: false } : { t, ok: true, s: 'mining', h: H - Math.floor((now - t) / 21), r: Math.floor(relay), nb: n.neighbors - 3 + Math.floor(rnd() * 6), u: n.uptime - (now - t) });
    }
    return out;
  };
  const neighbors = (n) => Array.from({ length: n.neighbors }, (_, i) => ({
    addr: `tcp://${['203.0.113', '198.51.100', '192.0.2'][i % 3]}.${10 + Math.floor(rnd() * 240)}:30001`, id: hex(64), height: H - (rnd() < 0.1 ? 1 : 0),
    isOutbound: i < n.neighborsOut, ledgerMode: 'full', publicKey: hex(64), roundTripTime: 20 + Math.floor(rnd() * 260), syncState: 'PERSIST_FINISHED', connTime: now - 3600,
  }));

  const nv = nodes.map(nodeView), wv = wallets.map(walletView);
  const routes = {
    overview: () => ({
      now, network, nodes: nv, wallets: wv,
      alerts: nv.filter((n) => n.level !== 'ok').map((n) => ({ level: n.level, kind: 'node', id: n.id, name: n.display, status: n.status, message: n.message, since: n.since })),
      recent: rewards.slice(0, 7),
      summary: { nodes: nv.length, online: nv.length, mining: nv.filter((n) => n.status === 'mining').length, income30d: wv.reduce((s, w) => s + w.rewards30d, 0), blocks30d: rewards.length, totalBalance: wv.reduce((s, w) => s + w.balance, 0), daily: daily(rewards) },
    }),
    node: (id, q) => {
      const n = nodes.find((x) => x.id === id), range = q.get('range') || '24h';
      const rw = rewards.filter((r) => r.pk === n.publicKey);
      return { node: nodeView(n), range, history: history(n, range), neighbors: neighbors(n), rewards: rw, daily: daily(rw), beneficiary: wallets[n.wallet].address, network };
    },
    wallet: (addr, q) => {
      const i = addr === 'main' ? 0 : wallets.findIndex((w) => w.address === addr), page = +(q.get('page') || 0);
      addr = wallets[i].address;
      const rw = rewards.filter((r) => r.w === addr);
      const bySigner = nodes.filter((n) => n.wallet === i).map((n) => ({ pk: n.publicKey, nodeId: n.id, nodeName: n.name, ...(() => { const a = agg(rw.filter((r) => r.pk === n.publicKey)); return { a: a.rewards30d, n: a.blocks30d, last: a.lastReward }; })() })).filter((s) => s.n);
      return { wallet: walletView(wallets[i], i), rewards: rw.slice(page * 20, page * 20 + 20), total: rw.length, page, pageSize: 20, daily: daily(rw), bySigner, price: network.price };
    },
  };

  const realFetch = window.fetch;
  window.fetch = async (url, opt) => {
    const u = new URL(url, location.href);
    if (!u.pathname.startsWith('/api/')) return realFetch(url, opt);
    const [, , kind, arg] = u.pathname.split('/');
    let body = { ok: true };
    if (!opt || !opt.method || opt.method === 'GET') {
      if (kind === 'overview') body = routes.overview();
      else if (kind === 'nodes') body = routes.node(decodeURIComponent(arg), u.searchParams);
      else if (kind === 'wallets') body = routes.wallet(decodeURIComponent(arg), u.searchParams);
      else if (kind === 'network') body = [];
    }
    return new Response(JSON.stringify(body), { status: 200, headers: { 'Content-Type': 'application/json' } });
  };
})();
