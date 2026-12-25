package main

import (
	"encoding/json"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Presentation attributes can change every day. Keep the same form contract
// and user-visible labels while replacing the site's layout and wrappers.
func unstyled(page string) string {
	return regexp.MustCompile(` (?:class|style|id)="[^"]*"`).ReplaceAllString(page, "")
}

func TestWalletWithoutPresentationAttributes(t *testing.T) {
	for _, page := range []string{
		pixelWallet(walletCheckinForm) + dailyCheckinCard + campusCard,
		dailyCheckinCard + campusCard + walletPage(walletCheckinForm),
		campusCard + pixelWallet("今日已签到") + dailyCheckinCard,
	} {
		original := assess(boardFixture(t, page, ""), 85, nil, true, boardTime)
		plain := assess(boardFixture(t, unstyled(page), ""), 85, nil, true, boardTime)
		if !reflect.DeepEqual(original.Wallet, plain.Wallet) || !reflect.DeepEqual(original.Quota, plain.Quota) {
			t.Fatalf("lost wallet details without styles: %+v / %+v", original.Wallet, plain.Wallet)
		}
		for _, task := range original.Tasks {
			other := findTask(plain, task.ID)
			if other == nil || other.Category != task.Category || other.Claimed != task.Claimed || other.CanClaim != task.CanClaim || other.Amount != task.Amount {
				t.Fatalf("task %s changed with style", task.ID)
			}
		}
	}
}

func TestTaskIDsAreIndependentOfPlacement(t *testing.T) {
	checkin := unstyled(walletCheckinForm)
	page := `<aside><nav>` + checkin + `</nav></aside>
	<section><h2>每月挑战</h2>
	<table><tbody><tr><th scope="row">无线网 +1,000</th><td>已完成</td>
	<td><form method="post" action="/qoder/api/claim"><input name="task_id" value="wifi">
	<input name="csrf" value="test-wifi"><input type="submit" value="领取"></form></td></tr></tbody></table>
	</section><footer>` + checkin + `</footer>` + unstyled(pixelWallet("")+dailyCheckinCard)
	b := assess(boardFixture(t, page, checkin), 100, nil, false, boardTime)
	if len(b.Tasks) != 2 || b.Wallet == nil || !findTask(b, "checkin").CanClaim || !findTask(b, "wifi").CanClaim ||
		findTask(b, "wifi").Category != "monthly" || findTask(b, "wifi").Title != "无线网" {
		t.Fatalf("failed to resolve controls without styles: %+v", b.Tasks)
	}
	data, _ := json.Marshal(b)
	if strings.Contains(string(data), "test-") {
		t.Fatal("form credentials in snapshot")
	}
	posts := 0
	s := mockPortal(t, Storage{}, func(r *http.Request) (*http.Response, error) {
		posts++
		if r.URL.String() != claimURL || r.PostFormValue("task_id") != "checkin" || r.PostFormValue("csrf") != "test-checkin" {
			t.Fatal("wrong check-in request")
		}
		return campusReply(200, `{"ok":true,"reason":"saved","amount":2000}`), nil
	})
	s.board = page
	if result, err := s.Claim("checkin"); err != nil || !result.OK || posts != 1 {
		t.Fatalf("POST count=%d err=%v", posts, err)
	}
}

func TestConflictingTaskIsIsolatedAcrossRefreshes(t *testing.T) {
	settings := defaults()
	settings.AutoCheckin, settings.AutoDaily, settings.AutoMonthly = true, true, true
	h, id, _ := startScheduleTest(t, settings)
	bad := boardCard("conflict", "daily", "已完成")
	page := unstyled(pixelWallet(walletCheckinForm) + dailyCheckinCard + bad + bad + campusCard)
	var posts []string
	h.open = func(*Account) session {
		return mockPortal(t, Storage{}, func(r *http.Request) (*http.Response, error) {
			if r.Method == "GET" && r.URL.String() == boardURL {
				return campusReply(200, page), nil
			}
			if r.URL.String() != claimURL {
				t.Fatal("unexpected request")
			}
			posts = append(posts, r.PostFormValue("task_id"))
			return campusReply(200, `{"ok":true,"reason":"saved","amount":2000}`), nil
		})
	}
	runDueCheck(h, id)
	result := serviceCall(t, h, command{action: "sync", id: id})
	b := result.Snapshot
	if result.State != "online" || len(b.Tasks) != 3 || !slices.Equal(posts, []string{"checkin", "wifi"}) {
		t.Fatalf("unexpected sync result %s, submissions %v", result.State, posts)
	}
	if task := findTask(b, "conflict"); task == nil || task.CanClaim || !strings.Contains(task.Reason, "相同编号") {
		t.Fatal("ambiguous task was not isolated")
	}
}

func TestIgnoreInactiveFormsAndInstructions(t *testing.T) {
	bad := strings.Replace(walletCheckinForm, "test-checkin", "other", 1)
	page := unstyled(pixelWallet(walletCheckinForm)+dailyCheckinCard) +
		`<template>` + bad + `</template><div hidden>` + bad + `</div><aside aria-hidden="true">` + bad + `</aside>
		<details><summary>常见问题</summary><span>今日已签到</span></details>
		<article data-cat="monthly"><h4>任务</h4><p><span>已完成</span></p>
		<form data-task="help"><input name="csrf" value="x"><button>领取</button></form></article>`
	b := assess(boardFixture(t, page, campusCard), 85, nil, true, boardTime)
	if len(b.Tasks) != 3 || !findTask(b, "checkin").CanClaim || findTask(b, "help").CanClaim {
		t.Fatalf("misread hidden or descriptive text: %+v", b.Tasks)
	}
}

func TestMovedControlsWithNoHeadings(t *testing.T) {
	page := `<main><section><span>当前可用</span><output>650</output></section>
	<section><label>待发放</label><output>8,000</output></section>
	<section><button>下一笔 +2,000</button><time>次日到期</time></section>
	<form action="/qoder/wallet" method="post"><input name="csrf" value="test-switch">
	<button role="switch" type="submit" name="action" value="enable" aria-label="自动续领" aria-checked="false"></button></form>
	<legend>每月任务</legend><section><mark>已完成</mark>
	<form data-task="network" data-title="校园网络"><input name="csrf" value="test-net"><button>领取</button></form></section>
	<section><form data-task="waiting" data-status="未完成" data-cat="daily">
	<input name="csrf" value="test-wait"><button>领取</button></form></section>
	<nav><output>今日已签到</output></nav></main>`
	b := assess(boardFixture(t, page, unstyled(dailyCheckinCard)), 85, nil, true, boardTime)
	w := b.Wallet
	if w == nil || w.AutoRenew == nil || *w.AutoRenew || w.Available != "650" || w.Pending != "8,000" || w.NextAmount != "2,000" || w.NextExpiry != "次日到期" {
		t.Fatalf("missing wallet fields %+v", w)
	}
	network := findTask(b, "network")
	if len(b.Tasks) != 3 || !network.CanClaim || network.Category != "monthly" || network.Title != "校园网络" ||
		findTask(b, "waiting").CanClaim || !findTask(b, "checkin").Claimed {
		t.Fatalf("misread relocated tasks %+v", b.Tasks)
	}
}
