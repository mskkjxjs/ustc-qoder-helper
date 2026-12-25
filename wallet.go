package main

import (
	"cmp"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// A wallet queues rewards independently of the conditions for paying them out.
// Keep the switch token in the campus session, never in a stored snapshot.
type Wallet struct {
	AutoRenew  *bool  `json:"auto_renew"`
	Available  string `json:"available"`
	Pending    string `json:"pending"`
	NextAmount string `json:"next_amount"`
	NextExpiry string `json:"next_expiry"`
	Conditions string `json:"conditions"`
}

// Keep trailing zeros because they determine the precision of a rounded reading.
const walletPercent = `(100(?:\.0+)?|\d{1,2}(?:\.\d+)?)\s*[%％]$`

var (
	walletRate    = regexp.MustCompile(`^` + walletPercent)
	walletMinimum = regexp.MustCompile(`^(?:≥|>=)\s*` + walletPercent)
)

const outsideWallet = "template, [hidden], form, .task, [data-cat], .pkg, #px-pool"

func walletPanel(doc *goquery.Document) *goquery.Selection {
	return doc.Find(".wallet").FilterFunction(func(_ int, panel *goquery.Selection) bool {
		return panel.Closest(outsideWallet).Length() == 0 &&
			panel.Find(`#wallet-rules, #wallet-history, form[action="/qoder/wallet"]`).Length() > 0
	})
}

// The pixel theme moves the personal balance and check-in above .wallet.
// Scope that header to the same account panel, never to the shared pool.
func walletHeader(panel *goquery.Selection) *goquery.Selection {
	head := panel.Parent().Filter(".px-wallet").ChildrenFiltered(".px-head")
	if head.Length() != 1 || head.Closest(outsideWallet).Length() != 0 {
		return head.Slice(0, 0)
	}
	return head
}

// Require the site's explicit enable action and matching switch state. A
// disable action, a generic toggle or ambiguous markup must never be posted.
func renewalSwitch(panel *goquery.Selection) (state *bool, token string) {
	form := panel.Find(`form[action="/qoder/wallet"]`)
	if panel.Length() != 1 || form.Length() != 1 || !strings.EqualFold(form.AttrOr("method", ""), "post") ||
		form.Closest("template, [hidden], [data-task]").Length() != 0 {
		return nil, ""
	}
	button := form.Find("button")
	if button.Length() != 1 || !button.Is(`[type=submit][role=switch][aria-label="自动续领"][name=action]`) {
		return nil, ""
	}
	switch {
	case button.Is(`[aria-checked=true][value=disable]`):
		return new(true), ""
	case button.Is(`[aria-checked=false][value=enable]`) && form.Find("input[name=csrf]").Length() == 1:
		if csrf := submitToken(form); csrf != "" {
			return new(false), csrf
		}
	}
	return nil, ""
}

func readWallet(panel *goquery.Selection) *Wallet {
	state, _ := renewalSwitch(panel)
	next := panel.Find(".w-list .w-item").First()
	if next.Length() == 0 {
		next = panel.Find("#wallet-history .w-next").FilterFunction(func(_ int, marker *goquery.Selection) bool {
			return marker.Closest("[hidden], template, #w-paid, #w-lost").Length() == 0
		}).Closest(".w-item").First()
	}
	// A queued item can cover several installments. Prefer the amount
	// explicitly labelled as the next payout over the whole item's value.
	payout := boardText(panel.Find(".w-ledger .px-next b").First())
	available := boardText(panel.Find(".w-balance b").First())
	if available == "" {
		available = boardText(walletHeader(panel).Find(".px-total strong").First())
	}
	w := &Wallet{
		AutoRenew:  state,
		Available:  boardClip(available, 32),
		Pending:    boardClip(boardText(panel.Find(".w-list .w-sum, .w-ledger .w-sum").First()), 32),
		NextAmount: boardClip(cmp.Or(strings.TrimPrefix(payout, "+"), boardText(next.Find(".w-value").First())), 32),
		NextExpiry: boardClip(boardText(next.Find("time").First()), 60),
	}
	var rules []string
	for _, row := range panel.Find("#wallet-rules tbody tr").EachIter() {
		label := boardText(row.ChildrenFiltered("th"))
		switch label {
		case "席位已用", "总使用率", "可用额度":
			if _, condition, ok := walletCells(row); ok {
				rules = append(rules, label+" "+boardClip(condition, 32))
			}
		}
	}
	w.Conditions = strings.Join(rules, " · ")
	return w
}

// The wallet shortcut and the daily card submit the same check-in. Resolve
// all its forms together, both for the snapshot and immediately before POST.
func readWalletCheckin(doc *goquery.Document, panel *goquery.Selection) (*Task, string, error) {
	if panel.Length() != 1 {
		return nil, "", nil
	}
	slot := panel.AddSelection(walletHeader(panel)).Find(".w-checkin")
	if slot.Length() != 1 || slot.Closest(outsideWallet).Length() != 0 {
		return nil, "", nil
	}
	const selector = `form[data-task="checkin"]`
	shortcut := slot.Find(selector)
	signed := boardText(slot) == "今日已签到"
	if shortcut.Length() == 0 && !signed {
		return nil, "", nil
	}
	other := doc.Find(selector).NotSelection(shortcut)
	if shortcut.Length() > 1 || other.Length() > 1 {
		return nil, "", errDuplicateTask
	}
	t := &Task{ID: "checkin", Title: "每日签到", Category: "daily", Status: "今日未签到"}
	token := submitToken(shortcut)
	if other.Length() == 1 {
		card := other.Closest("[data-cat]")
		if card.AttrOr("data-cat", "") != "daily" || card.Find("form[data-task]").Length() != 1 ||
			other.Closest(".wallet, template, [hidden]").Length() != 0 {
			return nil, "", errDuplicateTask
		}
		t.Amount = boardClip(boardText(card.Find(".amt").First()), 32)
		signed = signed || taskClaimed(card, t.ID, taskStatus(card))
		// Conflicting controls must not enable an extra submission. Only
		// the check-in is unavailable; unrelated tasks can still sync.
		if token != submitToken(other) {
			token = ""
			t.Why = "官网签到入口状态不一致，请刷新后核实"
		}
	}
	if signed {
		t.Status, t.Why, token = "今日已签到", "", ""
	}
	t.Done, t.Claimed, t.Enabled = &signed, signed, token != ""
	return t, token, nil
}

func walletCells(row *goquery.Selection) (string, string, bool) {
	headers := row.Closest("table").ChildrenFiltered("thead").Find("th")
	cells := row.Children()
	if headers.Length() != 3 || cells.Length() != 3 || !cells.First().Is("th") {
		return "", "", false
	}
	current, condition := boardText(cells.Eq(1)), boardText(cells.Eq(2))
	switch boardText(headers) {
	case "用量 当前 续领条件":
	case "用量 续领条件 当前":
		current, condition = condition, current
	default:
		return "", "", false
	}
	return current, condition, true
}

// The wallet's seat pair is only part of the balance. Read the total
// percentage and its minimum from their own cells in the renewal table.
func walletUsage(doc *goquery.Document) (rate, limit string) {
	rows := doc.Find(`#wallet-rules table tbody tr, table[aria-label="续领条件"] tbody tr`).FilterFunction(func(_ int, row *goquery.Selection) bool {
		return boardText(row.ChildrenFiltered("th")) == "总使用率" &&
			row.Closest("template, [hidden], form, .task, [data-cat], .pkg, #px-pool").Length() == 0
	})
	if rows.Length() != 1 {
		return "", ""
	}
	current, condition, ok := walletCells(rows)
	if !ok {
		return "", ""
	}
	if walletRate.MatchString(current) {
		rate = current
	}
	if m := walletMinimum.FindStringSubmatch(condition); m != nil {
		limit = m[1]
	}
	return rate, limit
}
