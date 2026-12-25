package main

// (2.2.36) Quest transactions: who gave what to whom, recorded once, with explicit people.
//
// A CollectMoney / TransferMoney / AcquireItem / DeliverItem step used to pay out (or hand over) the moment the
// person was within 6 m and had answered you once: "hey" from Ray paid you $500. Its result lived only in memory
// (Paying / Given), so a reload or a retry could pay twice, and the memories said "You paid the player", "paid
// you": a "you" any later summary could turn round.
//
// Now:
//   - each step has prerequisites before anything changes hands (transactionReady): CollectMoney needs the money
//     talked about and the payer agreeing to pay (the topic judge's PaymentAgreed) unless the step says
//     agreement "none"; a refusal or "later" is shown as such and nothing is paid. TransferMoney needs you to have
//     offered to pay in a line to them (or autoPay true). AcquireItem / DeliverItem need the item mentioned in
//     the conversation (or the hand-over done with the actions, as before).
//   - the result is a record on the quest (saved with it): transaction id, quest, step, sender, recipient,
//     amount or item, reason, status. Its key is quest/step: a step whose transaction is completed is never paid
//     again (reload, restart, a duplicate event). One that was started but never confirmed (the game closed in
//     the middle) is "uncertain": not retried on its own; it's reported, and the dashboard can settle it.
//   - memories are written from the record with names, never "you": "Ray paid Jason $500 (Ray's debt)", "Jason
//     paid Ray $500", and the player sees "Ray paid you $500."
//   - a payment this game build can't really make (BuckMe ledger) is recorded as "ledger", not as a real credit.

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

type QuestTransaction struct {
	ID          string    `json:"transactionId"`
	QuestID     string    `json:"questId"`
	ObjectiveID string    `json:"objectiveId"`
	Kind        string    `json:"kind"` // money | item
	SenderID    string    `json:"senderId"`
	SenderName  string    `json:"senderName"`
	RecipientID string    `json:"recipientId"`
	RecipName   string    `json:"recipientName"`
	Amount      int       `json:"amount,omitempty"`
	Currency    string    `json:"currency,omitempty"`
	Item        string    `json:"item,omitempty"`
	Reason      string    `json:"reason,omitempty"`
	Status      string    `json:"status"` // pending, completed, ledger, failed, uncertain
	At          time.Time `json:"at"`
}

func txnKey(qid, oid string) string { return qid + "/" + oid }

// questTxn: the recorded transaction for a step, if any.
func questTxn(qid, oid string) (QuestTransaction, bool) {
	questMu.Lock()
	defer questMu.Unlock()
	q := questByID[qid]
	if q == nil {
		return QuestTransaction{}, false
	}
	for _, t := range q.Transactions {
		if t.ObjectiveID == oid {
			return t, true
		}
	}
	return QuestTransaction{}, false
}

// questTxnOn: the same, on a quest the caller already holds (a step's Tick runs under questMu).
func questTxnOn(q *Quest, oid string) (QuestTransaction, bool) {
	for _, t := range q.Transactions {
		if t.ObjectiveID == oid {
			return t, true
		}
	}
	return QuestTransaction{}, false
}

// putTxn: record (or update) a step's transaction on the live quest, and save.
func putTxn(t QuestTransaction) {
	questMu.Lock()
	defer questMu.Unlock()
	q := questByID[t.QuestID]
	if q == nil {
		return
	}
	for i := range q.Transactions {
		if q.Transactions[i].ObjectiveID == t.ObjectiveID {
			q.Transactions[i] = t
			saveQuestsLocked()
			return
		}
	}
	q.Transactions = append(q.Transactions, t)
	saveQuestsLocked()
}

func txnDone(status string) bool { return status == "completed" || status == "ledger" }

// reconcileTxns: on load, a transaction left "pending" (started, never confirmed: the game or ViceNet closed in
// the middle) becomes "uncertain": not paid again on its own.
func reconcileTxnsLocked() {
	for _, q := range questByID {
		for i := range q.Transactions {
			if q.Transactions[i].Status == "pending" {
				q.Transactions[i].Status = "uncertain"
				docWrite("quests", fmt.Sprintf("%s: a payment that was under way when the game closed (%s → %s, $%d) is uncertain: not paid again on its own",
					q.Title, q.Transactions[i].SenderName, q.Transactions[i].RecipName, q.Transactions[i].Amount))
			}
		}
	}
}

var playerPaysRe = regexp.MustCompile(`(?i)\b(here('s| is| you go)|take (it|this|the (money|cash))|i('ll| will)? pay|paying you|your (money|cash|cut)|got your money|have your money|here,? take)\b`)

// transactionReady: the prerequisites for a step's hand-over, and what's missing (for the progress line).
func transactionReady(q *Quest, o *QuestObjective, sg qSig) (bool, string) {
	switch o.Type {
	case "CollectMoney":
		if pStr(o, "agreement") == "none" { // the step itself says they pay on meeting
			return sg.Replies >= 1, "talk to them"
		}
		if sg.Outcomes["PaymentRefused"] && !sg.Outcomes["PaymentAgreed"] {
			return false, "they won't pay (or want more time)"
		}
		if !sg.Outcomes["PaymentAgreed"] {
			if sg.Outcomes["PaymentRequested"] || sg.Outcomes["TopicIntroduced"] {
				return false, "they haven't agreed to pay yet"
			}
			return false, "bring up the money"
		}
		return true, ""
	case "TransferMoney":
		if pBoolDef(o, "autoPay", false) || sg.Outcomes["PlayerOfferedPay"] {
			return true, ""
		}
		return false, "offer them the money (say it to them)"
	case "AcquireItem", "DeliverItem":
		if sg.Outcomes["ItemMentioned"] {
			return true, ""
		}
		return false, "talk about " + pStr(o, "item")
	}
	return sg.Replies >= 1, ""
}

// noteTxnLine: a line between you and a money / item step's person, for the deterministic prerequisites.
func noteTxnLine(q Quest, o QuestObjective, speaker, text string) {
	k := q.ID + "/" + o.ID
	set := ""
	switch o.Type {
	case "TransferMoney":
		if speaker == "player" && playerPaysRe.MatchString(text) {
			set = "PlayerOfferedPay"
		}
	case "AcquireItem", "DeliverItem":
		it := pStr(&o, "item")
		for _, w := range itemWords(it) {
			if strings.Contains(strings.ToLower(text), w) {
				set = "ItemMentioned"
				break
			}
		}
	}
	if set == "" {
		return
	}
	qSigMu.Lock()
	sg := sigOfLocked(k)
	if sg.Outcomes == nil {
		sg.Outcomes = map[string]bool{}
	}
	sg.Outcomes[set] = true
	sg.Evidence = append(sg.Evidence, fmt.Sprintf("%s: %q → %s", npcNameOrPlayer(speaker), truncate(text, 80), set))
	qSigMu.Unlock()
}

func npcNameOrPlayer(id string) string {
	if id == "player" {
		return playerName()
	}
	return npcName(id)
}

// moneyTxn: a step's payment, recorded and made once. from/to: "player" or the NPC; returns done, message.
func moneyTxn(q Quest, o QuestObjective, n NPC, toPlayer bool, reason string) (bool, string) {
	a := int(pNum(&o, "amount", 0))
	if t, ok := questTxn(q.ID, o.ID); ok {
		switch {
		case txnDone(t.Status):
			return true, "" // already paid: never twice
		case t.Status == "uncertain":
			return false, fmt.Sprintf("the $%s payment with %s may already have gone through: settle it on the dashboard (Quests)", commas(a), n.Name)
		}
	}
	t := QuestTransaction{ID: fmt.Sprintf("tx-%s-%s", q.ID, o.ID), QuestID: q.ID, ObjectiveID: o.ID, Kind: "money", Amount: a, Currency: "USD",
		Reason: reason, Status: "pending", At: time.Now()}
	if toPlayer {
		t.SenderID, t.SenderName, t.RecipientID, t.RecipName = n.VNID, n.Name, "player", playerName()
	} else {
		t.SenderID, t.SenderName, t.RecipientID, t.RecipName = "player", playerName(), n.VNID, n.Name
	}
	putTxn(t)
	var r int
	if toPlayer {
		r = giveToPlayer(a)
	} else {
		r = takeFromPlayer(a)
	}
	switch r {
	case payShort:
		t.Status = "failed"
		putTxn(t)
		return false, fmt.Sprintf("you need $%s on you to pay %s", commas(a), n.Name)
	case payFailed:
		t.Status = "failed"
		putTxn(t)
		return false, ""
	case payLedger:
		t.Status = "ledger" // this build's money can't be changed: kept as a ledger entry, not claimed as real
	default:
		t.Status = "completed"
	}
	putTxn(t)
	txnMemories(q, t)
	if toPlayer {
		return true, fmt.Sprintf("%s paid you $%s.", n.Name, commas(a))
	}
	return true, fmt.Sprintf("You paid %s $%s.", n.Name, commas(a))
}

// itemTxn: an item hand-over, recorded once.
func itemTxn(q Quest, o QuestObjective, n NPC, toPlayer bool) {
	t := QuestTransaction{ID: fmt.Sprintf("tx-%s-%s", q.ID, o.ID), QuestID: q.ID, ObjectiveID: o.ID, Kind: "item", Item: pStr(&o, "item"),
		Reason: q.Title, Status: "completed", At: time.Now()}
	if toPlayer {
		t.SenderID, t.SenderName, t.RecipientID, t.RecipName = n.VNID, n.Name, "player", playerName()
	} else {
		t.SenderID, t.SenderName, t.RecipientID, t.RecipName = "player", playerName(), n.VNID, n.Name
	}
	putTxn(t)
	txnMemories(q, t)
}

// txnMemories: memories from the record, with names (the payer, the payee): never an ambiguous "you".
func txnMemories(q Quest, t QuestTransaction) {
	what := fmt.Sprintf("$%s", commas(t.Amount))
	if t.Kind == "item" {
		what = t.Item
	}
	why := ""
	if t.Reason != "" {
		why = " (" + t.Reason + ")"
	}
	verb := "paid"
	if t.Kind == "item" {
		verb = "gave"
	}
	fact := fmt.Sprintf("%s %s %s %s%s.", t.SenderName, verb, t.RecipName, what, why)
	for _, id := range []string{t.SenderID, t.RecipientID} {
		if id == "" || id == "player" {
			continue
		}
		if n, ok := apiPerson(id); ok && n.Key != "" {
			addMemory(n.Key, fact)
		}
	}
	emitEvent("quest_transaction", map[string]any{"transaction_id": t.ID, "quest_id": t.QuestID, "objective_id": t.ObjectiveID, "kind": t.Kind,
		"sender": t.SenderName, "recipient": t.RecipName, "amount": t.Amount, "item": t.Item, "reason": t.Reason, "status": t.Status},
		"", "", EmitOpts{Text: fact, Importance: 2})
	docWrite("quests", q.Title+": "+fact+" ["+t.Status+"]")
}
