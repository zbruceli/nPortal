package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver (no CGO)
)

// Node is a mining node configured by the user.
type Node struct {
	ID     string `json:"id"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
	Name   string `json:"name"`
	Region string `json:"region"`
	Added  int64  `json:"added"`
}

// Wallet is a mining (beneficiary) wallet configured by the user.
type Wallet struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	Added   int64  `json:"added"`
}

// Reward is one coinbase (mining reward) transaction received by a wallet.
type Reward struct {
	Height int64  `json:"h"`
	Time   int64  `json:"t"`  // unix seconds
	Amount int64  `json:"a"`  // in 1e-8 NKN
	Signer string `json:"pk"` // public key of the node that mined the block
	Tx     string `json:"tx"`
	Wallet string `json:"w,omitempty"`
}

// Retention of historical data in the database.
const (
	sampleRetention  = 30 * 24 * time.Hour  // node status samples (one per node per check)
	networkRetention = 365 * 24 * time.Hour // network snapshots (1 per 5 min)
	rewardFetchSpan  = 365 * 24 * time.Hour // how far back the first wallet sync goes
)

const schema = `
CREATE TABLE IF NOT EXISTS nodes (
	id     TEXT PRIMARY KEY,
	host   TEXT NOT NULL,
	port   INTEGER NOT NULL,
	name   TEXT NOT NULL DEFAULT '',
	region TEXT NOT NULL DEFAULT '',
	added  INTEGER NOT NULL,
	-- last known identity, kept so an offline node is still recognised after a restart
	public_key TEXT NOT NULL DEFAULT '',
	version    TEXT NOT NULL DEFAULT '',
	last_seen  INTEGER NOT NULL DEFAULT 0,
	UNIQUE (host, port)
);
CREATE TABLE IF NOT EXISTS wallets (
	address TEXT PRIMARY KEY,
	name    TEXT NOT NULL DEFAULT '',
	added   INTEGER NOT NULL,
	partial INTEGER NOT NULL DEFAULT 0 -- 1 = older rewards missing (nknscan page limit)
);
CREATE TABLE IF NOT EXISTS rewards (
	tx     TEXT PRIMARY KEY,
	wallet TEXT NOT NULL REFERENCES wallets(address) ON DELETE CASCADE,
	height INTEGER NOT NULL,
	time   INTEGER NOT NULL,
	amount INTEGER NOT NULL,
	signer TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS rewards_wallet ON rewards (wallet, height DESC);
CREATE INDEX IF NOT EXISTS rewards_signer ON rewards (signer, height DESC);
CREATE INDEX IF NOT EXISTS rewards_time   ON rewards (time);
CREATE TABLE IF NOT EXISTS node_samples (
	node_id   TEXT NOT NULL REFERENCES nodes(id) ON DELETE CASCADE,
	t         INTEGER NOT NULL,
	ok        INTEGER NOT NULL,
	status    TEXT NOT NULL,
	height    INTEGER NOT NULL DEFAULT 0,
	relay     INTEGER NOT NULL DEFAULT 0,
	neighbors INTEGER NOT NULL DEFAULT 0,
	uptime    INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (node_id, t)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS network_samples (
	t            INTEGER PRIMARY KEY,
	height       INTEGER NOT NULL,
	version      TEXT NOT NULL,
	global_nodes INTEGER NOT NULL,
	price_usd    REAL NOT NULL
);
`

// Store persists configuration and history in a single SQLite file.
type Store struct {
	db *sql.DB
}

func OpenStore(dir string) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	dsn := "file:" + filepath.Join(dir, "portal.db") +
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, err
	}
	// Databases from v0.1.0 lack wallets.partial.
	if _, err := db.Exec(`ALTER TABLE wallets ADD COLUMN partial INTEGER NOT NULL DEFAULT 0`); err != nil && !strings.Contains(err.Error(), "duplicate column") {
		db.Close()
		return nil, err
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func newID() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

var errNotFound = errors.New("not found")
var errExists = errors.New("already exists")

func isUnique(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

func mustAffect(res sql.Result, err error) error {
	if err != nil {
		if isUnique(err) {
			return errExists
		}
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return errNotFound
	}
	return nil
}

// ---- nodes ----

func (s *Store) Nodes() []Node {
	rows, err := s.db.Query(`SELECT id, host, port, name, region, added FROM nodes ORDER BY added, id`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Node
	for rows.Next() {
		var n Node
		if rows.Scan(&n.ID, &n.Host, &n.Port, &n.Name, &n.Region, &n.Added) == nil {
			out = append(out, n)
		}
	}
	return out
}

func (s *Store) Node(id string) (Node, bool) {
	var n Node
	err := s.db.QueryRow(`SELECT id, host, port, name, region, added FROM nodes WHERE id = ?`, id).
		Scan(&n.ID, &n.Host, &n.Port, &n.Name, &n.Region, &n.Added)
	return n, err == nil
}

func (s *Store) AddNode(n Node) (Node, error) {
	n.ID, n.Added = newID(), time.Now().Unix()
	_, err := s.db.Exec(`INSERT INTO nodes (id, host, port, name, region, added) VALUES (?, ?, ?, ?, ?, ?)`,
		n.ID, n.Host, n.Port, n.Name, n.Region, n.Added)
	if isUnique(err) {
		return Node{}, errExists
	}
	return n, err
}

// UpdateNode changes a node; when its address changes, its old samples are dropped.
func (s *Store) UpdateNode(n Node) (Node, error) {
	old, ok := s.Node(n.ID)
	if !ok {
		return Node{}, errNotFound
	}
	err := mustAffect(s.db.Exec(`UPDATE nodes SET host = ?, port = ?, name = ?, region = ? WHERE id = ?`,
		n.Host, n.Port, n.Name, n.Region, n.ID))
	if err != nil {
		return Node{}, err
	}
	if old.Host != n.Host || old.Port != n.Port {
		s.db.Exec(`DELETE FROM node_samples WHERE node_id = ?`, n.ID)
		s.db.Exec(`UPDATE nodes SET public_key = '', version = '', last_seen = 0 WHERE id = ?`, n.ID)
	}
	n.Added = old.Added
	return n, nil
}

// NodeIdentity is the last known identity of a node.
type NodeIdentity struct {
	PublicKey string
	Version   string
	LastSeen  int64
}

func (s *Store) NodeIdentity(id string) NodeIdentity {
	var x NodeIdentity
	s.db.QueryRow(`SELECT public_key, version, last_seen FROM nodes WHERE id = ?`, id).Scan(&x.PublicKey, &x.Version, &x.LastSeen)
	return x
}

func (s *Store) SetNodeIdentity(id string, x NodeIdentity) error {
	_, err := s.db.Exec(`UPDATE nodes SET public_key = ?, version = ?, last_seen = ? WHERE id = ?`, x.PublicKey, x.Version, x.LastSeen, id)
	return err
}

func (s *Store) DeleteNode(id string) error {
	return mustAffect(s.db.Exec(`DELETE FROM nodes WHERE id = ?`, id))
}

// ---- wallets ----

func (s *Store) Wallets() []Wallet {
	rows, err := s.db.Query(`SELECT address, name, added FROM wallets ORDER BY added, address`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Wallet
	for rows.Next() {
		var w Wallet
		if rows.Scan(&w.Address, &w.Name, &w.Added) == nil {
			out = append(out, w)
		}
	}
	return out
}

func (s *Store) Wallet(addr string) (Wallet, bool) {
	var w Wallet
	err := s.db.QueryRow(`SELECT address, name, added FROM wallets WHERE address = ?`, addr).Scan(&w.Address, &w.Name, &w.Added)
	return w, err == nil
}

func (s *Store) AddWallet(w Wallet) (Wallet, error) {
	w.Added = time.Now().Unix()
	_, err := s.db.Exec(`INSERT INTO wallets (address, name, added) VALUES (?, ?, ?)`, w.Address, w.Name, w.Added)
	if isUnique(err) {
		return Wallet{}, errExists
	}
	return w, err
}

func (s *Store) UpdateWallet(addr, name string) (Wallet, error) {
	if err := mustAffect(s.db.Exec(`UPDATE wallets SET name = ? WHERE address = ?`, name, addr)); err != nil {
		return Wallet{}, err
	}
	w, _ := s.Wallet(addr)
	return w, nil
}

// DeleteWallet removes a wallet and (via cascade) its reward history.
func (s *Store) DeleteWallet(addr string) error {
	return mustAffect(s.db.Exec(`DELETE FROM wallets WHERE address = ?`, addr))
}

// ---- rewards ----

// LatestReward returns the hash and height of the newest stored reward of a wallet.
func (s *Store) LatestReward(addr string) (tx string, height int64) {
	s.db.QueryRow(`SELECT tx, height FROM rewards WHERE wallet = ? ORDER BY height DESC LIMIT 1`, addr).Scan(&tx, &height)
	return tx, height
}

// WalletPartial reports whether older rewards of a wallet are known to be missing.
func (s *Store) WalletPartial(addr string) (partial bool) {
	s.db.QueryRow(`SELECT partial FROM wallets WHERE address = ?`, addr).Scan(&partial)
	return partial
}

// InsertRewards stores newly fetched rewards (duplicates are ignored) and
// whether older ones are still missing.
func (s *Store) InsertRewards(addr string, rs []Reward, partial bool) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, ok := s.Wallet(addr); !ok {
		return nil // wallet removed meanwhile
	}
	st, err := tx.Prepare(`INSERT OR IGNORE INTO rewards (tx, wallet, height, time, amount, signer) VALUES (?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer st.Close()
	for _, r := range rs {
		if _, err := st.Exec(r.Tx, addr, r.Height, r.Time, r.Amount, r.Signer); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE wallets SET partial = ? WHERE address = ? AND partial <> ?`, partial, addr, partial); err != nil {
		return err
	}
	return tx.Commit()
}

func scanRewards(rows *sql.Rows, err error) []Reward {
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Reward
	for rows.Next() {
		var r Reward
		if rows.Scan(&r.Tx, &r.Wallet, &r.Height, &r.Time, &r.Amount, &r.Signer) == nil {
			out = append(out, r)
		}
	}
	return out
}

const rewardCols = `tx, wallet, height, time, amount, signer`

// RecentRewards returns the newest rewards across all wallets.
func (s *Store) RecentRewards(limit int) []Reward {
	return scanRewards(s.db.Query(`SELECT `+rewardCols+` FROM rewards ORDER BY height DESC LIMIT ?`, limit))
}

// WalletRewards returns one page of a wallet's rewards, newest first.
func (s *Store) WalletRewards(addr string, limit, offset int) []Reward {
	return scanRewards(s.db.Query(`SELECT `+rewardCols+` FROM rewards WHERE wallet = ? ORDER BY height DESC LIMIT ? OFFSET ?`, addr, limit, offset))
}

// SignerRewards returns rewards of blocks mined by a node public key.
func (s *Store) SignerRewards(pk string, limit int) []Reward {
	return scanRewards(s.db.Query(`SELECT `+rewardCols+` FROM rewards WHERE signer = ? ORDER BY height DESC LIMIT ?`, pk, limit))
}

// RewardAgg is an aggregate of rewards for a group (signer or wallet).
type RewardAgg struct {
	Key    string
	Amount int64 // since cutoff
	Blocks int   // since cutoff
	Last   int64 // newest reward time (all time)
	Total  int   // all-time count
}

// RewardAggregates groups rewards by "signer" or "wallet".
func (s *Store) RewardAggregates(by string, since int64) map[string]RewardAgg {
	col := "signer"
	if by == "wallet" {
		col = "wallet"
	}
	rows, err := s.db.Query(`SELECT `+col+`, COALESCE(SUM(CASE WHEN time >= ? THEN amount END), 0),
		COALESCE(SUM(time >= ?), 0), MAX(time), COUNT(*) FROM rewards GROUP BY `+col, since, since)
	out := map[string]RewardAgg{}
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var a RewardAgg
		if rows.Scan(&a.Key, &a.Amount, &a.Blocks, &a.Last, &a.Total) == nil {
			out[a.Key] = a
		}
	}
	return out
}

// WalletSignerAggregates groups a wallet's rewards since a time by signer.
func (s *Store) WalletSignerAggregates(addr string, since int64) []RewardAgg {
	rows, err := s.db.Query(`SELECT signer, SUM(amount), COUNT(*), MAX(time) FROM rewards
		WHERE wallet = ? AND time >= ? GROUP BY signer ORDER BY SUM(amount) DESC`, addr, since)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []RewardAgg
	for rows.Next() {
		var a RewardAgg
		if rows.Scan(&a.Key, &a.Amount, &a.Blocks, &a.Last) == nil {
			out = append(out, a)
		}
	}
	return out
}

// Beneficiary returns the wallet that most recently received a reward for blocks signed by pk.
func (s *Store) Beneficiary(pk string) string {
	var w string
	s.db.QueryRow(`SELECT wallet FROM rewards WHERE signer = ? ORDER BY height DESC LIMIT 1`, pk).Scan(&w)
	return w
}

type day struct {
	Date   string `json:"d"`
	Amount int64  `json:"a"`
	Blocks int    `json:"n"`
}

// Daily returns 30 UTC daily buckets (oldest first), optionally filtered by
// wallet or signer (pass "" for all).
func (s *Store) Daily(wallet, signer string) []day {
	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC).AddDate(0, 0, -29)
	days := make([]day, 30)
	for i := range days {
		days[i].Date = start.AddDate(0, 0, i).Format("2006-01-02")
	}
	q := `SELECT (time - ?) / 86400, SUM(amount), COUNT(*) FROM rewards WHERE time >= ?`
	args := []any{start.Unix(), start.Unix()}
	if wallet != "" {
		q += ` AND wallet = ?`
		args = append(args, wallet)
	}
	if signer != "" {
		q += ` AND signer = ?`
		args = append(args, signer)
	}
	rows, err := s.db.Query(q+` GROUP BY 1`, args...)
	if err != nil {
		return days
	}
	defer rows.Close()
	for rows.Next() {
		var i, a int64
		var n int
		if rows.Scan(&i, &a, &n) == nil && i >= 0 && i < 30 {
			days[i].Amount, days[i].Blocks = a, n
		}
	}
	return days
}

// ---- node samples ----

// Sample is one point of a node's status history.
type Sample struct {
	T      int64  `json:"t"`
	OK     bool   `json:"ok"`
	Status string `json:"s,omitempty"`
	Height int64  `json:"h,omitempty"`
	Relay  uint64 `json:"r,omitempty"`
	Nb     int    `json:"nb,omitempty"`
	Uptime int64  `json:"u,omitempty"`
}

func (s *Store) AddSample(nodeID string, x Sample) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO node_samples (node_id, t, ok, status, height, relay, neighbors, uptime)
		SELECT ?, ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM nodes WHERE id = ?)`,
		nodeID, x.T, x.OK, x.Status, x.Height, int64(x.Relay), x.Nb, x.Uptime, nodeID)
	return err
}

// Samples returns a node's samples since a time, downsampled into buckets of
// `bucket` seconds (0 = raw). A bucket counts as offline if any check failed.
func (s *Store) Samples(nodeID string, since, bucket int64) []Sample {
	var rows *sql.Rows
	var err error
	if bucket <= 1 {
		rows, err = s.db.Query(`SELECT t, ok, status, height, relay, neighbors, uptime FROM node_samples
			WHERE node_id = ? AND t >= ? ORDER BY t`, nodeID, since)
	} else {
		rows, err = s.db.Query(`SELECT MAX(t), MIN(ok), '', MAX(height), MAX(relay), CAST(ROUND(AVG(neighbors)) AS INTEGER), MAX(uptime)
			FROM node_samples WHERE node_id = ? AND t >= ? GROUP BY t / ? ORDER BY 1`, nodeID, since, bucket)
	}
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []Sample
	for rows.Next() {
		var x Sample
		var relay int64
		if rows.Scan(&x.T, &x.OK, &x.Status, &x.Height, &relay, &x.Nb, &x.Uptime) == nil {
			x.Relay = uint64(relay)
			out = append(out, x)
		}
	}
	return out
}

// ---- network snapshots ----

type NetSample struct {
	T           int64   `json:"t"`
	Height      int64   `json:"h"`
	Version     string  `json:"v"`
	GlobalNodes int     `json:"n"`
	PriceUSD    float64 `json:"p"`
}

func (s *Store) AddNetSample(x NetSample) error {
	_, err := s.db.Exec(`INSERT OR REPLACE INTO network_samples (t, height, version, global_nodes, price_usd) VALUES (?, ?, ?, ?, ?)`,
		x.T, x.Height, x.Version, x.GlobalNodes, x.PriceUSD)
	return err
}

// LastNetSample returns the newest network snapshot (used to warm up after restart).
func (s *Store) LastNetSample() (NetSample, bool) {
	var x NetSample
	err := s.db.QueryRow(`SELECT t, height, version, global_nodes, price_usd FROM network_samples ORDER BY t DESC LIMIT 1`).
		Scan(&x.T, &x.Height, &x.Version, &x.GlobalNodes, &x.PriceUSD)
	return x, err == nil
}

// NetHistory returns daily network snapshots (last of each UTC day) since a time.
func (s *Store) NetHistory(since int64) []NetSample {
	rows, err := s.db.Query(`SELECT t, height, version, global_nodes, price_usd FROM network_samples
		WHERE t IN (SELECT MAX(t) FROM network_samples WHERE t >= ? GROUP BY t / 86400) ORDER BY t`, since)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []NetSample
	for rows.Next() {
		var x NetSample
		if rows.Scan(&x.T, &x.Height, &x.Version, &x.GlobalNodes, &x.PriceUSD) == nil {
			out = append(out, x)
		}
	}
	return out
}

// Prune deletes history past retention.
func (s *Store) Prune() {
	now := time.Now()
	s.db.Exec(`DELETE FROM node_samples WHERE t < ?`, now.Add(-sampleRetention).Unix())
	s.db.Exec(`DELETE FROM network_samples WHERE t < ?`, now.Add(-networkRetention).Unix())
}
