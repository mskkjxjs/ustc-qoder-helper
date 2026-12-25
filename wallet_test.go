package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const walletTable = `<dialog id="wallet-rules"><table aria-label="续领条件">
	<thead><tr><th>用量</th><th>当前</th><th>续领条件</th></tr></thead>
	<tbody>
	<tr><th scope="row">席位已用</th><td>3,000 / 3,000</td><td>≥ 2,700</td></tr>
	<tr><th scope="row">总使用率</th><td>60.0%</td><td>≥ 85%</td></tr>
	<tr><th scope="row">可用额度</th><td>1,999</td><td>≤ 300</td></tr>
	</tbody></table></dialog>`

func TestWalletUsageAndRenewalThreshold(t *testing.T) {
	for _, tc := range []struct {
		shown      string
		known, met bool
	}{
		{"60.0", true, false},
		{"84.9", true, false},
		{"85.0", false, false},
		{"85.1", true, true},
	} {
		page := strings.Replace(walletTable, "60.0", tc.shown, 1)
		b := assess(boardFixture(t, page, ""), 50, nil, true, boardTime)
		q := b.Quota
		if q.Mode != "rounded" || q.Rate == nil || *q.Rate != tc.shown || q.Used != nil || q.Total != nil ||
			q.SiteThreshold == nil || *q.SiteThreshold != 85 || q.Threshold != 85 || (q.Met != nil) != tc.known ||
			q.Met != nil && *q.Met != tc.met || b.Tasks[0].CanClaim != tc.met {
			t.Errorf("incorrect wallet assessment at %s%%: %+v", tc.shown, q)
		}
	}
	// Reordering the columns must never turn a renewal condition into usage.
	swapped := strings.NewReplacer("<th>当前</th><th>续领条件</th>", "<th>续领条件</th><th>当前</th>",
		"<td>60.0%</td><td>≥ 85%</td>", "<td>&gt;= 82.5％</td><td><b>83.2</b>%</td>").Replace(walletTable)
	b := boardFixture(t, swapped, "")
	if b.Quota.SiteThreshold == nil || *b.Quota.SiteThreshold != 82.5 || b.Quota.Rate == nil || *b.Quota.Rate != "83.2" ||
		!assess(b, 90, nil, true, boardTime).Tasks[0].CanClaim || assess(b, 90, nil, false, boardTime).Tasks[0].CanClaim {
		t.Fatal("wallet columns or local threshold ignored")
	}
	exact := boardFixture(t, walletTable+`<div class="px-used">849 / 1,000</div>`, "")
	if q := assess(exact, 50, nil, true, boardTime).Quota; q.Mode != "exact" || *q.Rate != "84.9" || q.Gap.String() != "1" {
		t.Fatal("lost exact usage or wallet threshold")
	}
}

func TestWalletRequiresUnambiguousPersonalUsage(t *testing.T) {
	high := strings.Replace(walletTable, "60.0%", "99.0%", 1)
	for _, page := range []string{
		strings.Replace(high, "99.0%", "—", 1),
		strings.Replace(high, "99.0%", "85% / 99%", 1),
		strings.Replace(high, "99.0%", "101%", 1),
		strings.Replace(high, "总使用率", "共享池使用率", 1),
		strings.Replace(high, "<td>99.0%</td>", "", 1),
		strings.Replace(high, "当前", "续领条件", 1),
		high + walletTable,
		`<div class="task">` + high + `</div>`,
		`<aside id="px-pool">` + high + `</aside>`,
		`<template>` + high + `</template>`,
	} {
		b := assess(boardFixture(t, page, ""), 50, nil, true, boardTime)
		if b.Quota.Met != nil || b.Tasks[0].CanClaim {
			t.Errorf("unsafe wallet fallback for %s", page)
		}
	}
}

const walletCheckinForm = `<form data-task="checkin"><input type="hidden" name="csrf" value="test-checkin">
	<button type="submit">今日签到</button></form>`

func walletPage(checkin string) string {
	return `<div class="card me wallet"><div class="w-balance">当前可用 <b>1,999</b>
	<div class="w-checkin">` + checkin + `</div></div>
	<form method="post" action="/qoder/wallet"><input type="hidden" name="csrf" value="test-preference">
	<button type="submit" role="switch" aria-label="自动续领" aria-checked="false" name="action" value="enable"></button></form>
	<div class="w-list"><h2>待发放</h2><b class="w-sum">4,000</b>
	<div class="w-item"><b class="w-value">2,000</b><time>明日到期</time></div></div>` + walletTable + `</div>`
}

func TestWalletCheckin(t *testing.T) {
	for _, tc := range []struct {
		html        string
		signed, can bool
	}{
		{walletCheckinForm, false, true},
		{strings.Replace(walletCheckinForm, "<button ", "<button disabled ", 1), false, false},
		{strings.Replace(walletCheckinForm, "test-checkin", "", 1), false, false},
		{"<b>今日已签到</b>", true, false},
	} {
		b := assess(boardFixture(t, walletPage(tc.html), ""), 85, nil, true, boardTime)
		task := findTask(b, "checkin")
		if task == nil || task.Title != "每日签到" || task.Category != "daily" || task.Done == nil ||
			*task.Done != tc.signed || task.Claimed != tc.signed || task.CanClaim != tc.can {
			t.Errorf("unexpected wallet check-in: %+v", task)
		}
	}
}

const dailyCheckinCard = `<div class="task ready" data-cat="daily">
	<h3>每日签到<span class="amt">+2,000</span></h3>
	<div class="trow"><span class="tag">今天还没签到</span><span class="tag">限量</span>
	<form data-task="checkin" data-checkin><input name="csrf" value="test-checkin">
	<button type="submit">签到领取</button></form></div></div>`

const signedCheckinCard = `<details class="done"><div class="task" data-cat="daily">
	<h3>每日签到<span class="amt">+2,000</span></h3>
	<div class="trow"><span class="tag ok">今日已签到</span>
	<form data-task="checkin"><input name="csrf" value="test-checkin">
	<button type="submit" disabled>已签到</button></form></div></div></details>`

// In the pixel theme the balance and shortcut are siblings of the wallet
// panel. The active queue lives in a dialog alongside the payment history.
func pixelWallet(checkin string) string {
	return `<div class="px-balance px-wallet">
	<div class="px-head"><div><h1>Qoder 当前可用</h1>
	<div class="px-total"><strong>1,234</strong> Credits</div></div>
	<div class="w-checkin">` + checkin + `</div></div>
	<div class="px-used">已用 1,000 / 5,000 <span>20%</span></div>
	<div class="wallet">
	<form method="post" action="/qoder/wallet"><input name="csrf" value="test-switch">
	<button type="submit" role="switch" aria-label="自动续领" aria-checked="true" name="action" value="disable"></button></form>
	<button class="w-ledger"><span>待发放 <b class="w-sum">6,000</b></span>
	<span class="px-next"><span>下一笔 签到</span><b>+2,000</b></span></button>
	<dialog id="wallet-history"><div class="w-body">
	<div class="w-panel" id="w-paid" hidden><div class="w-item"><span class="w-next">已发放</span><b class="w-value">8,000</b><time>已发放</time></div></div>
	<div class="w-panel"><div class="w-item"><div><span class="w-next">下一笔</span>签到</div>
	<b class="w-value">4,000</b><small><span>剩余 2 份</span><span><time>明日到期</time></span></small></div></div>
	</div></dialog>` + walletTable + `</div></div>`
}

func TestPixelWalletSummary(t *testing.T) {
	b := boardFixture(t, pixelWallet(walletCheckinForm), dailyCheckinCard)
	w := b.Wallet
	if w == nil || w.AutoRenew == nil || !*w.AutoRenew || w.Available != "1,234" || w.Pending != "6,000" ||
		w.NextAmount != "2,000" || w.NextExpiry != "明日到期" || b.Quota.Mode != "exact" {
		t.Fatalf("wrong personal wallet: %+v", w)
	}
}

func TestWalletAndDailyCheckinAreOneTask(t *testing.T) {
	shortcut := walletPage(walletCheckinForm)
	receipt := walletPage("<b>今日已签到</b>")
	header := pixelWallet(walletCheckinForm)
	signedHeader := pixelWallet("<b>今日已签到</b>")
	for _, tc := range []struct {
		name, html  string
		signed, can bool
	}{
		{"wallet first", shortcut + dailyCheckinCard, false, true},
		{"task first", dailyCheckinCard + shortcut, false, true},
		{"signed", receipt + signedCheckinCard, true, false},
		{"stale shortcut", shortcut + signedCheckinCard, true, false},
		{"stale card", receipt + dailyCheckinCard, true, false},
		{"disabled", shortcut + strings.Replace(dailyCheckinCard, "<button ", "<button disabled ", 1), false, false},
		{"different tokens", shortcut + strings.Replace(dailyCheckinCard, "test-checkin", "other", 1), false, false},
		{"missing token", strings.Replace(shortcut, "test-checkin", "", 1) + dailyCheckinCard, false, false},
		{"header shortcut", header + dailyCheckinCard, false, true},
		{"header last", dailyCheckinCard + header, false, true},
		{"signed header", signedHeader + signedCheckinCard, true, false},
		{"stale header", header + signedCheckinCard, true, false},
		{"stale daily card", signedHeader + dailyCheckinCard, true, false},
		{"header mismatch", header + strings.Replace(dailyCheckinCard, "test-checkin", "other", 1), false, false},
		{"disabled header", strings.Replace(header, "<button ", "<button disabled ", 1) + dailyCheckinCard, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := assess(boardFixture(t, tc.html, campusCard), 85, nil, true, boardTime)
			task := findTask(b, "checkin")
			if len(b.Tasks) != 2 || task == nil || task.Title != "每日签到" || task.Amount != "+2,000" ||
				task.Category != "daily" || task.Period != "2026-01-31" || task.Claimed != tc.signed ||
				task.Done == nil || *task.Done != tc.signed || task.CanClaim != tc.can || !findTask(b, "wifi").CanClaim {
				t.Fatalf("incorrect check-in: %+v", task)
			}
			calls := 0
			s := mockPortal(t, Storage{}, func(req *http.Request) (*http.Response, error) {
				calls++
				if req.Method != "POST" || req.URL.String() != claimURL || req.PostFormValue("task_id") != "checkin" ||
					req.PostFormValue("csrf") != "test-checkin" {
					t.Fatal("wrong check-in request")
				}
				return campusReply(200, `{"ok":true,"reason":"saved","amount":2000}`), nil
			})
			s.board = tc.html + campusCard
			result, err := s.Claim("checkin")
			if tc.can && (err != nil || !result.OK || calls != 1) || !tc.can && (err == nil || calls != 0) {
				t.Fatalf("unexpected POST count %d, err %v", calls, err)
			}
		})
	}
}

func TestCheckinStillRejectsAmbiguousDuplicates(t *testing.T) {
	shortcut := walletPage(walletCheckinForm)
	for _, html := range []string{
		pixelWallet(walletCheckinForm) + dailyCheckinCard + dailyCheckinCard,
		strings.Replace(pixelWallet(walletCheckinForm), `class="px-head"`, `class="px-head" hidden`, 1) + dailyCheckinCard,
		strings.Replace(pixelWallet(walletCheckinForm), `class="px-head"`, `class="px-head" id="px-pool"`, 1) + dailyCheckinCard,
		strings.Replace(pixelWallet(walletCheckinForm), `class="px-balance px-wallet"`, `class="unrelated"`, 1) + dailyCheckinCard,
		shortcut + dailyCheckinCard + dailyCheckinCard,
		shortcut + strings.Replace(dailyCheckinCard, "daily", "monthly", 1),
		shortcut + walletCheckinForm,
		dailyCheckinCard + dailyCheckinCard,
		walletPage(walletCheckinForm + walletCheckinForm),
	} {
		if _, err := parseBoard(html, boardTime); err == nil {
			t.Fatal("accepted a duplicate outside the wallet/daily pair")
		}
		s := mockPortal(t, Storage{}, func(*http.Request) (*http.Response, error) {
			t.Fatal("submitted ambiguous check-in")
			return nil, nil
		})
		s.board = html
		if _, err := s.Claim("checkin"); err == nil {
			t.Fatal("did not reject ambiguous check-in")
		}
	}
}

func TestWalletEligibilityIndependentOfPayout(t *testing.T) {
	cards := boardCard("wifi", "monthly", "已完成") + boardCard("card", "daily", "今日未完成") +
		boardCard("pending", "monthly", "本周期已领取")
	for _, usage := range []string{"60.0%", "85.0%", "—"} {
		page := strings.Replace(walletPage(walletCheckinForm), "60.0%", usage, 1)
		raw := boardFixture(t, page, cards)
		b := assess(raw, 100, nil, false, boardTime)
		w := b.Wallet
		if w == nil || w.AutoRenew == nil || *w.AutoRenew || w.Available != "1,999" || w.Pending != "4,000" ||
			w.NextAmount != "2,000" || w.NextExpiry != "明日到期" || !strings.Contains(w.Conditions, "可用额度 ≤ 300") {
			t.Fatalf("incomplete wallet: %+v", w)
		}
		if b.Quota.Reason != "" || b.Quota.Threshold != 85 || !findTask(b, "checkin").CanClaim ||
			!findTask(b, "wifi").CanClaim || findTask(b, "card").CanClaim || findTask(b, "pending").CanClaim {
			t.Fatal("wallet eligibility must follow task state and buttons, independently of the payout conditions")
		}
		guards := map[string]Guard{"wifi": {Period: "2026-01", State: "uncertain"}}
		if findTask(assess(raw, 100, guards, false, boardTime), "wifi").CanClaim {
			t.Fatal("wallet skipped a duplicate guard")
		}
		data, err := json.Marshal(b)
		if err != nil || strings.Contains(string(data), "test-preference") || strings.Contains(string(data), "test-checkin") {
			t.Fatal("wallet tokens leaked into snapshot")
		}
	}
	for _, legacy := range []string{`<div class="wallet">待发放</div>`, `<template>` + walletPage("") + `</template>`} {
		b := assess(boardFixture(t, legacy, cards), 85, nil, true, boardTime)
		if b.Wallet != nil || findTask(b, "wifi").CanClaim {
			t.Fatal("a stray wallet marker must not change legacy eligibility")
		}
	}
}

func enabledWallet(page string) string {
	return strings.NewReplacer(`aria-checked="false"`, `aria-checked="true"`, `value="enable"`, `value="disable"`).Replace(page)
}

func TestEnableRenewalRefusesAmbiguousOrEnabledSwitch(t *testing.T) {
	s := mockPortal(t, Storage{}, func(req *http.Request) (*http.Response, error) {
		t.Fatal("unexpected renewal request")
		return nil, nil
	})
	page := walletPage(walletCheckinForm)
	for _, invalid := range []string{
		enabledWallet(page), page + page,
		strings.Replace(page, `aria-checked="false"`, `aria-checked="true"`, 1),
		strings.Replace(page, `value="enable"`, `value="disable"`, 1),
		strings.Replace(page, `role="switch"`, `role="switch" disabled`, 1),
		strings.Replace(page, `test-preference`, "", 1),
		strings.Replace(page, `method="post"`, `method="get"`, 1),
		strings.Replace(page, "/qoder/wallet", "https://other.invalid/qoder/wallet", 1),
	} {
		s.board = invalid
		if _, err := s.EnableRenewal(); err == nil {
			t.Fatal("accepted an invalid renewal request")
		}
	}
}

func TestWalletSyncEnablesOnceThenQueuesRewards(t *testing.T) {
	for _, checkin := range []string{"saved", "sold_out", "checked_in_today"} {
		t.Run(checkin, func(t *testing.T) {
			settings := defaults()
			settings.AutoDaily, settings.AutoCheckin, settings.AutoMonthly = true, true, true
			h, id, _ := startScheduleTest(t, settings)
			enabled := false
			var posts []string
			h.open = func(*Account) session {
				return mockPortal(t, Storage{}, func(req *http.Request) (*http.Response, error) {
					if req.Method == "GET" && req.URL.String() == boardURL {
						// Keep returning stale forms to exercise the persistent guards.
						page := walletPage(walletCheckinForm) + campusCard
						if checkin != "sold_out" {
							page += dailyCheckinCard
						}
						if enabled {
							page = enabledWallet(strings.ReplaceAll(page, "test-checkin", "fresh-checkin"))
						}
						return campusReply(200, page), nil
					}
					if req.Method != "POST" || req.Header.Get("Origin") != worksOrigin || req.Referer() != boardURL ||
						req.ParseForm() != nil || len(req.PostForm) != 2 {
						t.Fatal("unexpected request")
					}
					token := req.PostForm.Get("csrf")
					switch req.URL.String() {
					case walletURL:
						if enabled || req.PostForm.Get("action") != "enable" || token != "test-preference" {
							t.Fatal("wrong switch, duplicate POST or incorrect token")
						}
						enabled = true
						posts = append(posts, "enable")
						return campusRedirect("https://other.invalid/"), nil
					case claimURL:
						task := req.PostForm.Get("task_id")
						if !enabled || token != map[string]string{"checkin": "fresh-checkin", "wifi": "form-token"}[task] {
							t.Fatal("submitted without fresh task-specific credentials")
						}
						posts = append(posts, task)
						if task == "checkin" {
							if checkin == "checked_in_today" {
								return campusReply(409, `{"ok":false,"reason":"checked_in_today"}`), nil
							}
							return campusReply(200, `{"ok":true,"amount":2000,"reason":"`+checkin+`"}`), nil
						}
						return campusReply(200, `{"ok":true,"amount":1000,"reason":"saved"}`), nil
					}
					t.Fatal("unexpected URL")
					return nil, nil
				})
			}
			runDueCheck(h, id)
			v := serviceCall(t, h, command{action: "sync", id: id})
			if strings.Join(posts, ",") != "enable,checkin,wifi" || !*v.Snapshot.Wallet.AutoRenew {
				t.Fatalf("invalid sequence: %v", posts)
			}
			events, _ := json.Marshal(v.Events)
			want := map[string]string{"saved": "2000 积分待发放", "sold_out": "今日名额已用完", "checked_in_today": "官网确认今日已签到"}[checkin]
			if !strings.Contains(string(events), want) || !strings.Contains(string(events), "1000 积分待发放") ||
				!strings.Contains(string(events), "已开启官网自动续领") {
				t.Fatal("missing renewal or claim receipt")
			}
		})
	}
}

func TestRenewalOnPausedAccountRequiresConfirmation(t *testing.T) {
	settings := defaults()
	settings.Enabled = false
	h, id, _ := startScheduleTest(t, settings)
	posts := 0
	h.open = func(*Account) session {
		return mockPortal(t, Storage{}, func(req *http.Request) (*http.Response, error) {
			switch req.URL.String() {
			case boardURL:
				page := walletPage(walletCheckinForm)
				if posts == 2 {
					page = enabledWallet(page)
				}
				return campusReply(200, page), nil
			case walletURL:
				posts++
				return campusReply(200, ""), nil
			}
			t.Fatal("paused account must not collect tasks")
			return nil, nil
		})
	}
	for i, want := range []bool{false, true, true} {
		v := serviceCall(t, h, command{action: "sync", id: id})
		if v.NextCheck != 0 || *v.Snapshot.Wallet.AutoRenew != want || posts != min(2, i+1) {
			t.Fatal("only a fresh board confirms the switch, with at most one enable per sync")
		}
	}
	v := serviceCall(t, h, command{action: "claim", id: id, claim: claim{Task: "checkin", Period: "2000-01-01"}})
	if v.Snapshot.Tasks[0].Claimed {
		t.Fatal("a stale check-in must remain blocked")
	}
}
