package main

import (
	"cmp"
	"regexp"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

const (
	inactive  = "template, [hidden], [inert], [aria-hidden=true], script, style, svg, #px-pool, .pkg"
	taskForms = `form[data-task], form[action="/qoder/api/claim"], form[action="` + claimURL + `"]`
	headings  = "h1, h2, h3, h4, h5, h6, [role=heading]"
)

var groupLabel = regexp.MustCompile(`^(每日|每月|悬赏)(任务|委托|挑战|奖励)?(?:\s+[0-9 /]+)?$`)

// Credentials stay in the parser and are never copied into a Board.
type taskEntry struct {
	task  Task
	token string
}

func taskCategory(form *goquery.Selection, fallback string) string {
	switch cat := cmp.Or(form.Closest("[data-cat]").AttrOr("data-cat", ""), fallback); cat {
	case "daily", "monthly", "invite":
		return cat
	}
	return "other"
}

// Prefer explicit task boundaries. A nested control must not borrow a
// completion badge or a heading from another task or the surrounding page.
func taskCard(form *goquery.Selection) *goquery.Selection {
	fallback := form
	for row := form.Parent(); row.Length() > 0 && !row.Is("body, main, html"); row = row.Parent() {
		if row.Find(taskForms).Length() != 1 {
			break
		}
		if row.Is("[data-cat], article, li, tr, [role=listitem]") {
			return row
		}
		if fallback.Is("form") && (row.Find(headings+", [role=status], [data-status]").Length() != 0 || taskStatus(row, form) != "") {
			fallback = row
		}
	}
	return fallback
}

func taskStatus(card, form *goquery.Selection) string {
	// Status can also be printed on a disabled submit button.
	button := boardText(form.Find("button").First())
	if taskState.MatchString(button) && (claimedTag.MatchString(button) || strings.Contains(button, "已签到")) {
		return button
	}
	var result string
	for _, el := range card.Find("*").AddSelection(card).EachIter() {
		status := el.AttrOr("data-status", "")
		if status == "" && !el.Is("form, button") {
			status = directText(el)
		}
		if !taskState.MatchString(status) {
			continue
		}
		if el.Closest(inactive).Length() != 0 || el.AddSelection(el.ParentsUntilSelection(card)).Is("details, button, p, a, [role=note], "+headings) {
			continue
		}
		if claimedTag.MatchString(status) || strings.Contains(status, "已签到") {
			return status
		}
		if result == "" || incompleteTag.MatchString(status) {
			result = status
		}
	}
	return result
}

func taskReason(card *goquery.Selection, status string) string {
	if reason := boardText(card.Find(".why, [role=note]").First()); reason != "" {
		return reason
	}
	for _, el := range card.ChildrenFiltered("span, small").EachIter() {
		if text := boardText(el); text != "" && text != status && !taskReward.MatchString(text) {
			return text
		}
	}
	return ""
}

func readTask(form *goquery.Selection, id, group string, wallet bool) taskEntry {
	card := taskCard(form)
	category := taskCategory(form, group)
	title := cmp.Or(form.AttrOr("data-title", ""), boardText(card.Find(headings+", th[scope=row]").First()), form.AttrOr("aria-label", ""), id)
	reward := taskReward.FindString(title)
	title = strings.TrimSpace(strings.TrimSuffix(title, reward))
	if reward == "" {
		reward = boardText(card.Find(".amt").First())
	}
	status := taskStatus(card, form)
	desc := boardText(card.Find("p, .desc").First())
	t := Task{ID: id, Title: boardClip(title, 120), Category: category, Description: boardClip(desc, 260),
		Amount: boardClip(reward, 32), Status: status, Why: boardClip(taskReason(card, status), 260)}
	t.Claimed = claimedTag.MatchString(status) || strings.HasSuffix(status, "已领") || !wallet && card.ParentsFiltered(".done").Length() > 0
	if id == "checkin" {
		t.Claimed = t.Claimed || strings.Contains(status, "已签到")
		if form.Closest("[data-cat]").Length() == 0 {
			t.Category = "daily"
		}
	}
	switch {
	case t.Claimed, strings.Contains(status, "已完成"):
		t.Done = new(true)
	case incompleteTag.MatchString(status):
		t.Done = new(false)
	}
	token := submitToken(form)
	action := form.AttrOr("action", "")
	input := form.Find("input[name=task_id]")
	if action != "" && action != "/qoder/api/claim" && action != claimURL ||
		!strings.EqualFold(form.AttrOr("method", "post"), "post") ||
		input.Length() > 1 || input.AttrOr("value", id) != id {
		token = ""
	}
	return taskEntry{t, token}
}

// A signed receipt can replace the shortcut altogether. Only an explicit,
// standalone receipt counts, never words in instructions or history.
func signedReceipt(doc *goquery.Document) bool {
	for _, el := range doc.Find("*").EachIter() {
		if text := directText(el); (text == "今日已签到" || text == "今天已签到") &&
			el.Closest(inactive+", form, [data-cat], details, dialog, p, a, [role=dialog]").Length() == 0 {
			return true
		}
	}
	return false
}

// Resolve one instruction per ID for both the dashboard and the POST path.
// Only check-in is known to have interchangeable shortcuts. A disagreement
// blocks that ID alone, leaving the rest of the board usable.
func resolveTasks(doc *goquery.Document, wallet *Wallet) []taskEntry {
	byID := make(map[string][]taskEntry)
	var order []string
	group := "other"
	for _, el := range doc.Find(taskForms + ", " + headings + ", legend, summary, header, div, .group").EachIter() {
		if el.Closest(inactive).Length() != 0 {
			continue
		}
		if !el.Is("form") {
			if el.Is("div") && el.Children().Length() != 0 && !el.HasClass("group") {
				continue
			}
			if m := groupLabel.FindStringSubmatch(boardText(el)); m != nil && el.Closest("form, details, dialog").Length() == 0 {
				switch m[1] {
				case "每日":
					group = "daily"
				case "每月":
					group = "monthly"
				case "悬赏":
					group = "invite"
				}
			}
			continue
		}
		id := el.AttrOr("data-task", el.Find("input[name=task_id]").AttrOr("value", ""))
		if !boardID.MatchString(id) {
			continue
		}
		if len(byID[id]) == 0 {
			order = append(order, id)
		}
		byID[id] = append(byID[id], readTask(el, id, group, wallet != nil))
	}
	signed := wallet != nil && signedReceipt(doc)
	if signed && len(byID["checkin"]) == 0 {
		order = append(order, "checkin")
		byID["checkin"] = []taskEntry{{task: Task{ID: "checkin", Category: "daily"}}}
	}
	out := make([]taskEntry, 0, len(order))
	for _, id := range order {
		entries := byID[id]
		entry := entries[0]
		t := &entry.task
		if id == "checkin" {
			t.Title, t.Category = "每日签到", "daily"
			t.Claimed = signed
			for _, other := range entries {
				t.Claimed = t.Claimed || other.task.Claimed
				t.Amount = cmp.Or(t.Amount, other.task.Amount)
				t.Why = cmp.Or(t.Why, other.task.Why)
				if other.task.Category != "daily" || other.token != entry.token {
					entry.token = ""
					t.Why = "官网签到入口状态不一致，请刷新后核实"
				}
			}
			t.Done = new(t.Claimed)
			t.Status = "今日未签到"
			if t.Claimed {
				t.Status, t.Why = "今日已签到", ""
			}
		} else if len(entries) > 1 {
			entry.token = ""
			t.Done, t.Claimed = nil, false
			t.Status, t.Why = "待核验", "官网有多个相同编号的任务，已暂停该项领取"
		}
		t.Enabled = entry.token != "" && !t.Claimed && (id == "checkin" || t.Done != nil && *t.Done)
		// An active shortcut must not override the daily balance ceiling.
		// Other rewards can have their own rules, so honor their own forms.
		if t.Enabled && t.Category == "daily" && wallet != nil && wallet.Direct && wallet.BalanceGap > 0 {
			t.Enabled = false
			t.Why = cmp.Or(t.Why, "可用额度高于官网领取上限")
		}
		out = append(out, entry)
	}
	return out
}
