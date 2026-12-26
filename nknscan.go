package main

import (
	"context"
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// nknscan.net is the backup source for wallets when openapi.nkn.org fails. It
// has no JSON API, so its address pages are read instead. They list everything
// about a mining reward except the signer, which comes from the block header.

// nknscanMaxPages limits one sync to 25 transactions × 40 pages.
const nknscanMaxPages = 40

var (
	nknscanBase  = "https://nknscan.net"
	nknscanDelay = 5 * time.Second // between pages, as its robots.txt asks

	scanBalanceRe = regexp.MustCompile(`<dt>Balance</dt><dd>(?:<[^>]*>)*([0-9][0-9,.]*) NKN`)
	scanCountRe   = regexp.MustCompile(`<dt>Transactions</dt><dd>([0-9][0-9,]*)`)
	scanRowRe     = regexp.MustCompile(`(?s)<tr data-from="[^"]*" data-to="([^"]*)">(.*?)</tr>`)
	scanTxRe      = regexp.MustCompile(`href="/tx/([0-9a-f]{64})"`)
	scanBlockRe   = regexp.MustCompile(`href="/block/([0-9]+)"`)
	scanTimeRe    = regexp.MustCompile(`datetime="([^"]+)"`)
	scanAmountRe  = regexp.MustCompile(`>([0-9][0-9,.]*) NKN<`)
	scanNextRe    = regexp.MustCompile(`href="[^"]*[?&]page=([0-9]+)"`)
)

var errScanLayout = errors.New("nknscan.net page not recognised")

type scanPage struct {
	rewards []Reward // mining rewards to the wallet, newest first, without signer
	oldest  int64    // height of the last transaction of any type
	hasNext bool
}

func parseScanPage(b []byte, addr string, page int) (scanPage, error) {
	var p scanPage
	s := string(b)
	rows := scanRowRe.FindAllStringSubmatch(s, -1)
	if len(rows) == 0 {
		// Only a wallet without transactions may have an empty list. Anything else
		// means the page changed, and must not pass for "no new rewards".
		if m := scanCountRe.FindStringSubmatch(s); m != nil && (m[1] == "0" || page > 1) {
			return p, nil
		}
		return p, errScanLayout
	}
	for _, row := range rows {
		block := scanBlockRe.FindStringSubmatch(row[2])
		if block == nil {
			return p, errScanLayout
		}
		height, _ := strconv.ParseInt(block[1], 10, 64)
		p.oldest = height
		if row[1] != addr || !strings.Contains(row[2], ">Mining reward<") {
			continue
		}
		tx, ts, amt := scanTxRe.FindStringSubmatch(row[2]), scanTimeRe.FindStringSubmatch(row[2]), scanAmountRe.FindStringSubmatch(row[2])
		if tx == nil || ts == nil || amt == nil {
			return p, errScanLayout
		}
		t, err := time.Parse(time.RFC3339, ts[1])
		if err != nil {
			return p, errScanLayout
		}
		amount, err := parseNKN(strings.ReplaceAll(amt[1], ",", ""))
		if err != nil {
			return p, errScanLayout
		}
		p.rewards = append(p.rewards, Reward{Height: height, Time: t.Unix(), Amount: amount, Tx: tx[1]})
	}
	for _, m := range scanNextRe.FindAllStringSubmatch(html.UnescapeString(s), -1) {
		if n, _ := strconv.Atoi(m[1]); n > page {
			p.hasNext = true
		}
	}
	return p, nil
}

func fetchBalanceNknscan(ctx context.Context, addr string) (int64, error) {
	b, err := getWeb(ctx, nknscanBase+"/address/"+url.PathEscape(addr))
	if err != nil {
		return 0, err
	}
	m := scanBalanceRe.FindSubmatch(b)
	if m == nil {
		return 0, errScanLayout
	}
	return parseNKN(strings.ReplaceAll(string(m[1]), ",", ""))
}

// fetchRewardsNknscan returns the rewards above knownHeight (0 = first sync),
// newest first. truncated means the page limit was hit and older ones are missing.
func fetchRewardsNknscan(ctx context.Context, addr string, knownHeight int64) (out []Reward, truncated bool, err error) {
	base := nknscanBase + "/address/" + url.PathEscape(addr)
	cutoff := time.Now().Add(-rewardFetchSpan).Unix()
	seen := map[string]bool{}
	// add keeps new rewards and reports whether the page reached known ground.
	add := func(p scanPage) (done bool) {
		for _, r := range p.rewards {
			if r.Height <= knownHeight || r.Time < cutoff {
				return true
			}
			if !seen[r.Tx] { // rows shift between pages when a new reward arrives
				seen[r.Tx] = true
				out = append(out, r)
			}
		}
		return p.oldest <= knownHeight || !p.hasNext
	}
	load := func(u string, page int) (scanPage, error) {
		b, err := getWeb(ctx, u)
		if err != nil {
			return scanPage{}, err
		}
		return parseScanPage(b, addr, page)
	}

	// The plain address page is enough for routine checks. Longer catch-ups
	// continue with the list filtered to mining rewards.
	p, err := load(base, 1)
	if err != nil {
		return nil, false, err
	}
	for page, done := 1, add(p); !done; page++ {
		if page > nknscanMaxPages {
			truncated = true
			break
		}
		select {
		case <-ctx.Done():
			return nil, false, ctx.Err()
		case <-time.After(nknscanDelay):
		}
		if p, err = load(fmt.Sprintf("%s?type=COINBASE_TYPE&page=%d", base, page), page); err != nil {
			return nil, false, err
		}
		done = add(p)
	}
	if err := fillSigners(ctx, out); err != nil {
		return nil, false, err
	}
	return out, truncated, nil
}

// fillSigners reads each reward's block signer from the public seed nodes. The
// user's own nodes are left alone: a long catch-up needs many lookups.
func fillSigners(ctx context.Context, rs []Reward) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg    sync.WaitGroup
		once  sync.Once
		first error
		sem   = make(chan struct{}, 4)
	)
	for i := range rs {
		sem <- struct{}{}
		if ctx.Err() != nil {
			<-sem
			break
		}
		wg.Add(1)
		go func() {
			defer func() { <-sem; wg.Done() }()
			var h struct {
				SignerPk string `json:"signerPk"`
			}
			err := seedCallFrom(ctx, i, "getheader", map[string]int64{"height": rs[i].Height}, &h)
			if err == nil && h.SignerPk == "" {
				err = errors.New("no signer in block header")
			}
			if err != nil {
				once.Do(func() { first = fmt.Errorf("block %d signer: %w", rs[i].Height, err); cancel() })
				return
			}
			rs[i].Signer = h.SignerPk
		}()
	}
	wg.Wait()
	if first != nil {
		return first
	}
	return ctx.Err()
}
