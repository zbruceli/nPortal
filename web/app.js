// nPortal frontend: plain JS, no dependencies.
'use strict';

const SCAN = 'https://nknscan.net';
const REFRESH_MS = 30000;
const $ = (s, el = document) => el.querySelector(s);
const app = $('#app');
let price = 0;
let lastNet = null;
let nodeRange = '24h';

// ---------- helpers ----------
const ESC = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ESC[c]);
const compact = (n) => Number(n || 0).toLocaleString(undefined, { notation: 'compact', maximumFractionDigits: 1 });
const num = (n, d = 0) => Number(n || 0).toLocaleString(undefined, { maximumFractionDigits: d, minimumFractionDigits: 0 });
const nkn = (a, d = 2) => num((a || 0) / 1e8, d);
const usd = (v) => (v >= 1 ? '$' + Number(v).toLocaleString(undefined, { minimumFractionDigits: 2, maximumFractionDigits: 2 }) : '$' + Number(v || 0).toLocaleString(undefined, { maximumSignificantDigits: 3 }));
const usdOf = (a) => (price ? usd(((a || 0) / 1e8) * price) : '—');
const short = (s, n = 8) => (s && s.length > n * 2 + 1 ? s.slice(0, n) + '…' + s.slice(-n) : s || '');

function ago(t) {
  if (!t) return '—';
  const s = Math.max(0, Math.floor(Date.now() / 1000 - t));
  if (s < 60) return s + ' secs ago';
  if (s < 3600) return Math.floor(s / 60) + ' mins ago';
  if (s < 86400) return Math.floor(s / 3600) + ' hrs ago';
  return Math.floor(s / 86400) + ' days ago';
}
function dur(s) {
  if (!s) return '—';
  const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60);
  return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : `${m}m`;
}
const fmtTime = (t) => new Date(t * 1000).toLocaleString();

async function api(method, path, body) {
  const opt = { method, headers: {} };
  if (method !== 'GET') {
    opt.headers['Content-Type'] = 'application/json';
    opt.body = JSON.stringify(body ?? {});
  }
  const r = await fetch('/api' + path, opt);
  const data = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(data.error || r.statusText);
  return data;
}

function flash(msg) {
  const el = document.createElement('div');
  el.className = 'flash';
  el.textContent = msg;
  document.body.append(el);
  setTimeout(() => el.remove(), 1800);
}

const STATUS = {
  mining: 'Mining', synced: 'Synced', syncing: 'Syncing', waiting: 'Waiting for sync', pruning: 'Pruning',
  generating_id: 'Generating ID', unreachable: 'Unreachable', error: 'Error', pending: 'Checking…',
};
function badge(status, level) {
  const cls = status === 'pending' ? 'b-mute' : level === 'err' ? 'b-err' : level === 'warn' ? 'b-warn' : 'b-ok';
  return `<span class="badge ${cls}">${esc(STATUS[status] || status)}</span>`;
}
const copyBtn = (v) => `<button class="copy" data-copy="${esc(v)}" title="Copy">⧉</button>`;
const walletLink = (a, name) => `<a href="#/wallet/${esc(a)}" class="mono">${esc(name || short(a, 10))}</a>`;
const scanAddr = (a) => `<a href="${SCAN}/address/${esc(a)}" target="_blank" rel="noopener">nknscan ↗</a>`;
const scanTx = (h) => `<a class="mono" href="${SCAN}/tx/${esc(h)}" target="_blank" rel="noopener">${esc(short(h, 6))}</a>`;
const scanBlock = (h) => `<a href="${SCAN}/block/${esc(h)}" target="_blank" rel="noopener">${num(h)}</a>`;

// ---------- paging: lists longer than PAGE rows are split into pages ----------
const PAGE = 20;
const pages = {}; // list key -> current page index (reset when the route changes)
function pageOf(key, total) {
  const count = Math.max(1, Math.ceil(total / PAGE));
  pages[key] = Math.min(Math.max(0, pages[key] || 0), count - 1);
  return { page: pages[key], count };
}
const pageSlice = (key, items) => { const { page } = pageOf(key, items.length); return items.slice(page * PAGE, (page + 1) * PAGE); };
function pager(key, total) {
  if (total <= PAGE) return '';
  const { page, count } = pageOf(key, total);
  const from = page * PAGE + 1, to = Math.min(total, from + PAGE - 1);
  return `<div class="pager"><span class="muted">${num(from)}–${num(to)} of ${num(total)}</span>
    <button class="btn ghost sm" data-action="page" data-key="${key}" data-dir="-1" ${page === 0 ? 'disabled' : ''}>‹ Prev</button>
    <button class="btn ghost sm" data-action="page" data-key="${key}" data-dir="1" ${page >= count - 1 ? 'disabled' : ''}>Next ›</button></div>`;
}

// ---------- charts (inline SVG) ----------
function niceMax(v) {
  if (v <= 0) return 1;
  const p = Math.pow(10, Math.floor(Math.log10(v)));
  for (const m of [1, 2, 2.5, 5, 10]) if (m * p >= v) return m * p;
  return 10 * p;
}

function barChart(days) {
  const W = 640, H = 200, L = 46, R = 8, T = 10, B = 24;
  const max = niceMax(Math.max(...days.map((d) => d.a / 1e8)));
  const bw = (W - L - R) / days.length;
  let g = '';
  for (let i = 0; i <= 4; i++) {
    const y = T + ((H - T - B) * i) / 4;
    g += `<line class="gl" x1="${L}" x2="${W - R}" y1="${y}" y2="${y}"/><text class="ax" x="${L - 6}" y="${y + 3}" text-anchor="end">${num(max * (1 - i / 4), max <= 2 ? 2 : max < 10 ? 1 : 0)}</text>`;
  }
  days.forEach((d, i) => {
    const v = d.a / 1e8;
    const h = ((H - T - B) * v) / max;
    const x = L + i * bw + bw * 0.15;
    if (v > 0) g += `<rect class="b" x="${x.toFixed(1)}" y="${(H - B - h).toFixed(1)}" width="${(bw * 0.7).toFixed(1)}" height="${Math.max(h, 1).toFixed(1)}" rx="2"><title>${d.d}: ${nkn(d.a, 4)} NKN · ${d.n} block${d.n === 1 ? '' : 's'}${price ? ' · ' + usdOf(d.a) : ''}</title></rect>`;
    if (i % 5 === 0 || i === days.length - 1) g += `<text class="ax" x="${(L + i * bw + bw / 2).toFixed(1)}" y="${H - 7}" text-anchor="middle">${d.d.slice(5)}</text>`;
  });
  return `<svg class="chart" viewBox="0 0 ${W} ${H}" role="img" aria-label="Daily mining income, last 30 days">${g}</svg>`;
}

// points: [{t, v|null}] ; null = node offline at that time
function lineChart(points, label, digits = 0) {
  const W = 640, H = 170, L = 52, R = 8, T = 10, B = 22;
  if (points.length < 2) return `<div class="empty">Collecting data — ${esc(label)} appears after a few checks.</div>`;
  const vals = points.filter((p) => p.v != null).map((p) => p.v);
  const max = niceMax(Math.max(1, ...vals));
  const t0 = points[0].t, t1 = points[points.length - 1].t || t0 + 1;
  const X = (t) => L + ((W - L - R) * (t - t0)) / Math.max(1, t1 - t0);
  const Y = (v) => H - B - ((H - T - B) * v) / max;
  let g = '';
  for (let i = 0; i <= 3; i++) {
    const y = T + ((H - T - B) * i) / 3;
    g += `<line class="gl" x1="${L}" x2="${W - R}" y1="${y}" y2="${y}"/><text class="ax" x="${L - 6}" y="${y + 3}" text-anchor="end">${max >= 10000 ? compact(max * (1 - i / 3)) : num(max * (1 - i / 3), digits)}</text>`;
  }
  let path = '', area = '', seg = [];
  const flush = () => {
    if (seg.length) {
      path += 'M' + seg.map((p) => `${X(p.t).toFixed(1)},${Y(p.v).toFixed(1)}`).join('L');
      area += `M${X(seg[0].t).toFixed(1)},${H - B}L` + seg.map((p) => `${X(p.t).toFixed(1)},${Y(p.v).toFixed(1)}`).join('L') + `L${X(seg[seg.length - 1].t).toFixed(1)},${H - B}Z`;
    }
    seg = [];
  };
  for (let i = 0; i < points.length; i++) {
    const p = points[i];
    if (p.v == null) {
      flush();
      const nx = points[i + 1] ? points[i + 1].t : p.t + 60;
      g += `<rect class="off" x="${X(p.t).toFixed(1)}" y="${T}" width="${Math.max(2, X(nx) - X(p.t)).toFixed(1)}" height="${H - T - B}"><title>Offline ${fmtTime(p.t)}</title></rect>`;
    } else seg.push(p);
  }
  flush();
  g += `<path class="ar" d="${area}"/><path class="ln" d="${path}"/>`;
  const span = t1 - t0, ticks = 4;
  for (let i = 0; i <= ticks; i++) {
    const t = t0 + (span * i) / ticks;
    const d = new Date(t * 1000);
    const lbl = span > 2 * 86400 ? `${d.getMonth() + 1}/${d.getDate()}` : `${d.getHours().toString().padStart(2, '0')}:${d.getMinutes().toString().padStart(2, '0')}`;
    g += `<text class="ax" x="${X(t).toFixed(1)}" y="${H - 6}" text-anchor="${i === 0 ? 'start' : i === ticks ? 'end' : 'middle'}">${lbl}</text>`;
  }
  return `<svg class="chart" viewBox="0 0 ${W} ${H}" role="img" aria-label="${esc(label)}">${g}</svg>`;
}

// ---------- shared pieces ----------
function renderNetbar(net) {
  if (!net) return;
  lastNet = net;
  price = net.price?.usd || price;
  const ch = net.price?.change24h || 0;
  $('#netbar').innerHTML = [
    `Block Height: <b>${net.height ? num(net.height) : '—'}</b>`,
    `Network Version: <b>${esc(net.version || '—')}</b>`,
    `Global Nodes: <b>${net.globalNodes ? '≈ ' + num(net.globalNodes) : '—'}</b>`,
    `NKN Price: <b>${net.price?.usd ? usd(net.price.usd) : '—'}</b> ${net.price?.usd ? `<span class="${ch >= 0 ? 'up' : 'muted'}">(${ch >= 0 ? '+' : ''}${ch.toFixed(2)}%)</span>` : ''}`,
  ].map((s) => `<span>${s}</span>`).join('');
}

// Alert bar. On the Dashboard and Nodes pages (fixed) it is always a header plus two rows tall,
// so the page below never moves: no alerts shows an all-clear message (okRows), more than two
// shows the two most severe with "+N more" and a Show all button that expands it in place.
// Node and wallet pages show at most one alert at its natural height (fixed = false).
const ALERT_ROWS = 2;
const ALERT_RANK = (a) => (a.level === 'err' ? (a.status === 'unreachable' ? 0 : 1) : 2);
let alertsOpen = false;
function alertsBox(alerts, { fixed = true, okRows = null } = {}) {
  if (!alerts.length) {
    if (!fixed || !okRows) return '';
    return `<div class="alerts a-ok fixed" role="status"><div class="ah">All clear</div><div class="aw"><ul>${okRows.map((r) => `<li><span class="muted">${r}</span></li>`).join('')}</ul></div></div>`;
  }
  alerts = [...alerts].sort((x, y) => ALERT_RANK(x) - ALERT_RANK(y));
  const down = alerts.filter((a) => a.status === 'unreachable').length;
  const errs = alerts.filter((a) => a.level === 'err').length - down;
  const warns = alerts.length - down - errs;
  const head = [down ? plural(down, 'node') + ' unreachable' : '', errs ? plural(errs, 'error') : '', warns ? plural(warns, 'warning') : ''].filter(Boolean).join(' · ');
  const more = fixed && alerts.length > ALERT_ROWS;
  const open = more && alertsOpen;
  const shown = more && !open ? alerts.slice(0, ALERT_ROWS) : alerts;
  const items = shown.map((a) => {
    const link = a.kind === 'node' ? `<a href="#/node/${esc(a.id)}">${esc(a.name)}</a>` : walletLink(a.id, a.name);
    return `<li>${badge(a.status, a.level)} <b>${link}</b> <span class="muted">${esc(a.message || '')}${a.since ? ` · since ${ago(a.since)}` : ''}</span></li>`;
  }).join('');
  const toggle = more ? `<span class="muted">${open ? '' : `+${alerts.length - ALERT_ROWS} more · `}<button class="link" data-action="alerts-toggle" aria-expanded="${open}">${open ? 'Show less' : 'Show all'}</button></span>` : '';
  return `<div class="alerts ${down + errs ? 'a-err' : 'a-warn'}${fixed ? ' fixed' : ''}${open ? ' open' : ''}" role="alert"><div class="ah"><span>${head}</span>${toggle}</div><div class="aw"><ul>${items}</ul></div></div>`;
}

// ---------- sortable tables ----------
// Sort choice per table ("nodes", "wallets"), kept in localStorage so it survives refreshes.
const sorts = (() => { try { return JSON.parse(localStorage.getItem('nportal.sort') || '{}'); } catch { return {}; } })();
const LEVEL_RANK = { err: 0, warn: 1, ok: 2 };
const NODE_COLS = {
  name: { get: (n) => n.display },
  region: { get: (n) => n.region },
  status: { get: (n) => (LEVEL_RANK[n.level] ?? 1) * 100 + (n.status === 'mining' ? 0 : 1) },
  version: { get: (n) => n.version },
  height: { get: (n) => n.height, num: true },
  relay: { get: (n) => (n.status === 'unreachable' ? null : n.relayRecent || n.relayPerHour), num: true },
  uptime: { get: (n) => (n.status === 'unreachable' ? null : n.uptime), num: true },
  mined: { get: (n) => n.rewards30d, num: true },
  last: { get: (n) => n.lastReward || null, num: true },
};
const WALLET_COLS = {
  name: { get: (w) => w.name || w.address },
  balance: { get: (w) => (w.updated ? w.balance : null), num: true },
  mined: { get: (w) => w.rewards30d, num: true },
  blocks: { get: (w) => w.blocks30d, num: true },
  last: { get: (w) => w.lastReward || null, num: true },
};
const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
function sortRows(table, rows, cols) {
  const st = sorts[table];
  const col = st && cols[st.key];
  if (!col) return rows;
  const dir = st.dir === 'desc' ? -1 : 1;
  return rows.slice().sort((a, b) => {
    const x = col.get(a), y = col.get(b);
    const ex = x == null || x === '', ey = y == null || y === '';
    if (ex || ey) return ex === ey ? 0 : ex ? 1 : -1; // empty values always last
    return dir * (col.num ? x - y : collator.compare(String(x), String(y)));
  });
}
// Header cell: a button that cycles the sort (numbers start high-to-low, text A–Z), then back to added order.
function sortTh(table, cols, key, label, cls = '', title = '') {
  const st = sorts[table] || {};
  const on = st.key === key;
  const aria = on ? (st.dir === 'desc' ? 'descending' : 'ascending') : 'none';
  return `<th class="${cls}" aria-sort="${aria}"${title ? ` title="${esc(title)}"` : ''}><button class="sort${on ? ' on' : ''}" data-action="sort" data-t="${table}" data-k="${key}">${label}<span class="arr" aria-hidden="true">${on ? (st.dir === 'desc' ? '↓' : '↑') : '↕'}</span></button></th>`;
}
function cycleSort(table, key, num) {
  const st = sorts[table];
  const first = num ? 'desc' : 'asc', second = num ? 'asc' : 'desc';
  if (!st || st.key !== key) sorts[table] = { key, dir: first };
  else if (st.dir === first) sorts[table] = { key, dir: second };
  else delete sorts[table];
  try { localStorage.setItem('nportal.sort', JSON.stringify(sorts)); } catch {}
}

function nodesTable(nodes, opts = {}) {
  if (!nodes.length) return `<div class="empty"><p>No mining nodes yet. Add them by IP address to see their status here.</p><button class="btn" data-action="add-node">+ Add nodes</button></div>`;
  const full = !opts.compact;
  const down = (n) => n.status === 'unreachable';
  const rows = sortRows('nodes', nodes, NODE_COLS).map((n) => `<tr>
    <td class="c-name"><a class="clip" href="#/node/${esc(n.id)}" title="${esc(n.display)}"><b>${esc(n.display)}</b></a><div class="clip muted small" title="${esc(n.host)}${!full && n.region ? ' · ' + esc(n.region) : ''}">${esc(n.host)}${n.port !== 30003 ? ':' + n.port : ''}${!full && n.region ? ' · ' + esc(n.region) : ''}</div></td>
    ${full ? `<td class="opt c-region">${n.region ? `<div class="clip" title="${esc(n.region)}">${esc(n.region)}</div>` : '<span class="muted">—</span>'}</td>` : ''}
    <td class="c-status" title="${esc(n.message || '')}">${badge(n.status, n.level)}${full && n.level !== 'ok' && n.message ? `<div class="clip muted small opt">${esc(n.message)}</div>` : ''}</td>
    <td class="mono nowrap opt">${esc(n.version || '—')}</td>
    <td class="num opt">${n.height ? num(n.height) : '—'}${n.lag > 10 ? `<div class="small warn-t">${num(n.lag)} behind</div>` : ''}</td>
    <td class="num opt">${!down(n) && (n.relayRecent || n.relayPerHour) ? num(n.relayRecent || n.relayPerHour) : '—'}</td>
    <td class="num opt">${n.uptime && !down(n) ? dur(n.uptime) : '—'}</td>
    <td class="num">${n.blocks30d ? `${nkn(n.rewards30d)}<div class="muted small">${n.blocks30d} block${n.blocks30d > 1 ? 's' : ''}</div>` : '<span class="muted">—</span>'}</td>
    <td class="nowrap opt">${n.lastReward ? ago(n.lastReward) : '<span class="muted">—</span>'}</td>
    ${full ? `<td class="nowrap right opt c-act"><button class="icon" data-action="edit-node" data-id="${esc(n.id)}" title="Edit">✎</button><button class="icon del" data-action="del-node" data-id="${esc(n.id)}" title="Remove">✕</button></td>` : ''}
  </tr>`).join('');
  const th = (k, label, cls, title) => sortTh('nodes', NODE_COLS, k, label, cls, title);
  const head = th('name', 'Node') + (full ? th('region', 'Region', 'opt') : '') + th('status', 'Status') + th('version', 'Version', 'opt')
    + th('height', 'Height', 'num opt') + th('relay', 'Relay / hr', 'num opt', 'Messages relayed per hour (last hour)')
    + th('uptime', 'Uptime', 'num opt') + th('mined', 'Mined 30d', 'num', 'NKN mined in the last 30 days') + th('last', 'Last Reward', 'opt') + (full ? '<th class="opt c-act"></th>' : '');
  return `<div class="tbl"><table><thead><tr>${head}</tr></thead><tbody>${rows}</tbody></table></div>`;
}

function walletsTable(wallets, compact = false) {
  if (!wallets.length) return `<div class="empty"><p>No wallets yet. Add the wallet your nodes mine to, to see balances and rewards.</p><button class="btn" data-action="add-wallet">+ Add wallet</button></div>`;
  const bal = (w) => (w.updated ? nkn(w.balance, compact ? 2 : 4) + ' <span class="muted small">NKN</span>' : w.syncing ? '<span class="muted">syncing…</span>' : '—');
  const last = (w) => (w.lastReward ? ago(w.lastReward) : w.syncing ? '<span class="muted">syncing…</span>' : '—') + (w.error ? ` <span class="warn-t small" title="${esc(w.error)}">· sync error</span>` : '');
  const rows = sortRows('wallets', wallets, WALLET_COLS).map((w) => `<tr>
    <td class="c-name">${w.name ? `<a class="clip" href="#/wallet/${esc(w.address)}" title="${esc(w.name)}"><b>${esc(w.name)}</b></a><div>` : '<div>'}${walletLink(w.address, short(w.address, compact ? 6 : 10))}${copyBtn(w.address)}</div></td>
    ${compact
      ? `<td class="num">${bal(w)}<div class="muted small">${w.updated ? usdOf(w.balance) : ''}</div></td>
    <td class="num">${nkn(w.rewards30d)} <span class="muted small">NKN</span><div class="muted small">${num(w.blocks30d)} blocks · ${last(w)}</div></td>`
      : `<td class="num">${bal(w)}</td>
    <td class="num opt">${w.updated ? usdOf(w.balance) : '—'}</td>
    <td class="num">${nkn(w.rewards30d)} <span class="muted small">NKN</span></td>
    <td class="num opt">${num(w.blocks30d)}</td>
    <td class="nowrap opt">${last(w)}</td>`}
    ${compact ? '' : `<td class="nowrap right opt c-act"><button class="icon" data-action="edit-wallet" data-id="${esc(w.address)}" data-name="${esc(w.name)}" title="Rename">✎</button><button class="icon del" data-action="del-wallet" data-id="${esc(w.address)}" title="Remove">✕</button></td>`}
  </tr>`).join('');
  const th = (k, label, cls) => sortTh('wallets', WALLET_COLS, k, label, cls);
  const head = compact
    ? th('name', 'Wallet') + th('balance', 'Balance', 'num') + th('mined', 'Mined (30d)', 'num')
    : th('name', 'Wallet') + th('balance', 'Balance', 'num') + th('balance', 'Value', 'num opt') + th('mined', 'Mined 30d', 'num')
      + th('blocks', 'Blocks (30d)', 'num opt') + th('last', 'Last Reward', 'opt') + '<th class="opt c-act"></th>';
  return `<div class="tbl"><table><thead><tr>${head}</tr></thead><tbody>${rows}</tbody></table></div>`;
}

function rewardsFeed(list, wallets = []) {
  if (!list.length) {
    const msg = !wallets.length ? 'No mining rewards yet. They appear once a wallet is added.'
      : wallets.some((w) => w.syncing) ? 'Loading reward history from the NKN network. This can take a minute.'
      : 'No mining rewards found for your wallets yet.';
    return `<div class="empty">${msg}</div>`;
  }
  return `<ul class="feed">${list.map((r) => `<li>
    <div class="t"><div>Block ${scanBlock(r.h)}</div><div class="muted small">${ago(r.t)}${r.nodeId ? ` · <a class="clip-inline" href="#/node/${esc(r.nodeId)}" title="${esc(r.nodeName)}">${esc(r.nodeName)}</a>` : ''}</div></div>
    <div class="right nowrap"><b>${nkn(r.a, 2)}</b> <span class="muted small">NKN</span></div>
  </li>`).join('')}</ul>`;
}

// First-run setup: shown until at least one node and one wallet exist.
function setupCard(d) {
  const nn = d.nodes.length, nw = d.wallets.length;
  const step = (done, n, title, text, doneText, action, label) => `<li class="step${done ? ' done' : ''}">
      <span class="step-n" aria-hidden="true">${done ? '✓' : n}</span>
      <div class="step-t"><h3>${title}</h3><p>${done ? doneText : text}</p></div>
      ${done ? '' : `<button class="btn" data-action="${action}">${label}</button>`}</li>`;
  return `<div class="card setup"><div class="card-b">
    <h2>Set up nPortal</h2>
    <p class="muted">Two steps and the dashboard fills in. Your node list and wallet stay on this machine.</p>
    <ol class="steps">
      ${step(nn > 0, 1, 'Add your mining nodes', 'Enter the IP address of each server running nknd. You can paste many at once.',
        `${nn} node${nn === 1 ? '' : 's'} added. <a href="#" data-action="add-node">Add more</a>`, 'add-node', '+ Add nodes')}
      ${step(nw > 0, 2, 'Add your mining wallet', 'The NKN address your nodes are paid to. It shows your balance and which node earned each reward.',
        `${nw} wallet${nw === 1 ? '' : 's'} added.`, 'add-wallet', '+ Add wallet')}
    </ol></div></div>`;
}

// ---------- pages ----------
const plural = (n, w) => `${num(n)} ${w}${n === 1 ? '' : 's'}`;
const nodesOk = ({ summary: s }) => (s.mining < s.nodes
  ? `${num(s.mining)} of ${plural(s.nodes, 'node')} mining, no problems found`
  : `${s.nodes === 1 ? 'Your node is' : `All ${plural(s.nodes, 'node')} are`} mining and in sync with the network`);

async function pageDashboard() {
  const d = await api('GET', '/overview');
  renderNetbar(d.network);
  const s = d.summary, net = d.network;
  const share = net.globalNodes ? (s.mining / net.globalNodes) * 100 : 0;
  const offline = d.nodes.filter((n) => n.level === 'err').length;
  const setup = !d.nodes.length || !d.wallets.length;
  if (d.wallets.some((w) => w.syncing)) setTimeout(() => { if (!dlg.open && location.hash.replace(/^#\/?/, '') === '') render(true); }, 5000);
  app.innerHTML = `
    ${setup ? setupCard(d) : ''}
    ${d.nodes.length ? alertsBox(d.alerts, { okRows: [nodesOk(d), `${plural(d.wallets.length, 'wallet')} up to date`] }) : ''}
    <div class="stats four">
      <div class="stat"><div class="k">My Nodes</div><div class="v">${s.mining} <span class="muted small">/ ${s.nodes} mining</span></div><div class="s">${!s.nodes ? 'none added yet' : offline ? `${offline} unreachable` : 'all reachable'}</div></div>
      <div class="stat"><div class="k">My Share of Network</div><div class="v">${share ? share.toFixed(share < 1 ? 3 : 2) + '%' : '0%'}</div><div class="s">of ≈ ${num(net.globalNodes)} global nodes</div></div>
      <div class="stat"><div class="k">Mining Income (30d)</div><div class="v">${nkn(s.income30d)} NKN</div><div class="s">${usdOf(s.income30d)} · ${s.blocks30d} blocks</div></div>
      <div class="stat"><div class="k">Wallet Balance</div><div class="v">${nkn(s.totalBalance)} NKN</div><div class="s">${usdOf(s.totalBalance)} · ${d.wallets.length} wallet${d.wallets.length === 1 ? '' : 's'}</div></div>
    </div>
    <div class="card"><div class="card-h"><h2>Mining Nodes <span class="muted small">(${d.nodes.length})</span></h2>${d.nodes.length ? '<button class="btn ghost sm" data-action="add-node">+ Add Node</button>' : ''}</div>${nodesTable(d.nodes, { compact: true })}</div>
    <div class="grid2">
      <div class="col">
        <div class="card"><div class="card-h"><h2>Mining Income · Last 30 Days</h2><span class="muted small">UTC days</span></div><div class="card-b">${barChart(s.daily)}</div></div>
        <div class="card"><div class="card-h"><h2>Mining Wallets <span class="muted small">(${d.wallets.length})</span></h2>${d.wallets.length ? '<button class="btn ghost sm" data-action="add-wallet">+ Add Wallet</button>' : ''}</div>${walletsTable(d.wallets, true)}</div>
      </div>
      <div class="card"><div class="card-h"><h2>Recent Mining Rewards</h2></div>${rewardsFeed(d.recent, d.wallets)}</div>
    </div>`;
}

async function pageNodes() {
  const d = await api('GET', '/overview');
  renderNetbar(d.network);
  app.innerHTML = `${d.nodes.length ? alertsBox(d.alerts.filter((a) => a.kind === 'node'), { okRows: [nodesOk(d), 'No node has fallen behind or lost its neighbors'] }) : ''}
    <h1>Mining Nodes <span class="sub">${d.summary.mining} mining · ${d.summary.online} online · ${d.summary.nodes} total</span></h1>
    <div class="card"><div class="card-h"><h2>All Nodes</h2><button class="btn sm" data-action="add-node">+ Add Node</button></div>${nodesTable(d.nodes)}</div>`;
}

async function pageWallets() {
  const d = await api('GET', '/overview');
  renderNetbar(d.network);
  app.innerHTML = `<h1>Mining Wallets <span class="sub">${nkn(d.summary.totalBalance)} NKN total · ${usdOf(d.summary.totalBalance)}</span></h1>
    <div class="card"><div class="card-h"><h2>All Wallets</h2><button class="btn sm" data-action="add-wallet">+ Add Wallet</button></div>${walletsTable(d.wallets)}</div>`;
}

function relaySeries(hist) {
  const pts = [];
  for (let i = 1; i < hist.length; i++) {
    const a = hist[i - 1], b = hist[i];
    if (!b.ok) { pts.push({ t: b.t, v: null }); continue; }
    if (!a.ok || b.r < a.r || b.t <= a.t) continue; // restart / gap
    pts.push({ t: b.t, v: ((b.r - a.r) / (b.t - a.t)) * 3600 });
  }
  // smooth: 5-sample moving average so the chart is readable
  return pts.map((p, i) => {
    if (p.v == null) return p;
    const w = pts.slice(Math.max(0, i - 4), i + 1).filter((x) => x.v != null);
    return { t: p.t, v: w.reduce((s, x) => s + x.v, 0) / w.length };
  });
}

async function pageNode(id) {
  const d = await api('GET', '/nodes/' + encodeURIComponent(id) + '?range=' + nodeRange);
  if (d.network?.price?.usd) price = d.network.price.usd;
  if (lastNet) renderNetbar(lastNet);
  else api('GET', '/overview').then((o) => renderNetbar(o.network)).catch(() => {});
  const n = d.node;
  const net = d.network;
  const rangeTabs = `<span class="tabs">${['24h', '7d', '30d'].map((r) => `<button class="tab${r === d.range ? ' on' : ''}" data-action="range" data-r="${r}">${r}</button>`).join('')}</span>`;
  const kv = (k, v) => `<div>${k}</div><div>${v}</div>`;
  const nbIn = n.neighbors - n.neighborsOut;
  const nbRows = pageSlice('nbr', d.neighbors.slice().sort((a, b) => a.roundTripTime - b.roundTripTime)).map((x) => `<tr>
      <td class="mono">${esc((x.addr || '').replace('tcp://', ''))}</td><td class="mono small opt" title="${esc(x.id)}">${esc(short(x.id, 6))}</td>
      <td>${badge(x.syncState === 'PERSIST_FINISHED' ? 'mining' : (x.syncState || '').toLowerCase(), x.syncState === 'PERSIST_FINISHED' ? 'ok' : 'warn')}</td>
      <td class="num opt">${num(x.height)}</td><td class="num">${num(x.roundTripTime)} ms</td><td class="opt">${x.isOutbound ? 'out' : 'in'}</td><td class="opt">${esc(x.ledgerMode || '')}</td></tr>`).join('');
  const rwRows = pageSlice('nrw', d.rewards).map((r) => `<tr><td>${scanBlock(r.h)}</td><td class="opt">${scanTx(r.tx)}</td><td class="nowrap" title="${esc(fmtTime(r.t))}">${ago(r.t)}</td><td class="num">${nkn(r.a, 4)} NKN</td><td class="num opt">${usdOf(r.a)}</td></tr>`).join('');
  app.innerHTML = `
    <h1><span class="clip-title" title="${esc(n.display)}">${esc(n.display)}</span> ${badge(n.status, n.level)} <span class="sub mono">${esc(n.host)}:${n.port}</span>
      <span class="sub">${n.region ? `<span class="tag">${esc(n.region)}</span>` : ''}</span>
      <span class="sub"><button class="btn ghost sm" data-action="edit-node" data-id="${esc(n.id)}">Edit</button> <button class="btn ghost sm" data-action="del-node" data-id="${esc(n.id)}" data-back="1">Remove</button></span></h1>
    ${n.level !== 'ok' && n.message ? alertsBox([{ level: n.level, kind: 'node', id: n.id, name: n.display, status: n.status, message: n.message, since: n.since }], { fixed: false }) : ''}
    <div class="stats">
      <div class="stat"><div class="k">Block Height</div><div class="v">${n.height ? num(n.height) : '—'}</div><div class="s">${n.lag > 0 ? `<span class="${n.lag > 10 ? 'warn-t' : ''}">${num(n.lag)} behind</span>` : n.height ? 'in sync' : '—'} · network ${net.height ? num(net.height) : '—'}</div></div>
      <div class="stat"><div class="k">Relay Throughput</div><div class="v">${num(n.relayRecent || n.relayPerHour)} <span class="muted small">msg/hr</span></div><div class="s">avg ${num(n.relayPerHour)}/hr since start</div></div>
      <div class="stat"><div class="k">Neighbors</div><div class="v">${n.status === 'unreachable' ? '—' : num(n.neighbors)}</div><div class="s">${num(n.neighborsOut)} outbound · ${num(Math.max(0, nbIn))} inbound</div></div>
      <div class="stat"><div class="k">Mined (30d)</div><div class="v">${nkn(n.rewards30d)} NKN</div><div class="s">${usdOf(n.rewards30d)} · ${n.blocks30d} blocks</div></div>
      <div class="stat"><div class="k">Last Reward</div><div class="v">${n.lastReward ? ago(n.lastReward) : '—'}</div><div class="s">${num(n.proposals)} blocks proposed since start</div></div>
      <div class="stat"><div class="k">Uptime</div><div class="v">${n.uptime ? dur(n.uptime) : '—'}</div><div class="s">last seen ${ago(n.lastSeen)}</div></div>
    </div>
    <div class="card"><div class="card-h"><h2>Overview</h2><span class="muted small">checked ${ago(n.lastCheck)}</span></div><div class="kv">
      ${kv('Status', badge(n.status, n.level) + (n.message ? ` <span class="muted">${esc(n.message)}</span>` : ''))}
      ${kv('RPC Endpoint', `<span class="mono">${esc(n.host)}:${n.port}</span>${n.latencyMs ? ` <span class="muted small">(${n.latencyMs} ms)</span>` : ''}`)}
      ${kv('Node Address', `<span class="mono">${esc(n.addr || '—')}</span>`)}
      ${kv('Software Version', `<span class="mono">${esc(n.version || '—')}</span>`)}
      ${kv('Ledger Mode', esc(n.ledgerMode || '—'))}
      ${kv('Relayed Messages', `${num(n.relayCount)} <span class="muted small">total since start</span>`)}
      ${kv('Blocks Proposed', `${num(n.proposals)} <span class="muted small">since start</span>`)}
      ${kv('Beneficiary Wallet', d.beneficiary ? walletLink(d.beneficiary) : '<span class="muted">Unknown — add the wallet this node mines to, rewards are matched by the node public key</span>')}
      ${kv('Public Key', n.publicKey ? `<span class="mono small">${esc(n.publicKey)}</span>${copyBtn(n.publicKey)}` : '—')}
      ${kv('Node ID (Chord)', n.chordId ? `<span class="mono small">${esc(n.chordId)}</span>` : '—')}
      ${kv('Added', fmtTime(n.added))}
    </div></div>
    <div class="grid2">
      <div class="card"><div class="card-h"><h2>Relay Throughput (msg/hr)</h2>${rangeTabs}</div><div class="card-b">${lineChart(relaySeries(d.history), 'relay throughput')}<div class="legend"><span>Shaded bands = node unreachable</span><span>History stored in SQLite (30 days)</span></div></div></div>
      <div class="card"><div class="card-h"><h2>Neighbors</h2>${rangeTabs}</div><div class="card-b">${lineChart(d.history.map((h) => ({ t: h.t, v: h.ok ? h.nb : null })), 'neighbors')}</div></div>
    </div>
    <div class="gap"></div>
    <div class="grid2">
      <div class="card"><div class="card-h"><h2>Mining Income · Last 30 Days</h2></div><div class="card-b">${barChart(d.daily)}</div></div>
      <div class="card"><div class="card-h"><h2>Mining Rewards <span class="muted small">(${num(d.rewards.length)})</span></h2></div>
        ${rwRows ? `<div class="tbl"><table><thead><tr><th>Block</th><th class="opt">Txn Hash</th><th>Age</th><th class="num">Reward</th><th class="num opt">Value</th></tr></thead><tbody>${rwRows}</tbody></table></div>${pager('nrw', d.rewards.length)}` : '<div class="empty">No rewards attributed to this node yet.</div>'}</div>
    </div>
    <div class="gap"></div>
    <div class="card"><div class="card-h"><h2>Neighbors <span class="muted small">(${d.neighbors.length})</span></h2></div>
      ${nbRows ? `<div class="tbl"><table><thead><tr><th>Address</th><th class="opt">ID</th><th>State</th><th class="num opt">Height</th><th class="num">RTT</th><th class="opt">Dir</th><th class="opt">Ledger</th></tr></thead><tbody>${nbRows}</tbody></table></div>${pager('nbr', d.neighbors.length)}` : '<div class="empty">No neighbor data.</div>'}</div>`;
}

async function pageWallet(addr) {
  const d = await api('GET', '/wallets/' + encodeURIComponent(addr) + '?page=' + (pages.whist || 0));
  if (d.price?.usd) price = d.price.usd;
  if (lastNet) renderNetbar(lastNet);
  else api('GET', '/overview').then((o) => renderNetbar(o.network)).catch(() => {});
  const w = d.wallet;
  const rows = d.rewards.map((r) => `<tr><td>${scanBlock(r.h)}</td><td class="opt">${scanTx(r.tx)}</td><td class="nowrap" title="${esc(fmtTime(r.t))}">${ago(r.t)}</td>
    <td class="opt c-name">${r.nodeId ? `<a class="clip" href="#/node/${esc(r.nodeId)}" title="${esc(r.nodeName)}">${esc(r.nodeName)}</a>` : `<span class="mono small muted" title="${esc(r.pk)}">${esc(short(r.pk, 6))}</span>`}</td>
    <td class="num">${nkn(r.a, 4)} NKN</td><td class="num opt">${usdOf(r.a)}</td></tr>`).join('');
  const sig = pageSlice('sig', d.bySigner).map((s) => `<tr><td class="c-name sm">${s.nodeId ? `<a class="clip" href="#/node/${esc(s.nodeId)}" title="${esc(s.nodeName)}">${esc(s.nodeName)}</a>` : '<span class="muted">Not in portal</span>'}</td>
    <td class="mono small opt nowrap" title="${esc(s.pk)}">${esc(short(s.pk, 4))}</td><td class="num">${s.n}</td><td class="num">${nkn(s.a, 2)} NKN</td><td class="num opt">${usdOf(s.a)}</td><td class="nowrap opt">${ago(s.last)}</td></tr>`).join('');
  app.innerHTML = `
    <h1><span class="clip-title" title="${esc(w.name || 'Wallet')}">${esc(w.name || 'Wallet')}</span> <span class="sub mono">${esc(w.address)}</span>${copyBtn(w.address)}
      <span class="sub">${scanAddr(w.address)} · <button class="btn ghost sm" data-action="edit-wallet" data-id="${esc(w.address)}" data-name="${esc(w.name)}">Rename</button> <button class="btn ghost sm" data-action="del-wallet" data-id="${esc(w.address)}" data-back="1">Remove</button></span></h1>
    ${w.error ? alertsBox([{ level: 'warn', kind: 'wallet', id: w.address, name: w.name || 'wallet', status: 'error', message: w.error }], { fixed: false }) : ''}
    <div class="stats">
      <div class="stat"><div class="k">Balance</div><div class="v">${w.updated ? nkn(w.balance, 4) + ' NKN' : '—'}</div><div class="s">${w.updated ? 'updated ' + ago(w.updated) : w.syncing ? 'syncing…' : '—'}</div></div>
      <div class="stat"><div class="k">Value</div><div class="v">${w.updated ? usdOf(w.balance) : '—'}</div><div class="s">@ ${price ? usd(price) : '—'} / NKN</div></div>
      <div class="stat"><div class="k">Mined (30d)</div><div class="v">${nkn(w.rewards30d)} NKN</div><div class="s">${usdOf(w.rewards30d)}</div></div>
      <div class="stat"><div class="k">Blocks Mined (30d)</div><div class="v">${num(w.blocks30d)}</div><div class="s">${d.bySigner.length} node${d.bySigner.length === 1 ? '' : 's'} contributed</div></div>
      <div class="stat"><div class="k">Last Reward</div><div class="v">${w.lastReward ? ago(w.lastReward) : '—'}</div><div class="s">${w.lastReward ? fmtTime(w.lastReward) : ''}</div></div>
      <div class="stat"><div class="k">Rewards Tracked</div><div class="v">${num(d.total)}</div><div class="s">${w.syncing ? 'syncing history…' : w.partial ? 'older rewards still to load' : 'stored locally'}</div></div>
    </div>
    <div class="grid2">
      <div class="card"><div class="card-h"><h2>Mining Income · Last 30 Days</h2></div><div class="card-b">${barChart(d.daily)}</div></div>
      <div class="card"><div class="card-h"><h2>Rewards by Node · 30d</h2></div>${sig ? `<div class="tbl"><table><thead><tr><th>Node</th><th class="opt">Signer Key</th><th class="num">Blocks</th><th class="num">Mined</th><th class="num opt">Value</th><th class="opt">Last</th></tr></thead><tbody>${sig}</tbody></table></div>${pager('sig', d.bySigner.length)}` : '<div class="empty">No rewards in the last 30 days.</div>'}</div>
    </div>
    <div class="gap"></div>
    <div class="card"><div class="card-h"><h2>Mining History</h2><span class="muted small">${num(d.total)} coinbase rewards</span></div>
      ${rows ? `<div class="tbl"><table><thead><tr><th>Block</th><th class="opt">Txn Hash</th><th>Age</th><th class="opt">Mined By</th><th class="num">Reward</th><th class="num opt">Value</th></tr></thead><tbody>${rows}</tbody></table></div>
      ${pager('whist', d.total)}`
        : `<div class="empty">${w.syncing ? 'Syncing mining history from the NKN open API…' : 'No mining rewards found in the last year.'}</div>`}</div>`;
}

// ---------- router ----------
let busy = false;
async function render(silent) {
  if (busy) return;
  busy = true;
  const h = location.hash.replace(/^#/, '') || '/';
  const [, page, arg] = h.split('/');
  document.querySelectorAll('nav a').forEach((a) => a.classList.toggle('on',
    a.dataset.nav === (page || 'home') || (a.dataset.nav === 'nodes' && page === 'node') || (a.dataset.nav === 'wallets' && page === 'wallet')));
  if (!silent) app.innerHTML = '<p class="muted pad">Loading…</p>';
  try {
    if (!page) await pageDashboard();
    else if (page === 'nodes') await pageNodes();
    else if (page === 'wallets') await pageWallets();
    else if (page === 'node' && arg) await pageNode(decodeURIComponent(arg));
    else if (page === 'wallet' && arg) await pageWallet(decodeURIComponent(arg));
    else app.innerHTML = '<div class="empty">Page not found. <a href="#/">Back to dashboard</a></div>';
  } catch (e) {
    if (!silent) app.innerHTML = `<div class="card"><div class="empty">Could not load: ${esc(e.message)}. <a href="#/">Back to dashboard</a></div></div>`;
  } finally {
    busy = false;
  }
}

// ---------- dialogs ----------
const dlg = $('#dlg');
let dlgSubmit = null;
let dlgBusy = 'Saving…';
function openDialog({ title, fields = [], text = '', ok = 'Save', busy = 'Saving…', danger = false, onSubmit }) {
  dlgBusy = busy;
  $('#dlg-title').textContent = title;
  $('#dlg-body').innerHTML = (text ? `<p>${text}</p>` : '') + fields.map((f) => `
    <label for="f-${f.name}">${esc(f.label)} ${f.optional ? '<span>(optional)</span>' : ''}</label>
    ${f.multi
      ? `<textarea id="f-${f.name}" name="${f.name}" rows="4" placeholder="${esc(f.placeholder || '')}" ${f.required ? 'required' : ''} autocomplete="off" spellcheck="false">${esc(f.value || '')}</textarea>`
      : `<input id="f-${f.name}" name="${f.name}" value="${esc(f.value || '')}" placeholder="${esc(f.placeholder || '')}" ${f.required ? 'required' : ''} ${f.max ? `maxlength="${f.max}"` : ''} autocomplete="off" spellcheck="false">`}
    ${f.hint ? `<div class="hint">${esc(f.hint)}</div>` : ''}`).join('');
  $('#dlg-err').textContent = '';
  const okBtn = $('#dlg-ok');
  okBtn.textContent = ok;
  okBtn.className = 'btn' + (danger ? ' danger' : '');
  okBtn.disabled = false;
  dlgSubmit = onSubmit;
  dlg.showModal();
  const first = $('#dlg-body input, #dlg-body textarea');
  if (first) first.focus();
}
$('#dlg-cancel').addEventListener('click', () => dlg.close());
$('#dlg-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const vals = Object.fromEntries(new FormData(e.target).entries());
  const okBtn = $('#dlg-ok');
  const label = okBtn.textContent;
  okBtn.disabled = true;
  okBtn.textContent = dlgBusy;
  $('#dlg-err').textContent = '';
  try {
    await dlgSubmit(vals);
    dlg.close();
    render(true);
  } catch (err) {
    $('#dlg-err').textContent = err.message;
    okBtn.disabled = false;
    okBtn.textContent = label;
  }
});

const nodeFields = (n = {}) => [
  { name: 'host', label: 'IP address', value: n.host ? n.host + (n.port && n.port !== 30003 ? ':' + n.port : '') : '', placeholder: '203.0.113.10', required: true, hint: 'Node JSON-RPC port 30003 is used by default; append :port if different.' },
  { name: 'name', label: 'Name', value: n.name, placeholder: 'e.g. node-01', optional: true, max: 64 },
  { name: 'region', label: 'Region', value: n.region, placeholder: 'e.g. US-East, Frankfurt, Home', optional: true, max: 64 },
];

const actions = {
  'add-node': () => openDialog({
    title: 'Add mining nodes', ok: 'Add nodes', busy: 'Checking nodes…',
    fields: [
      { name: 'host', label: 'IP addresses', multi: true, required: true, placeholder: '203.0.113.10\n203.0.113.11:30003',
        hint: 'One per line, or separated by commas. Port 30003 is used unless you add :port. This machine must be able to reach that port.' },
      { name: 'name', label: 'Name', placeholder: 'e.g. node-01', optional: true, max: 64, hint: 'Used when adding a single node. You can rename nodes later.' },
      { name: 'region', label: 'Region', placeholder: 'e.g. US-East, Frankfurt, Home', optional: true, max: 64 },
    ],
    onSubmit: async (v) => {
      const hosts = [...new Set(v.host.split(/[\s,;]+/).map((h) => h.trim()).filter(Boolean))];
      if (!hosts.length) throw new Error('Enter at least one IP address.');
      if (hosts.length > 200) throw new Error('Add at most 200 nodes at a time.');
      if (hosts.length === 1) { await api('POST', '/nodes', { host: hosts[0], name: v.name, region: v.region }); flash('Node added'); return; }
      const res = await Promise.allSettled(hosts.map((h) => api('POST', '/nodes', { host: h, region: v.region })));
      const failed = hosts.filter((_, i) => res[i].status === 'rejected');
      const added = hosts.length - failed.length;
      if (failed.length) {
        $('#f-host').value = failed.join('\n'); // leave only the ones to fix
        render(true);
        throw new Error(`${added} added. Not added: ${failed.map((h) => `${h} (${res[hosts.indexOf(h)].reason.message})`).join(', ')}`);
      }
      flash(`${added} nodes added`);
    },
  }),
  'edit-node': async (el) => {
    const { node } = await api('GET', '/nodes/' + el.dataset.id);
    openDialog({ title: 'Edit Node', fields: nodeFields(node), onSubmit: (v) => api('PUT', '/nodes/' + node.id, v) });
  },
  'del-node': (el) => openDialog({
    title: 'Remove Node', ok: 'Remove', danger: true,
    text: 'Remove this node from the portal? This does not affect the node itself.',
    onSubmit: async () => { await api('DELETE', '/nodes/' + el.dataset.id); if (el.dataset.back) location.hash = '#/'; },
  }),
  'add-wallet': () => openDialog({
    title: 'Add Mining Wallet', ok: 'Add Wallet',
    fields: [
      { name: 'address', label: 'Wallet address', placeholder: 'NKN…', required: true, hint: 'The beneficiary address your nodes mine to. Only the public address is needed. Never enter keys or passwords.' },
      { name: 'name', label: 'Name', placeholder: 'e.g. Main mining wallet', optional: true, max: 64 },
    ],
    onSubmit: async (v) => { await api('POST', '/wallets', v); flash('Wallet added. Loading its reward history…'); },
  }),
  'edit-wallet': (el) => openDialog({
    title: 'Rename Wallet', fields: [{ name: 'name', label: 'Name', value: el.dataset.name, optional: true, max: 64 }],
    onSubmit: (v) => api('PUT', '/wallets/' + el.dataset.id, v),
  }),
  'del-wallet': (el) => openDialog({
    title: 'Remove Wallet', ok: 'Remove', danger: true,
    text: 'Remove this wallet and its cached mining history from the portal?',
    onSubmit: async () => { await api('DELETE', '/wallets/' + el.dataset.id); if (el.dataset.back) location.hash = '#/'; },
  }),
  page: (el) => { pages[el.dataset.key] = (pages[el.dataset.key] || 0) + Number(el.dataset.dir); render(true); },
  'alerts-toggle': () => { alertsOpen = !alertsOpen; render(true); },
  range: (el) => { nodeRange = el.dataset.r; render(true); },
  sort: (el) => {
    const cols = el.dataset.t === 'nodes' ? NODE_COLS : WALLET_COLS;
    cycleSort(el.dataset.t, el.dataset.k, cols[el.dataset.k]?.num);
    render(true);
  },
};

document.addEventListener('click', (e) => {
  const c = e.target.closest('[data-copy]');
  if (c) {
    navigator.clipboard?.writeText(c.dataset.copy).then(() => flash('Copied'));
    return;
  }
  const el = e.target.closest('[data-action]');
  if (el && actions[el.dataset.action]) {
    e.preventDefault();
    Promise.resolve(actions[el.dataset.action](el)).catch((err) => flash(err.message));
  }
});

$('#refresh').addEventListener('click', async (e) => {
  e.target.disabled = true;
  try {
    await api('POST', '/refresh', {});
    flash('Checking all nodes…');
    setTimeout(() => render(true), 4000);
  } catch (err) {
    flash(err.message);
  } finally {
    setTimeout(() => (e.target.disabled = false), 4000);
  }
});

window.addEventListener('hashchange', () => { alertsOpen = false; for (const k in pages) delete pages[k]; render(); window.scrollTo(0, 0); });
setInterval(() => { if (!document.hidden && !dlg.open) render(true); }, REFRESH_MS);
render();
