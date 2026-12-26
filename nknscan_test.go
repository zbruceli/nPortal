package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testAddr = "NKNTestWa11etXXXXXXXXXXXXXXXXXXXXXXX"

// fakeNKN serves openapi, nknscan and a seed node. The wallet has one reward
// per block for heights 1..top.
type fakeNKN struct {
	top              int
	apiDown, scanOdd bool
	pages            int
}

func fakeTx(h int) string { return fmt.Sprintf("%064x", h) }

func (f *fakeNKN) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	when := func(h int) time.Time { return time.Now().UTC().Add(-time.Duration(f.top-h) * time.Minute) }
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	page = max(page, 1)
	switch {
	case r.Method == "POST":
		var q struct {
			Method string `json:"method"`
			Params struct {
				Height int `json:"height"`
			} `json:"params"`
		}
		json.NewDecoder(r.Body).Decode(&q)
		if q.Method == "getheader" {
			fmt.Fprintf(w, `{"result":{"signerPk":"pk%d"}}`, q.Params.Height)
		} else {
			fmt.Fprint(w, `{"error":{"code":-1,"message":"down"}}`)
		}
	case strings.HasPrefix(r.URL.Path, "/api"):
		if f.apiDown {
			http.Error(w, "Server Error", 500)
			return
		}
		var data []map[string]any
		for h := f.top - (page-1)*200; h > max(0, f.top-page*200); h-- {
			data = append(data, map[string]any{"hash": fakeTx(h), "txType": "COINBASE_TYPE", "block_height": h,
				"created_at": when(h).Format("2006-01-02 15:04:05"),
				"payload":    map[string]any{"recipientWallet": testAddr, "amount": 951380744, "signerPk": fmt.Sprintf("pk%d", h)}})
		}
		var next *string
		if f.top > page*200 {
			next = new(string)
		}
		json.NewEncoder(w).Encode(map[string]any{"data": data, "next_page_url": next})
	default:
		f.pages++
		if f.scanOdd {
			fmt.Fprint(w, "<h1>Redesigned</h1>")
			return
		}
		fmt.Fprintf(w, `<dt>Balance</dt><dd><b class="big">1,234.5 NKN</b></dd><dt>Transactions</dt><dd>%d</dd>`, f.top)
		for h := f.top - (page-1)*25; h > max(0, f.top-page*25); h-- {
			fmt.Fprintf(w, `<tr data-from="x" data-to="%s">
 <td><a href="/tx/%s">x</a></td><td><span class="badge">Mining reward</span></td><td><a href="/block/%d">x</a></td>
 <td><time datetime="%s">x</time></td><td class="r">9.51380744 NKN</td><td>0</td></tr>`, testAddr, fakeTx(h), h, when(h).Format(time.RFC3339))
		}
		if f.top > page*25 {
			fmt.Fprintf(w, `<a href="/address/x?type=COINBASE_TYPE&amp;page=%d">next</a>`, page+1)
		}
	}
}

func setup(t *testing.T, f *fakeNKN) *Monitor {
	srv := httptest.NewServer(f)
	oldAPI, oldScan, oldSeeds, oldDelay := openAPI, nknscanBase, seedRPCs, nknscanDelay
	openAPI, nknscanBase, seedRPCs, nknscanDelay = srv.URL+"/api", srv.URL, []string{srv.URL}, 0
	st, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddWallet(Wallet{Address: testAddr}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		st.Close()
		srv.Close()
		openAPI, nknscanBase, seedRPCs, nknscanDelay = oldAPI, oldScan, oldSeeds, oldDelay
	})
	return &Monitor{store: st, nodes: map[string]*NodeStatus{}, wallets: map[string]*WalletStatus{}}
}

func check(t *testing.T, m *Monitor, want int) []Reward {
	t.Helper()
	rs := m.store.WalletRewards(testAddr, 1<<20, 0)
	if len(rs) != want {
		t.Fatalf("got %d rewards, want %d", len(rs), want)
	}
	for _, r := range rs {
		if r.Signer != fmt.Sprintf("pk%d", r.Height) || r.Amount != 951380744 || r.Tx != fakeTx(int(r.Height)) {
			t.Fatalf("bad reward %+v", r)
		}
	}
	return rs
}

func TestFallbackCatchUpThenRecover(t *testing.T) {
	f := &fakeNKN{top: 300}
	m := setup(t, f)
	poll := func() *WalletStatus { m.PollWallet(context.Background(), testAddr); return m.wallets[testAddr] }

	poll()
	check(t, m, 300)
	if f.pages != 1 { // balance only: the fake seed has no balances
		t.Fatalf("nknscan used %d times while openapi works", f.pages)
	}

	f.apiDown, f.top = true, 390
	if s := poll(); s.Error != "" || s.Partial || s.Balance != 123450000000 {
		t.Fatalf("status %+v", s)
	}
	check(t, m, 390)

	f.pages = 0
	poll()
	if f.pages != 2 { // balance + one history page when nothing is new
		t.Fatalf("%d pages for an idle check", f.pages)
	}

	f.apiDown, f.top = false, 1200 // more than the old 3-page limit
	poll()
	check(t, m, 1200)
}

func TestFallbackPageLimitIsFilledLater(t *testing.T) {
	f := &fakeNKN{top: 1500, apiDown: true}
	m := setup(t, f)
	m.PollWallet(context.Background(), testAddr)
	check(t, m, nknscanMaxPages*25)
	if !m.wallets[testAddr].Partial {
		t.Fatal("not marked partial")
	}
	m.PollWallet(context.Background(), testAddr)
	if !m.wallets[testAddr].Partial {
		t.Fatal("partial mark lost")
	}
	f.apiDown = false
	m.PollWallet(context.Background(), testAddr)
	check(t, m, 1500)
	if m.wallets[testAddr].Partial {
		t.Fatal("still partial")
	}
}

func TestBothSourcesFail(t *testing.T) {
	f := &fakeNKN{top: 10, apiDown: true, scanOdd: true}
	m := setup(t, f)
	m.PollWallet(context.Background(), testAddr)
	e := m.wallets[testAddr].Error
	if !strings.Contains(e, "Mining history not updated") || !strings.Contains(e, "not recognised") || strings.Contains(e, testAddr) {
		t.Fatalf("error %q", e)
	}
	check(t, m, 0)
}
