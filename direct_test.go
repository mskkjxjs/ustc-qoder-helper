package main

import (
	"net/http"
	"strings"
	"testing"
)

func directPage(balance string) string {
	return `<div class="wallet"><div>当前可用<b>` + balance + `</b></div>
	<dialog id="wallet-history"><button>已到账</button><button>确认中</button><button>已失效</button></dialog>
	<dialog id="wallet-rules"><table>
	<thead><tr><th>用量</th><th>当前</th><th>领取条件</th></tr></thead>
	<tbody>
	<tr><th>席位已用</th><td>3,000 / 3,000</td><td>≥ 2,700</td></tr>
	<tr><th>总使用率</th><td>62.5%</td><td>≥ 0%</td></tr>
	<tr><th>可用额度</th><td>` + balance + `</td><td>≤ 1,000</td></tr>
	</tbody></table></dialog></div>`
}

func TestDirectWalletBlockReasons(t *testing.T) {
	const why = "还没达到领取条件：剩余额度要降到 1,000 以内（当前 4,250）"
	cards := boardCard("card", "daily", "今日已完成") + dailyCheckinCard
	cards = strings.NewReplacer("<button type=\"submit\">", "<button disabled>", "</form>", "</form><span class=\"why\">"+why+"</span>").Replace(cards)
	b := assess(boardFixture(t, directPage("4,250"), cards+campusCard), 85, nil, true, boardTime)
	w, q := b.Wallet, b.Quota
	if w == nil || !w.Direct || w.AutoRenew != nil || w.Available != "4,250" || w.BalanceGap != 3250 ||
		w.SeatUsed != "3,000 / 3,000" || w.Conditions != "席位已用 ≥ 2,700 · 总使用率 ≥ 0% · 可用额度 ≤ 1,000" {
		t.Fatalf("incorrect direct rules: %+v", w)
	}
	if q.Mode != "rounded" || q.Rate == nil || *q.Rate != "62.5" || q.SiteThreshold == nil || *q.SiteThreshold != 0 || q.Reason != "" {
		t.Fatalf("wrong usage: %+v", q)
	}
	for _, id := range []string{"card", "checkin"} {
		if task := findTask(b, id); task == nil || task.CanClaim || task.Reason != why {
			t.Fatalf("missing site explanation for %s: %+v", id, task)
		}
	}
	if !findTask(b, "wifi").CanClaim {
		t.Fatal("daily balance gate incorrectly blocked a separately enabled monthly reward")
	}
}

func TestDirectDailyBoundaryAndSubmission(t *testing.T) {
	for _, tc := range []struct {
		balance, limit string
		can            bool
	}{
		{"1,001", "≤ 1,000", false}, {"1,000", "≤ 1,000", true}, {"999", "≤ 1,000", true},
		{"501", "&lt;= 500", false}, {"500", "&lt;= 500", true}, {"1,001", "≤ 1,500", true},
	} {
		page := strings.Replace(unstyled(directPage(tc.balance)), "≤ 1,000", tc.limit, 1)
		cards := dailyCheckinCard + boardCard("card", "daily", "今日已完成")
		b := assess(boardFixture(t, page, cards), 100, nil, false, boardTime)
		if b.Wallet == nil || !b.Wallet.Direct || findTask(b, "card").CanClaim != tc.can || findTask(b, "checkin").CanClaim != tc.can {
			t.Fatalf("wrong eligibility for %s at %s: %+v", tc.balance, tc.limit, b.Tasks)
		}
		posted := false
		s := mockPortal(t, Storage{}, func(req *http.Request) (*http.Response, error) {
			if posted || !tc.can || req.Method != "POST" || req.URL.String() != claimURL || req.PostFormValue("task_id") != "checkin" {
				t.Fatal("unexpected daily claim")
			}
			posted = true
			return campusReply(200, `{"ok":true,"amount":1000}`), nil
		})
		s.board = page + cards
		result, err := s.Claim("checkin")
		if (err == nil) != tc.can || posted != tc.can || result.OK != tc.can {
			t.Fatalf("claim disagrees with board at %s: %v", tc.balance, err)
		}
	}
}

func TestDirectRequiresPersonalRulesAndActiveForm(t *testing.T) {
	page := directPage("900")
	for _, bad := range []string{
		"<template>" + page + "</template>", "<div hidden>" + page + "</div>", "<div data-cat='monthly'>" + page + "</div>",
		page + page, strings.Replace(page, "席位已用", "可用额度", 1), strings.Replace(page, "领取条件", "其他", 1),
	} {
		b := assess(boardFixture(t, bad, dailyCheckinCard), 85, nil, true, boardTime)
		if b.Wallet != nil || b.Tasks[0].CanClaim {
			t.Fatal("ambiguous or inactive rules enabled a claim")
		}
	}
	swapped := strings.NewReplacer("<th>当前</th><th>领取条件</th>", "<th>领取条件</th><th>当前</th>",
		"3,000 / 3,000</td><td>≥ 2,700", "≥ 2,700</td><td>3,000 / 3,000",
		"62.5%</td><td>≥ 0%", "≥ 0%</td><td>62.5%",
		"900</td><td>≤ 1,000", "≤ 1,000</td><td>900").Replace(page)
	disabled := strings.Replace(dailyCheckinCard, "<button ", "<button disabled ", 1)
	b := assess(boardFixture(t, swapped, disabled+boardCard("card", "daily", "未完成")), 85, nil, true, boardTime)
	if b.Wallet == nil || b.Wallet.Available != "900" || b.Quota.Rate == nil || *b.Quota.Rate != "62.5" ||
		findTask(b, "checkin").CanClaim || findTask(b, "card").CanClaim {
		t.Fatal("misread swapped cells, inactive check-in or unfinished task")
	}
}

func TestDirectPayoutRechecksAfterCheckin(t *testing.T) {
	settings := defaults()
	settings.AutoDaily, settings.AutoCheckin = true, true
	h, id, _ := startScheduleTest(t, settings)
	balance := "1,000"
	var posts []string
	h.open = func(*Account) session {
		return mockPortal(t, Storage{}, func(r *http.Request) (*http.Response, error) {
			if r.Method == "GET" && r.URL.String() == boardURL {
				// Even if a stale form remains enabled, the new balance blocks it.
				return campusReply(200, directPage(balance)+boardCard("card", "daily", "已完成")+dailyCheckinCard), nil
			}
			if r.Method != "POST" || r.URL.String() != claimURL {
				t.Fatal("unexpected request, including renewal")
			}
			posts = append(posts, r.PostFormValue("task_id"))
			balance = "2,000"
			return campusReply(200, `{"ok":true,"amount":1000}`), nil
		})
	}
	runDueCheck(h, id)
	v := serviceCall(t, h, command{action: "sync", id: id})
	if strings.Join(posts, ",") != "checkin" || !findTask(v.Snapshot, "checkin").Claimed || findTask(v.Snapshot, "card").CanClaim ||
		v.Snapshot.Wallet.BalanceGap != 1000 {
		t.Fatalf("did not stop after immediate payout: %v", posts)
	}
	balance = "900"
	serviceCall(t, h, command{action: "sync", id: id})
	if strings.Join(posts, ",") != "checkin,card" {
		t.Fatalf("wrong sequence after balance dropped: %v", posts)
	}
}
