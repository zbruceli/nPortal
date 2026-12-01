package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
)

type API struct {
	store *Store
	mon   *Monitor
	ctx   context.Context
}

func (a *API) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/overview", a.overview)
	mux.HandleFunc("POST /api/refresh", a.refresh)
	mux.HandleFunc("GET /api/network/history", a.networkHistory)
	mux.HandleFunc("POST /api/nodes", a.addNode)
	mux.HandleFunc("GET /api/nodes/{id}", a.nodeDetail)
	mux.HandleFunc("PUT /api/nodes/{id}", a.updateNode)
	mux.HandleFunc("DELETE /api/nodes/{id}", a.deleteNode)
	mux.HandleFunc("POST /api/wallets", a.addWallet)
	mux.HandleFunc("GET /api/wallets/{addr}", a.walletDetail)
	mux.HandleFunc("PUT /api/wallets/{addr}", a.updateWallet)
	mux.HandleFunc("DELETE /api/wallets/{addr}", a.deleteWallet)
}

func writeJSONResp(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSONResp(w, code, map[string]string{"error": msg})
}

func readBody(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(v)
}

func storeErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNotFound):
		writeErr(w, 404, "not found")
	case errors.Is(err, errExists):
		writeErr(w, 409, "already exists")
	default:
		writeErr(w, 500, err.Error())
	}
}

func clean(s string, max int) string {
	s = strings.TrimSpace(s)
	if len(s) > max {
		s = s[:max]
	}
	return s
}

// ---- view models ----

type nodeView struct {
	Node
	NodeStatus
	Display    string `json:"display"`
	Rewards30  int64  `json:"rewards30d"`
	Blocks30   int    `json:"blocks30d"`
	LastReward int64  `json:"lastReward"`
}

type walletView struct {
	Wallet
	WalletStatus
	Rewards30  int64 `json:"rewards30d"`
	Blocks30   int   `json:"blocks30d"`
	LastReward int64 `json:"lastReward"`
}

type alert struct {
	Level   string `json:"level"`
	Kind    string `json:"kind"`
	ID      string `json:"id"`
	Name    string `json:"name"`
	Status  string `json:"status"`
	Message string `json:"message"`
	Since   int64  `json:"since"`
}

func displayName(n Node) string {
	if n.Name != "" {
		return n.Name
	}
	return n.Host
}

func walletName(w Wallet) string {
	if w.Name != "" {
		return w.Name
	}
	return w.Address
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func cutoff30() int64 { return time.Now().Add(-30 * 24 * time.Hour).Unix() }

// nodeView merges config, live status and reward aggregates. Caller holds a.mon.mu (read).
func (a *API) nodeView(n Node, bySigner map[string]RewardAgg) nodeView {
	v := nodeView{Node: n, Display: displayName(n)}
	if s := a.mon.nodes[n.ID]; s != nil {
		v.NodeStatus = *s
	} else {
		id := a.store.NodeIdentity(n.ID)
		v.NodeStatus = NodeStatus{Status: StPending, Level: "warn", Message: "Waiting for first check", PublicKey: id.PublicKey, Version: id.Version, LastSeen: id.LastSeen}
	}
	if v.PublicKey != "" {
		ag := bySigner[v.PublicKey]
		v.Rewards30, v.Blocks30, v.LastReward = ag.Amount, ag.Blocks, ag.Last
	}
	return v
}

type rewardView struct {
	Reward
	NodeID   string `json:"nodeId,omitempty"`
	NodeName string `json:"nodeName,omitempty"`
}

// nodesByKey maps node public keys to configured nodes. Caller holds a.mon.mu (read).
func (a *API) nodesByKey() map[string]Node {
	out := map[string]Node{}
	for _, n := range a.store.Nodes() {
		pk := ""
		if s := a.mon.nodes[n.ID]; s != nil {
			pk = s.PublicKey
		}
		if pk == "" {
			pk = a.store.NodeIdentity(n.ID).PublicKey
		}
		if pk != "" {
			out[pk] = n
		}
	}
	return out
}

// labelRewards attaches the user's node name to each reward by signer key.
func (a *API) labelRewards(rs []Reward, byKey map[string]Node) []rewardView {
	out := make([]rewardView, len(rs))
	for i, r := range rs {
		out[i].Reward = r
		if n, ok := byKey[r.Signer]; ok {
			out[i].NodeID, out[i].NodeName = n.ID, displayName(n)
		}
	}
	return out
}

func (a *API) overview(w http.ResponseWriter, r *http.Request) {
	cut := cutoff30()
	bySigner := a.store.RewardAggregates("signer", cut)
	byWallet := a.store.RewardAggregates("wallet", cut)
	daily := a.store.Daily("", "")
	recent := a.store.RecentRewards(7)
	nodes := a.store.Nodes()
	walletsCfg := a.store.Wallets()

	a.mon.mu.RLock()
	defer a.mon.mu.RUnlock()

	views := []nodeView{}
	var alerts []alert
	online, mining := 0, 0
	for _, n := range nodes {
		v := a.nodeView(n, bySigner)
		if v.Status != StUnreachable && v.Status != StPending {
			online++
		}
		if v.Status == StMining {
			mining++
		}
		if v.Level != "ok" && v.Status != StPending {
			alerts = append(alerts, alert{Level: v.Level, Kind: "node", ID: n.ID, Name: v.Display, Status: v.Status, Message: v.Message, Since: v.Since})
		}
		views = append(views, v)
	}

	wallets := []walletView{}
	var total, income int64
	blocks := 0
	for _, wl := range walletsCfg {
		v := walletView{Wallet: wl}
		if s := a.mon.wallets[wl.Address]; s != nil {
			v.WalletStatus = *s
			if s.Error != "" {
				alerts = append(alerts, alert{Level: "warn", Kind: "wallet", ID: wl.Address, Name: walletName(wl), Status: "error", Message: s.Error})
			}
		} else {
			v.Syncing = true
		}
		ag := byWallet[wl.Address]
		v.Rewards30, v.Blocks30, v.LastReward = ag.Amount, ag.Blocks, ag.Last
		total += v.Balance
		income += ag.Amount
		blocks += ag.Blocks
		wallets = append(wallets, v)
	}
	sort.SliceStable(alerts, func(i, j int) bool { return alerts[i].Level == "err" && alerts[j].Level != "err" })

	g, src := a.mon.globalNodes()
	netw := a.mon.net
	netw.GlobalNodes, netw.NodesSource = g, src

	writeJSONResp(w, 200, map[string]any{
		"now":     time.Now().Unix(),
		"network": netw,
		"nodes":   views,
		"wallets": wallets,
		"alerts":  orEmpty(alerts),
		"recent":  a.labelRewards(recent, a.nodesByKey()),
		"summary": map[string]any{
			"nodes":        len(views),
			"online":       online,
			"mining":       mining,
			"income30d":    income,
			"blocks30d":    blocks,
			"totalBalance": total,
			"daily":        daily,
		},
	})
}

// chart ranges for node history: lookback and bucket size (keeps ≤ ~300 points)
var ranges = map[string][2]int64{
	"24h": {86400, 120},
	"7d":  {7 * 86400, 1800},
	"30d": {30 * 86400, 7200},
}

func (a *API) nodeDetail(w http.ResponseWriter, r *http.Request) {
	n, ok := a.store.Node(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "node not found")
		return
	}
	rng := r.URL.Query().Get("range")
	if _, ok := ranges[rng]; !ok {
		rng = "24h"
	}
	spec := ranges[rng]
	hist := a.store.Samples(n.ID, time.Now().Unix()-spec[0], spec[1])
	bySigner := a.store.RewardAggregates("signer", cutoff30())

	a.mon.mu.RLock()
	v := a.nodeView(n, bySigner)
	var nbs []Neighbor
	if s := a.mon.nodes[n.ID]; s != nil {
		nbs = s.nbList
	}
	netw := a.mon.net
	a.mon.mu.RUnlock()

	var rewards []Reward
	var daily []day
	beneficiary := ""
	if v.PublicKey != "" {
		rewards = a.store.SignerRewards(v.PublicKey, 1000)
		daily = a.store.Daily("", v.PublicKey)
		beneficiary = a.store.Beneficiary(v.PublicKey)
	} else {
		daily = make([]day, 0)
	}
	writeJSONResp(w, 200, map[string]any{
		"node":        v,
		"range":       rng,
		"history":     orEmpty(hist),
		"neighbors":   orEmpty(nbs),
		"rewards":     orEmpty(rewards),
		"daily":       daily,
		"beneficiary": beneficiary,
		"network":     netw,
	})
}

const walletPageSize = 20 // matches the UI page size

func (a *API) walletDetail(w http.ResponseWriter, r *http.Request) {
	wl, ok := a.store.Wallet(r.PathValue("addr"))
	if !ok {
		writeErr(w, 404, "wallet not found")
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 0 {
		page = 0
	}
	cut := cutoff30()
	ag := a.store.RewardAggregates("wallet", cut)[wl.Address]
	rewards := a.store.WalletRewards(wl.Address, walletPageSize, page*walletPageSize)
	signers := a.store.WalletSignerAggregates(wl.Address, cut)
	daily := a.store.Daily(wl.Address, "")

	a.mon.mu.RLock()
	defer a.mon.mu.RUnlock()
	v := walletView{Wallet: wl, Rewards30: ag.Amount, Blocks30: ag.Blocks, LastReward: ag.Last}
	if s := a.mon.wallets[wl.Address]; s != nil {
		v.WalletStatus = *s
	} else {
		v.Syncing = true
	}
	byKey := a.nodesByKey()
	type nodeSum struct {
		Signer   string `json:"pk"`
		NodeID   string `json:"nodeId,omitempty"`
		NodeName string `json:"nodeName,omitempty"`
		Amount   int64  `json:"a"`
		Blocks   int    `json:"n"`
		Last     int64  `json:"last"`
	}
	sums := []nodeSum{}
	for _, s := range signers {
		x := nodeSum{Signer: s.Key, Amount: s.Amount, Blocks: s.Blocks, Last: s.Last}
		if n, ok := byKey[s.Key]; ok {
			x.NodeID, x.NodeName = n.ID, displayName(n)
		}
		sums = append(sums, x)
	}
	writeJSONResp(w, 200, map[string]any{
		"wallet":   v,
		"rewards":  a.labelRewards(rewards, byKey),
		"total":    ag.Total,
		"page":     page,
		"pageSize": walletPageSize,
		"daily":    daily,
		"bySigner": sums,
		"price":    a.mon.net.Price,
	})
}

// networkHistory returns daily network snapshots (global nodes, price, height).
func (a *API) networkHistory(w http.ResponseWriter, r *http.Request) {
	writeJSONResp(w, 200, orEmpty(a.store.NetHistory(time.Now().Add(-90*24*time.Hour).Unix())))
}

// ---- mutations ----

type nodeInput struct {
	Host   string `json:"host"`
	Name   string `json:"name"`
	Region string `json:"region"`
}

func (in nodeInput) toNode() (Node, error) {
	host, port, err := parseHostPort(in.Host, 30003)
	if err != nil {
		return Node{}, err
	}
	return Node{Host: host, Port: port, Name: clean(in.Name, 64), Region: clean(in.Region, 64)}, nil
}

func (a *API) addNode(w http.ResponseWriter, r *http.Request) {
	var in nodeInput
	if err := readBody(r, &in); err != nil {
		writeErr(w, 400, "invalid JSON")
		return
	}
	n, err := in.toNode()
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	n, err = a.store.AddNode(n)
	if err != nil {
		storeErr(w, err)
		return
	}
	a.mon.PollNode(r.Context(), n, true) // quick first check (bounded by RPC timeout)
	writeJSONResp(w, 201, n)
}

func (a *API) updateNode(w http.ResponseWriter, r *http.Request) {
	var in nodeInput
	if err := readBody(r, &in); err != nil {
		writeErr(w, 400, "invalid JSON")
		return
	}
	n, err := in.toNode()
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	old, ok := a.store.Node(r.PathValue("id"))
	if !ok {
		writeErr(w, 404, "not found")
		return
	}
	n.ID = old.ID
	if n, err = a.store.UpdateNode(n); err != nil {
		storeErr(w, err)
		return
	}
	if old.Host != n.Host || old.Port != n.Port {
		a.mon.mu.Lock()
		delete(a.mon.nodes, n.ID) // new address: start fresh history
		a.mon.mu.Unlock()
		a.mon.PollNode(r.Context(), n, true)
	}
	writeJSONResp(w, 200, n)
}

func (a *API) deleteNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := a.store.DeleteNode(id); err != nil {
		storeErr(w, err)
		return
	}
	a.mon.mu.Lock()
	delete(a.mon.nodes, id)
	a.mon.mu.Unlock()
	writeJSONResp(w, 200, map[string]bool{"ok": true})
}

type walletInput struct {
	Address string `json:"address"`
	Name    string `json:"name"`
}

func (a *API) addWallet(w http.ResponseWriter, r *http.Request) {
	var in walletInput
	if err := readBody(r, &in); err != nil {
		writeErr(w, 400, "invalid JSON")
		return
	}
	in.Address = strings.TrimSpace(in.Address)
	if !validWalletAddress(in.Address) {
		writeErr(w, 400, "invalid NKN wallet address (expected NKN… 36 characters)")
		return
	}
	wl, err := a.store.AddWallet(Wallet{Address: in.Address, Name: clean(in.Name, 64)})
	if err != nil {
		storeErr(w, err)
		return
	}
	go a.mon.PollWallet(a.ctx, wl.Address) // history sync can take a while
	writeJSONResp(w, 201, wl)
}

func (a *API) updateWallet(w http.ResponseWriter, r *http.Request) {
	var in walletInput
	if err := readBody(r, &in); err != nil {
		writeErr(w, 400, "invalid JSON")
		return
	}
	wl, err := a.store.UpdateWallet(r.PathValue("addr"), clean(in.Name, 64))
	if err != nil {
		storeErr(w, err)
		return
	}
	writeJSONResp(w, 200, wl)
}

func (a *API) deleteWallet(w http.ResponseWriter, r *http.Request) {
	addr := r.PathValue("addr")
	if err := a.store.DeleteWallet(addr); err != nil {
		storeErr(w, err)
		return
	}
	a.mon.mu.Lock()
	delete(a.mon.wallets, addr)
	a.mon.mu.Unlock()
	writeJSONResp(w, 200, map[string]bool{"ok": true})
}

func (a *API) refresh(w http.ResponseWriter, r *http.Request) {
	a.mon.Refresh()
	go a.mon.pollWallets(a.ctx)
	writeJSONResp(w, 202, map[string]bool{"ok": true})
}
