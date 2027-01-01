package main

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// Direct wallets check eligibility before paying. Older snapshots have no
// Direct flag and keep the queue and renewal semantics.
type Wallet struct {
	Direct     bool   `json:"direct,omitempty"`
	SeatUsed   string `json:"seat_used,omitempty"`
	BalanceGap int64  `json:"balance_gap,omitempty"`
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

const walletControls = `form[action="/qoder/wallet"], form[action="` + walletURL + `"]`
const outsideWallet = inactive + ", [data-task], [data-cat], .task"

func walletForms(doc *goquery.Document) *goquery.Selection {
	return doc.Find(walletControls).FilterFunction(func(_ int, form *goquery.Selection) bool {
		return form.Closest(outsideWallet).Length() == 0 && strings.EqualFold(form.AttrOr("method", ""), "post")
	})
}

// The wallet's POST endpoint identifies the queue even if the theme moves
// the switch or removes every presentation class. A quota table alone does
// not unlock queued claims on old pages.
func hasQueue(doc *goquery.Document) bool {
	if walletForms(doc).Find("button[name=action]").Length() > 0 {
		return true
	}
	return doc.Find("#wallet-history").FilterFunction(func(_ int, el *goquery.Selection) bool {
		return el.Closest(outsideWallet+", form").Length() == 0
	}).Length() == 1 && walletRows(doc, "续领条件").Length() > 0
}

// A disable action or ambiguous control must never be posted.
func renewalSwitch(doc *goquery.Document) (state *bool, token string) {
	form := walletForms(doc)
	button := form.Find("button")
	if form.Length() != 1 || button.Length() != 1 || !button.Is(`[type=submit][role=switch][aria-label="自动续领"][name=action]`) {
		return nil, ""
	}
	switch {
	case button.Is(`[aria-checked=true][value=disable]`):
		return new(true), ""
	case button.Is(`[aria-checked=false][value=enable]`):
		if csrf := submitToken(form); csrf != "" {
			return new(false), csrf
		}
	}
	return nil, ""
}

var (
	balanceValue = regexp.MustCompile(`当前可用\s*[：:]?\s*([0-9][0-9,]*)`)
	pendingValue = regexp.MustCompile(`待发放\s*[：:]?\s*([0-9][0-9,]*)`)
	nextValue    = regexp.MustCompile(`下一笔[^+]{0,64}\+\s*([0-9][0-9,]*)`)
	walletNumber = regexp.MustCompile(`^[0-9][0-9,]*$`)
)

func directText(el *goquery.Selection) string {
	return strings.TrimSpace(el.Contents().Not("*").Text())
}

// Match the personal "已用" counter only in a wallet, not the pool,
// ledger history, or the separate seat row in the renewal table.
func personalUsage(doc *goquery.Document, wallet bool) string {
	if wallet {
		var match string
		for _, el := range doc.Find("div, span, p, dd, output, small, strong").EachIter() {
			if !strings.HasPrefix(directText(el), "已用") || el.Closest(outsideWallet+", form, table, dialog, aside").Length() != 0 {
				continue
			}
			row := el
			if !quotaPair.MatchString(boardText(el)) {
				row = el.Parent()
			}
			text := boardText(row)
			if !strings.HasPrefix(text, "已用") || len(quotaPair.FindAllString(text, 2)) != 1 || strings.Contains(text, "共享池") {
				continue
			}
			if match != "" && match != text {
				return ""
			}
			match = text
		}
		if match != "" {
			return match
		}
	}
	// Older pages sometimes have only an unlabeled percentage.
	return boardText(doc.Find(".px-used").First())
}

// Walk out from a label only as far as its own value. Ignore task text,
// payment history, and the shared pool even when their numbers look valid.
func walletField(el *goquery.Selection, pattern *regexp.Regexp) string {
	for row := el; row.Length() > 0 && !row.Is("html, body, main"); row = row.Parent() {
		if row.Find("form[data-task]:not([data-task=checkin])").Length() > 0 {
			break
		}
		text := boardText(row)
		if strings.Contains(text, "共享池") {
			break
		}
		if m := pattern.FindStringSubmatch(text); m != nil {
			return boardClip(m[1], 32)
		}
		if row.Is("button, tr, article, li") {
			break
		}
	}
	return ""
}

func readWallet(doc *goquery.Document) *Wallet {
	if direct := directWallet(doc); direct != nil {
		return direct
	}
	if !hasQueue(doc) {
		return nil
	}
	state, _ := renewalSwitch(doc)
	w := &Wallet{AutoRenew: state}
	for _, el := range doc.Find("*").EachIter() {
		label := directText(el)
		if !strings.Contains(label, "当前可用") && !strings.Contains(label, "待发放") && !strings.Contains(label, "下一笔") {
			continue
		}
		if el.Closest(outsideWallet+", form, table, #w-paid, #w-lost").Length() != 0 {
			continue
		}
		switch {
		case strings.Contains(label, "当前可用") && w.Available == "":
			w.Available = walletField(el, balanceValue)
		case strings.Contains(label, "待发放") && w.Pending == "":
			w.Pending = walletField(el, pendingValue)
		case strings.Contains(label, "下一笔") && w.NextAmount == "":
			w.NextAmount = walletField(el, nextValue)
		}
	}
	// An explicit next payout may be smaller than a queued item's total.
	for _, stamp := range doc.Find("time").EachIter() {
		if stamp.Closest(outsideWallet+", form, #w-paid, #w-lost").Length() != 0 {
			continue
		}
		for row := stamp.Parent(); row.Length() > 0 && !row.Is("body, html, main"); row = row.Parent() {
			if row.Find("time").Length() != 1 {
				break
			}
			text := boardText(row)
			if strings.Contains(text, "已发放") || strings.Contains(text, "已过期") {
				break
			}
			if !strings.Contains(text, "下一笔") && !strings.Contains(text, "待发放") {
				continue
			}
			w.NextExpiry = boardClip(boardText(stamp), 60)
			for _, n := range stamp.ParentsUntilSelection(row).AddSelection(row).Find("b, strong, output").EachIter() {
				if walletNumber.MatchString(boardText(n)) && n.Closest("[hidden]").Length() == 0 {
					if w.NextAmount == "" {
						w.NextAmount = boardClip(boardText(n), 32)
					}
					break
				}
			}
			break
		}
		if w.NextExpiry != "" {
			break
		}
	}
	var rules []string
	for _, row := range walletRows(doc, "续领条件").EachIter() {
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

func walletRows(doc *goquery.Document, heading string) *goquery.Selection {
	return doc.Find("table").FilterFunction(func(_ int, table *goquery.Selection) bool {
		if table.Closest(outsideWallet+", form, #wallet-history").Length() != 0 {
			return false
		}
		header := boardText(table.ChildrenFiltered("thead").Find("th"))
		return header == "用量 当前 "+heading || header == "用量 "+heading+" 当前"
	}).ChildrenFiltered("tbody").Not(inactive).ChildrenFiltered("tr").Not(inactive)
}

func walletCells(row *goquery.Selection) (string, string, bool) {
	headers := row.Closest("table").ChildrenFiltered("thead").Find("th")
	cells := row.Children()
	if headers.Length() != 3 || cells.Length() != 3 || !cells.First().Is("th") {
		return "", "", false
	}
	current, condition := boardText(cells.Eq(1)), boardText(cells.Eq(2))
	switch boardText(headers) {
	case "用量 当前 续领条件", "用量 当前 领取条件":
	case "用量 续领条件 当前", "用量 领取条件 当前":
		current, condition = condition, current
	default:
		return "", "", false
	}
	return current, condition, true
}

const creditCount = `(?:[0-9]+|[0-9]{1,3}(?:,[0-9]{3})+)`

var (
	creditValue   = regexp.MustCompile(`^` + creditCount + `$`)
	creditCeiling = regexp.MustCompile(`^(?:≤|<=)\s*(` + creditCount + `)$`)
)

func balanceGap(current, condition string) int64 {
	match := creditCeiling.FindStringSubmatch(condition)
	if match == nil {
		return 0
	}
	balance, balanceErr := strconv.ParseInt(strings.ReplaceAll(current, ",", ""), 10, 64)
	limit, limitErr := strconv.ParseInt(strings.ReplaceAll(match[1], ",", ""), 10, 64)
	if balanceErr != nil || limitErr != nil {
		return 0
	}
	return max(0, balance-limit)
}

// The direct payout page has no renewal form. Require a single personal
// claim table with distinct rows, even when a theme drops all classes/IDs.
func directWallet(doc *goquery.Document) *Wallet {
	rows := walletRows(doc, "领取条件")
	if rows.Closest("table").Length() != 1 {
		return nil
	}
	w := &Wallet{Direct: true}
	var rules []string
	seen := make(map[string]bool)
	for _, row := range rows.EachIter() {
		label := boardText(row.ChildrenFiltered("th"))
		if label != "席位已用" && label != "总使用率" && label != "可用额度" {
			continue
		}
		current, condition, ok := walletCells(row)
		if !ok || seen[label] {
			return nil
		}
		seen[label] = true
		rules = append(rules, label+" "+boardClip(condition, 32))
		switch label {
		case "席位已用":
			if quotaPair.FindString(current) == current {
				w.SeatUsed = boardClip(current, 40)
			}
		case "可用额度":
			if creditValue.MatchString(current) {
				w.Available = boardClip(current, 32)
				w.BalanceGap = balanceGap(current, condition)
			}
		}
	}
	if len(seen) != 3 {
		return nil
	}
	w.Conditions = strings.Join(rules, " · ")
	return w
}

// The seat pair is only part of the balance. Read the total percentage
// and its minimum from their own cells in the corresponding rules table.
func walletUsage(doc *goquery.Document, direct bool) (rate, limit string) {
	heading := "续领条件"
	if direct {
		heading = "领取条件"
	}
	rows := walletRows(doc, heading).FilterFunction(func(_ int, row *goquery.Selection) bool {
		return boardText(row.ChildrenFiltered("th")) == "总使用率"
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
