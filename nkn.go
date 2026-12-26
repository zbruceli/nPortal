package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Public mainnet seed RPC nodes, used for network height/version, wallet
// balances and as a fallback when none of the user's nodes are reachable.
var seedRPCs = []string{
	"http://mainnet-seed-0001.nkn.org:30003",
	"http://mainnet-seed-0002.nkn.org:30003",
	"http://mainnet-seed-0003.nkn.org:30003",
	"http://mainnet-seed-0004.nkn.org:30003",
	"http://mainnet-seed-0005.nkn.org:30003",
	"http://mainnet-seed-0006.nkn.org:30003",
}

const (
	priceURL    = "https://api.coingecko.com/api/v3/simple/price?ids=nkn&vs_currencies=usd&include_24hr_change=true"
	userAgent   = "nportal/1.0"
	nknDecimals = 1e8
)

var openAPI = "https://openapi.nkn.org/api/v1"

var (
	nodeClient = &http.Client{Timeout: 6 * time.Second}
	webClient  = &http.Client{Timeout: 20 * time.Second}
)

// RPCError is an error returned by an NKN node in the JSON-RPC response.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    string `json:"data"`
}

func (e *RPCError) Error() string {
	msg := e.Message
	if e.Data != "" {
		msg += ": " + e.Data
	}
	return fmt.Sprintf("rpc error %d: %s", e.Code, msg)
}

func rpcCall(ctx context.Context, endpoint, method string, params any, out any) error {
	if params == nil {
		params = map[string]any{}
	}
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := nodeClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var r struct {
		Result json.RawMessage `json:"result"`
		Error  *RPCError       `json:"error"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&r); err != nil {
		return fmt.Errorf("bad response (HTTP %d)", resp.StatusCode)
	}
	if r.Error != nil {
		return r.Error
	}
	return json.Unmarshal(r.Result, out)
}

func nodeEndpoint(n Node) string {
	return "http://" + net.JoinHostPort(n.Host, strconv.Itoa(n.Port))
}

// NodeState is the result of the getnodestate RPC.
type NodeState struct {
	Addr              string `json:"addr"`
	CurrTimeStamp     int64  `json:"currTimeStamp"`
	Height            int64  `json:"height"`
	ID                string `json:"id"`
	LedgerMode        string `json:"ledgerMode"`
	ProposalSubmitted int64  `json:"proposalSubmitted"`
	ProtocolVersion   int    `json:"protocolVersion"`
	PublicKey         string `json:"publicKey"`
	RelayMessageCount uint64 `json:"relayMessageCount"`
	SyncState         string `json:"syncState"`
	Uptime            int64  `json:"uptime"`
	Version           string `json:"version"`
}

// Neighbor is one entry of the getneighbor RPC.
type Neighbor struct {
	Addr          string `json:"addr"`
	ConnTime      int64  `json:"connTime"`
	Height        int64  `json:"height"`
	ID            string `json:"id"`
	IsOutbound    bool   `json:"isOutbound"`
	LedgerMode    string `json:"ledgerMode"`
	PublicKey     string `json:"publicKey"`
	RoundTripTime int64  `json:"roundTripTime"`
	SyncState     string `json:"syncState"`
}

// seedCall tries the seed RPC nodes in turn until one answers.
func seedCall(ctx context.Context, method string, params any, out any) error {
	return seedCallFrom(ctx, 0, method, params, out)
}

// seedCallFrom starts at the i-th seed, to spread many calls over all of them.
func seedCallFrom(ctx context.Context, i int, method string, params any, out any) error {
	var last error
	for k := range seedRPCs {
		if err := rpcCall(ctx, seedRPCs[(i+k)%len(seedRPCs)], method, params, out); err != nil {
			last = err
			continue
		}
		return nil
	}
	return last
}

// Balance returns a wallet balance in 1e-8 NKN units.
func fetchBalance(ctx context.Context, endpoints []string, addr string) (int64, error) {
	var r struct {
		Amount string `json:"amount"`
	}
	var err error
	for _, ep := range endpoints {
		if err = rpcCall(ctx, ep, "getbalancebyaddr", map[string]string{"address": addr}, &r); err == nil {
			return parseNKN(r.Amount)
		}
	}
	if err = seedCall(ctx, "getbalancebyaddr", map[string]string{"address": addr}, &r); err == nil {
		return parseNKN(r.Amount)
	}
	if bal, serr := fetchBalanceNknscan(ctx, addr); serr == nil {
		return bal, nil
	}
	return 0, err
}

func parseNKN(s string) (int64, error) {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return 0, fmt.Errorf("bad amount %q", s)
	}
	r.Mul(r, big.NewRat(nknDecimals, 1))
	f, _ := r.Float64()
	return int64(math.Round(f)), nil
}

func getWeb(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json, text/html")
	resp, err := webClient.Do(req)
	if err != nil {
		// These errors can reach the UI: name the site, not the whole URL.
		var ue *url.Error
		if errors.As(err, &ue) {
			if ue.Timeout() {
				return nil, fmt.Errorf("%s timed out", req.URL.Host)
			}
			err = ue.Err
		}
		return nil, fmt.Errorf("%s: %w", req.URL.Host, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s returned HTTP %d", req.URL.Host, resp.StatusCode)
	}
	return b, nil
}

// Price is the current NKN market price.
type Price struct {
	USD       float64 `json:"usd"`
	Change24h float64 `json:"change24h"`
	Updated   int64   `json:"updated"`
}

func fetchPrice(ctx context.Context) (Price, error) {
	b, err := getWeb(ctx, priceURL)
	if err != nil {
		return Price{}, err
	}
	var r struct {
		NKN struct {
			USD    float64 `json:"usd"`
			Change float64 `json:"usd_24h_change"`
		} `json:"nkn"`
	}
	if err := json.Unmarshal(b, &r); err != nil || r.NKN.USD == 0 {
		return Price{}, errors.New("price unavailable")
	}
	return Price{USD: r.NKN.USD, Change24h: r.NKN.Change, Updated: time.Now().Unix()}, nil
}

var nknscanNodesRe = regexp.MustCompile(`id="s-nodes"[^>]*>[^0-9<]*([0-9][0-9,]*)`)
var nknscanNodesRe2 = regexp.MustCompile(`Nodes \(estimated\)[^0-9]{0,200}?([0-9][0-9,]*)`)

// fetchGlobalNodesNknscan reads the estimated mainnet node count shown on nknscan.net.
func fetchGlobalNodesNknscan(ctx context.Context) (int, error) {
	b, err := getWeb(ctx, nknscanBase+"/nodes")
	if err != nil {
		return 0, err
	}
	m := nknscanNodesRe.FindSubmatch(b)
	if m == nil {
		m = nknscanNodesRe2.FindSubmatch(b)
	}
	if m == nil {
		return 0, errors.New("node count not found on nknscan")
	}
	return strconv.Atoi(strings.ReplaceAll(string(m[1]), ",", ""))
}

// estimateNodesDHT estimates the network size from the density of node IDs
// around a node on the 256-bit Chord ring: with N uniformly spread IDs, the k
// nearest successors and predecessors span about 2k/N of the ring.
func estimateNodesDHT(selfID string, neighbors []Neighbor) (float64, bool) {
	const k = 4
	self, ok := new(big.Int).SetString(selfID, 16)
	if !ok || len(neighbors) < 2*k {
		return 0, false
	}
	ring := new(big.Int).Lsh(big.NewInt(1), 256)
	var cw, ccw []*big.Int
	for _, n := range neighbors {
		id, ok := new(big.Int).SetString(n.ID, 16)
		if !ok {
			continue
		}
		d := new(big.Int).Sub(id, self)
		d.Mod(d, ring)
		cw = append(cw, d)
		ccw = append(ccw, new(big.Int).Sub(ring, d))
	}
	kth := func(xs []*big.Int) *big.Int {
		// partial selection of the k-th smallest
		for i := 0; i < k; i++ {
			m := i
			for j := i + 1; j < len(xs); j++ {
				if xs[j].Cmp(xs[m]) < 0 {
					m = j
				}
			}
			xs[i], xs[m] = xs[m], xs[i]
		}
		return xs[k-1]
	}
	span := new(big.Int).Add(kth(cw), kth(ccw))
	if span.Sign() == 0 {
		return 0, false
	}
	frac, _ := new(big.Rat).SetFrac(span, ring).Float64()
	return 2 * k / frac, true
}

// fetchRewards pulls coinbase transactions of a wallet from the NKN open API,
// newest first, stopping at the first already-known tx or the retention cutoff.
func fetchRewards(ctx context.Context, addr, knownTx string, maxPages int) ([]Reward, error) {
	cutoff := time.Now().Add(-rewardFetchSpan).Unix()
	var out []Reward
	for page := 1; page <= maxPages; page++ {
		u := fmt.Sprintf("%s/addresses/%s/transactions?per_page=200&page=%d", openAPI, url.PathEscape(addr), page)
		b, err := getWeb(ctx, u)
		if err != nil {
			return out, err
		}
		var r struct {
			Data []struct {
				Hash      string `json:"hash"`
				TxType    string `json:"txType"`
				Height    int64  `json:"block_height"`
				CreatedAt string `json:"created_at"`
				Payload   struct {
					RecipientWallet string `json:"recipientWallet"`
					Amount          int64  `json:"amount"`
					SignerPk        string `json:"signerPk"`
				} `json:"payload"`
			} `json:"data"`
			NextPage *string `json:"next_page_url"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return out, fmt.Errorf("openapi: %v", err)
		}
		for _, t := range r.Data {
			if t.Hash == knownTx {
				return out, nil
			}
			ts, _ := time.Parse("2006-01-02 15:04:05", t.CreatedAt) // UTC
			if ts.Unix() < cutoff {
				return out, nil
			}
			if t.TxType != "COINBASE_TYPE" || t.Payload.RecipientWallet != addr {
				continue
			}
			out = append(out, Reward{Height: t.Height, Time: ts.Unix(), Amount: t.Payload.Amount, Signer: t.Payload.SignerPk, Tx: t.Hash})
		}
		if r.NextPage == nil || len(r.Data) == 0 {
			return out, nil
		}
	}
	return out, nil
}

var b58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

func validWalletAddress(a string) bool {
	if len(a) != 36 || !strings.HasPrefix(a, "NKN") {
		return false
	}
	for _, c := range a {
		if !strings.ContainsRune(b58, c) {
			return false
		}
	}
	return true
}

var hostRe = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9.-]{0,251}[a-zA-Z0-9])?$`)

// parseHostPort accepts "1.2.3.4", "1.2.3.4:30003", "[::1]:30003", "node.example.com".
func parseHostPort(in string, defPort int) (string, int, error) {
	in = strings.TrimSpace(in)
	in = strings.TrimPrefix(strings.TrimPrefix(in, "http://"), "https://")
	in = strings.TrimSuffix(in, "/")
	host, port := in, defPort
	if h, p, err := net.SplitHostPort(in); err == nil {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return "", 0, errors.New("invalid port")
		}
		host, port = h, n
	}
	host = strings.Trim(host, "[]")
	if net.ParseIP(host) == nil && !hostRe.MatchString(host) {
		return "", 0, errors.New("invalid IP address or hostname")
	}
	if port < 1 || port > 65535 {
		return "", 0, errors.New("invalid port")
	}
	return host, port, nil
}
