package main

import (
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
func hasWallet(doc *goquery.Document) bool {
	if walletForms(doc).Find("button[name=action]").Length() > 0 {
		return true
	}
	return doc.Find("#wallet-history").FilterFunction(func(_ int, el *goquery.Selection) bool {
		return el.Closest(outsideWallet+", form").Length() == 0
	}).Length() == 1 && renewalRows(doc).Length() > 0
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
func personalUsage(doc *goquery.Document) string {
	if hasWallet(doc) {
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
	if !hasWallet(doc) {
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
	for _, row := range renewalRows(doc).EachIter() {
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

func renewalRows(doc *goquery.Document) *goquery.Selection {
	return doc.Find("table tbody tr").FilterFunction(func(_ int, row *goquery.Selection) bool {
		return row.Closest(outsideWallet+", form").Length() == 0 && strings.Contains(boardText(row.Closest("table").ChildrenFiltered("thead")), "续领条件")
	})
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
	rows := renewalRows(doc).FilterFunction(func(_ int, row *goquery.Selection) bool {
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
