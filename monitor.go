package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// nodeInterval is how often each node's RPC port is queried (set by -interval).
// Checks are spread across the interval rather than fired all at once.
var nodeInterval = 7 * time.Minute

// Polling intervals. Kept conservative: node RPC calls are small, the
// external APIs are rate-limited and change slowly.
const (
	neighborInterval = 10 * time.Minute // getneighbor returns ~200 entries; fetch it rarely
	retryDelay       = 3 * time.Second  // one retry before counting a check as missed
	failsToAlert     = 2                // consecutive missed checks before "unreachable"
	networkInterval  = 5 * time.Minute
	walletInterval   = 10 * time.Minute
	globalInterval   = 15 * time.Minute
	historyLen       = 120 // in-memory samples per node (at least the last hour) for live rates; full history is in SQLite
	lagWarnBlocks    = 10
	minNeighbors     = 5
)

// Status values reported for a node.
const (
	StPending      = "pending"
	StMining       = "mining"
	StSynced       = "synced"
	StSyncing      = "syncing"
	StWaitSync     = "waiting"
	StPruning      = "pruning"
	StGeneratingID = "generating_id"
	StUnreachable  = "unreachable"
	StError        = "error"
)

// NodeStatus is the live, in-memory status of a node.
type NodeStatus struct {
	Status       string  `json:"status"`
	Level        string  `json:"level"` // ok | warn | err
	Message      string  `json:"message,omitempty"`
	Version      string  `json:"version,omitempty"`
	PublicKey    string  `json:"publicKey,omitempty"`
	ChordID      string  `json:"chordId,omitempty"`
	Addr         string  `json:"addr,omitempty"`
	LedgerMode   string  `json:"ledgerMode,omitempty"`
	Height       int64   `json:"height"`
	Lag          int64   `json:"lag"`
	Uptime       int64   `json:"uptime"`
	RelayCount   uint64  `json:"relayCount"`
	RelayPerHour float64 `json:"relayPerHour"` // lifetime average (since node start)
	RelayRecent  float64 `json:"relayRecent"`  // per hour, over the last ~hour of samples
	Proposals    int64   `json:"proposals"`
	Neighbors    int     `json:"neighbors"`
	NeighborsOut int     `json:"neighborsOut"`
	Latency      int64   `json:"latencyMs"`
	LastSeen     int64   `json:"lastSeen"`
	LastCheck    int64   `json:"lastCheck"`
	Since        int64   `json:"since"` // when the current status began

	history []Sample
	nbList  []Neighbor
	nbAt    int64 // when the neighbor list was last fetched
	fails   int   // consecutive checks the node did not answer
}

// WalletStatus is the live status of a wallet.
type WalletStatus struct {
	Balance   int64  `json:"balance"`
	Updated   int64  `json:"updated"`
	Error     string `json:"error,omitempty"`
	Syncing   bool   `json:"syncing"`
	HistoryOK bool   `json:"historyOk"`
	Partial   bool   `json:"partial,omitempty"` // older rewards missing until openapi works again
}

// Network is global NKN network information.
type Network struct {
	Height       int64  `json:"height"`
	Version      string `json:"version"`
	GlobalNodes  int    `json:"globalNodes"`
	NodesSource  string `json:"nodesSource"`
	Price        Price  `json:"price"`
	Updated      int64  `json:"updated"`
	GlobalUpdate int64  `json:"globalUpdated"`
	dhtEstimates []float64
}

type Monitor struct {
	store *Store

	mu      sync.RWMutex
	nodes   map[string]*NodeStatus
	wallets map[string]*WalletStatus
	net     Network

	kick chan struct{}
}

func NewMonitor(s *Store) *Monitor {
	m := &Monitor{store: s, nodes: map[string]*NodeStatus{}, wallets: map[string]*WalletStatus{}, kick: make(chan struct{}, 1)}
	// Warm start from the last stored network snapshot so the UI has values
	// before the first external fetches complete.
	if x, ok := s.LastNetSample(); ok && time.Since(time.Unix(x.T, 0)) < 6*time.Hour {
		m.net.Height, m.net.Version, m.net.Updated = x.Height, x.Version, x.T
		m.net.GlobalNodes, m.net.NodesSource, m.net.GlobalUpdate = x.GlobalNodes, "cached", x.T
		m.net.Price = Price{USD: x.PriceUSD, Updated: x.T}
	}
	return m
}

// Run starts the background polling loops.
func (m *Monitor) Run(ctx context.Context) {
	go m.loop(ctx, networkInterval, m.pollNetwork)
	go m.loop(ctx, globalInterval, m.pollGlobalNodes)
	go m.loop(ctx, walletInterval, m.pollWallets)
	go m.loop(ctx, time.Hour, func(context.Context) { m.store.Prune() })
	go func() {
		t := time.NewTicker(nodeInterval)
		defer t.Stop()
		m.pollNodes(ctx, 0, false)
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				m.pollNodes(ctx, nodeInterval/2, false)
			case <-m.kick:
				m.pollNodes(ctx, 0, true)
			}
		}
	}()
}

func (m *Monitor) loop(ctx context.Context, every time.Duration, f func(context.Context)) {
	f(ctx)
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f(ctx)
		}
	}
}

// Refresh triggers an immediate node poll.
func (m *Monitor) Refresh() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// ---- nodes ----

// pollNodes checks every node, starting them evenly across `spread` so the
// requests don't all leave at once. withNeighbors forces a neighbor-list fetch.
func (m *Monitor) pollNodes(ctx context.Context, spread time.Duration, withNeighbors bool) {
	nodes := m.store.Nodes()
	sem := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, n := range nodes {
		if i > 0 && spread > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(spread / time.Duration(len(nodes))):
			}
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(n Node) {
			defer func() { <-sem; wg.Done() }()
			m.PollNode(ctx, n, withNeighbors)
		}(n)
	}
	wg.Wait()

	// forget removed nodes
	keep := map[string]bool{}
	for _, n := range nodes {
		keep[n.ID] = true
	}
	m.mu.Lock()
	for id := range m.nodes {
		if !keep[id] {
			delete(m.nodes, id)
		}
	}
	m.mu.Unlock()
}

// PollNode queries one node and updates its status. The neighbor list is
// fetched only every neighborInterval unless withNeighbors is set.
func (m *Monitor) PollNode(ctx context.Context, n Node, withNeighbors bool) {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	ep := nodeEndpoint(n)

	var st NodeState
	t0 := time.Now()
	err := rpcCall(ctx, ep, "getnodestate", nil, &st)
	var rpcErr *RPCError
	if err != nil && !errors.As(err, &rpcErr) && ctx.Err() == nil {
		// network error: retry once before counting the check as missed
		select {
		case <-ctx.Done():
		case <-time.After(retryDelay):
			t0 = time.Now()
			err = rpcCall(ctx, ep, "getnodestate", nil, &st)
		}
	}
	latency := time.Since(t0).Milliseconds()
	now := time.Now().Unix()

	m.mu.RLock()
	old := m.nodes[n.ID]
	m.mu.RUnlock()
	var nbs []Neighbor
	fetchedNb := false
	if err == nil && (withNeighbors || old == nil || old.nbList == nil || now-old.nbAt >= int64(neighborInterval/time.Second)) {
		if rpcCall(ctx, ep, "getneighbor", nil, &nbs) == nil {
			fetchedNb = true
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	prev := m.nodes[n.ID]
	if prev == nil {
		// first poll since start: warm up from the database
		id := m.store.NodeIdentity(n.ID)
		prev = &NodeStatus{Status: StPending, PublicKey: id.PublicKey, Version: id.Version, LastSeen: id.LastSeen}
		prev.history = m.store.Samples(n.ID, now-int64(historyLen)*int64(nodeInterval/time.Second), 0)
	}
	s := &NodeStatus{history: prev.history, LastSeen: prev.LastSeen, LastCheck: now, Since: prev.Since,
		nbList: prev.nbList, nbAt: prev.nbAt, Neighbors: prev.Neighbors, NeighborsOut: prev.NeighborsOut}
	// keep last known identity while unreachable
	s.Version, s.PublicKey, s.ChordID, s.Addr, s.LedgerMode = prev.Version, prev.PublicKey, prev.ChordID, prev.Addr, prev.LedgerMode
	s.Height, s.Proposals, s.RelayCount = prev.Height, prev.Proposals, prev.RelayCount

	sample := Sample{T: now}
	switch {
	case err == nil:
		s.LastSeen = now
		s.Latency = latency
		s.Version, s.PublicKey, s.ChordID, s.Addr, s.LedgerMode = st.Version, st.PublicKey, st.ID, st.Addr, st.LedgerMode
		s.Height, s.Uptime, s.RelayCount, s.Proposals = st.Height, st.Uptime, st.RelayMessageCount, st.ProposalSubmitted
		if st.Uptime > 0 {
			s.RelayPerHour = float64(st.RelayMessageCount) / float64(st.Uptime) * 3600
		}
		if fetchedNb {
			s.Neighbors, s.NeighborsOut, s.nbList, s.nbAt = len(nbs), 0, nbs, now
			for _, nb := range nbs {
				if nb.IsOutbound {
					s.NeighborsOut++
				}
			}
			if est, ok := estimateNodesDHT(st.ID, nbs); ok {
				m.addDHTEstimate(est)
			}
		}
		s.Status = syncStatus(st.SyncState)
		sample = Sample{T: now, OK: true, Height: st.Height, Relay: st.RelayMessageCount, Nb: s.Neighbors, Uptime: st.Uptime}
		if st.PublicKey != prev.PublicKey || st.Version != prev.Version || now-prev.LastSeen > 600 || prev.Status == StPending {
			m.store.SetNodeIdentity(n.ID, NodeIdentity{PublicKey: st.PublicKey, Version: st.Version, LastSeen: now})
		}
	case errors.As(err, &rpcErr):
		msg := strings.ToLower(rpcErr.Message + " " + rpcErr.Data)
		if strings.Contains(msg, "id") && (strings.Contains(msg, "generat") || strings.Contains(msg, "null")) {
			s.Status = StGeneratingID
			s.Message = "Node is generating its ID (waiting for the ID generation transaction to be confirmed)"
		} else {
			s.Status = StError
			s.Message = rpcErr.Error()
		}
		s.LastSeen = now
	default:
		s.fails = prev.fails + 1
		if s.fails >= failsToAlert || prev.Status == StPending || prev.Status == StUnreachable {
			s.Status = StUnreachable
			s.Message = describeNetErr(err)
		} else {
			// a single missed check: keep the last known state, note it quietly
			s.Status = prev.Status
			s.Uptime, s.RelayPerHour, s.Latency = prev.Uptime, prev.RelayPerHour, prev.Latency
			s.Message = "Missed the last check (" + strings.ToLower(describeNetErr(err)) + "); will check again"
		}
	}

	sample.Status = s.Status
	if err := m.store.AddSample(n.ID, sample); err != nil {
		log.Printf("save sample: %v", err)
	}
	s.history = append(s.history, sample)
	if len(s.history) > historyLen {
		s.history = s.history[len(s.history)-historyLen:]
	}
	s.RelayRecent = recentRelayRate(s.history)
	if s.Status != prev.Status || s.Since == 0 {
		s.Since = now
	}
	m.nodes[n.ID] = s
	m.evaluate(s)
}

func syncStatus(s string) string {
	switch s {
	case "PERSIST_FINISHED":
		return StMining
	case "SYNC_FINISHED":
		return StSynced
	case "SYNC_STARTED":
		return StSyncing
	case "WAIT_FOR_SYNCING":
		return StWaitSync
	case "PRUNING_DB":
		return StPruning
	default:
		return strings.ToLower(s)
	}
}

func describeNetErr(err error) string {
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return "Timed out connecting to the node RPC port"
	}
	msg := err.Error()
	switch {
	case strings.Contains(msg, "connection refused"):
		return "Connection refused: nknd is not running or RPC port is closed"
	case strings.Contains(msg, "no such host"):
		return "Hostname could not be resolved"
	case strings.Contains(msg, "no route to host"), strings.Contains(msg, "network is unreachable"):
		return "Host is unreachable"
	}
	return msg
}

// recentRelayRate computes messages relayed per hour over the last ~hour of
// successful samples, ignoring node restarts (counter resets).
func recentRelayRate(h []Sample) float64 {
	var last *Sample
	for i := len(h) - 1; i >= 0; i-- {
		if h[i].OK {
			last = &h[i]
			break
		}
	}
	if last == nil {
		return 0
	}
	var first *Sample
	for i := len(h) - 1; i >= 0; i-- {
		x := &h[i]
		if !x.OK {
			continue
		}
		if x.Uptime > last.Uptime || x.Relay > last.Relay { // restart in between
			break
		}
		first = x
		if last.T-x.T >= 3600 {
			break
		}
	}
	if first == nil || first == last || last.T == first.T {
		return 0
	}
	return float64(last.Relay-first.Relay) / float64(last.T-first.T) * 3600
}

// evaluate sets level and warning message based on status and network info.
// Caller holds m.mu.
func (m *Monitor) evaluate(s *NodeStatus) {
	netH := m.net.Height
	if s.Height > netH {
		netH = s.Height
	}
	s.Lag = 0
	switch s.Status {
	case StUnreachable, StError:
		s.Level = "err"
		return
	case StGeneratingID, StSyncing, StWaitSync, StPruning, StSynced, StPending:
		s.Level = "warn"
		if s.Message == "" {
			s.Message = map[string]string{
				StSyncing:  "Node is syncing blocks; it will not mine until fully synced",
				StWaitSync: "Node is waiting to start syncing",
				StPruning:  "Node is pruning its database",
				StSynced:   "Synced but not yet persisting blocks",
				StPending:  "Waiting for first check",
			}[s.Status]
		}
		if netH > 0 && s.Height > 0 {
			s.Lag = netH - s.Height
		}
		return
	}
	s.Level = "ok"
	if s.Status != StMining {
		s.Level = "warn"
		s.Message = "Unknown sync state: " + s.Status
	}
	var warns []string
	if netH > 0 && s.Height > 0 {
		s.Lag = netH - s.Height
		if s.Lag > lagWarnBlocks {
			warns = append(warns, itoa(s.Lag)+" blocks behind the network")
		}
	}
	if s.Neighbors < minNeighbors {
		warns = append(warns, "only "+itoa(int64(s.Neighbors))+" neighbors")
	}
	if len(warns) > 0 {
		s.Level = "warn"
		s.Message = strings.ToUpper(warns[0][:1]) + strings.Join(warns, "; ")[1:]
	}
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

// ---- network ----

func (m *Monitor) pollNetwork(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	var st NodeState
	if err := seedCall(ctx, "getnodestate", nil, &st); err != nil {
		log.Printf("network: seed nodes unreachable: %v", err)
	}
	price, perr := fetchPrice(ctx)
	if perr != nil {
		log.Printf("price: %v", perr)
	}
	m.mu.Lock()
	if st.Height > 0 {
		m.net.Height = st.Height
		m.net.Version = st.Version
		m.net.Updated = time.Now().Unix()
	}
	if perr == nil {
		m.net.Price = price
	}
	for _, s := range m.nodes {
		m.evaluate(s)
	}
	m.mu.Unlock()

	m.mu.RLock()
	g, _ := m.globalNodes()
	snap := NetSample{T: time.Now().Unix(), Height: m.net.Height, Version: m.net.Version, GlobalNodes: g, PriceUSD: m.net.Price.USD}
	m.mu.RUnlock()
	if snap.Height > 0 {
		if err := m.store.AddNetSample(snap); err != nil {
			log.Printf("save network sample: %v", err)
		}
	}

	// Seed neighbors also feed the DHT size estimate (fallback for nknscan).
	if st.ID != "" {
		var nbs []Neighbor
		if seedCall(ctx, "getneighbor", nil, &nbs) == nil {
			if est, ok := estimateNodesDHT(st.ID, nbs); ok {
				m.mu.Lock()
				m.addDHTEstimate(est)
				m.mu.Unlock()
			}
		}
	}
}

// addDHTEstimate keeps a rolling window of estimates. Caller holds m.mu.
func (m *Monitor) addDHTEstimate(e float64) {
	m.net.dhtEstimates = append(m.net.dhtEstimates, e)
	if len(m.net.dhtEstimates) > 200 {
		m.net.dhtEstimates = m.net.dhtEstimates[len(m.net.dhtEstimates)-200:]
	}
}

func (m *Monitor) pollGlobalNodes(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	n, err := fetchGlobalNodesNknscan(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err == nil && n > 0 {
		m.net.GlobalNodes, m.net.NodesSource, m.net.GlobalUpdate = n, "nknscan.net", time.Now().Unix()
		return
	}
	log.Printf("global nodes: %v (falling back to DHT estimate)", err)
}

// globalNodes returns the best available global node count. Caller holds m.mu (read).
func (m *Monitor) globalNodes() (int, string) {
	if m.net.GlobalNodes > 0 && time.Since(time.Unix(m.net.GlobalUpdate, 0)) < 2*time.Hour {
		return m.net.GlobalNodes, m.net.NodesSource
	}
	if len(m.net.dhtEstimates) == 0 {
		return m.net.GlobalNodes, m.net.NodesSource
	}
	xs := append([]float64(nil), m.net.dhtEstimates...)
	sort.Float64s(xs)
	return int(xs[len(xs)/2] + 0.5), "DHT estimate"
}

// ---- wallets ----

func (m *Monitor) pollWallets(ctx context.Context) {
	for _, w := range m.store.Wallets() {
		m.PollWallet(ctx, w.Address)
	}
	keep := map[string]bool{}
	for _, w := range m.store.Wallets() {
		keep[w.Address] = true
	}
	m.mu.Lock()
	for a := range m.wallets {
		if !keep[a] {
			delete(m.wallets, a)
		}
	}
	m.mu.Unlock()
}

// PollWallet updates balance and syncs mining history for one wallet.
func (m *Monitor) PollWallet(ctx context.Context, addr string) {
	ctx, cancel := context.WithTimeout(ctx, 7*time.Minute) // a long nknscan catch-up is slow on purpose
	defer cancel()
	m.mu.Lock()
	ws := m.wallets[addr]
	if ws == nil {
		ws = &WalletStatus{}
		m.wallets[addr] = ws
	}
	if ws.Syncing {
		m.mu.Unlock()
		return
	}
	ws.Syncing = true
	m.mu.Unlock()

	// Prefer the user's own healthy nodes for balance queries.
	var eps []string
	m.mu.RLock()
	for _, n := range m.store.Nodes() {
		if s := m.nodes[n.ID]; s != nil && s.Status == StMining {
			eps = append(eps, nodeEndpoint(n))
			if len(eps) == 2 {
				break
			}
		}
	}
	m.mu.RUnlock()

	bal, berr := fetchBalance(ctx, eps, addr)
	known, knownHeight := m.store.LatestReward(addr)
	partial := m.store.WalletPartial(addr)
	if partial {
		known = "" // read everything again to fill in what nknscan left out
	}
	// Up to 10000 transactions within a year; stops early at the newest known one.
	rewards, rerr := fetchRewards(ctx, addr, known, 50)
	if rerr == nil {
		partial = false
	} else if rs, truncated, serr := fetchRewardsNknscan(ctx, addr, knownHeight); serr == nil {
		log.Printf("wallet history: %v; used nknscan.net instead (%d new rewards)", rerr, len(rs))
		rewards, rerr = rs, nil
		partial = partial || truncated
	} else {
		rerr = fmt.Errorf("%w; backup source: %v", rerr, serr)
	}
	// Only merge complete fetches: a partial page run would leave a gap,
	// since the next sync stops at the newest known tx.
	if rerr == nil {
		if err := m.store.InsertRewards(addr, rewards, partial); err != nil {
			log.Printf("save rewards: %v", err)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	ws.Syncing = false
	ws.Error = ""
	ws.Partial = partial
	if berr == nil {
		ws.Balance, ws.Updated = bal, time.Now().Unix()
	} else {
		ws.Error = "Balance not updated: " + berr.Error()
	}
	if rerr != nil {
		if ws.Error != "" {
			ws.Error += "; "
		}
		ws.Error += "Mining history not updated: " + rerr.Error()
	} else {
		ws.HistoryOK = true
	}
}
