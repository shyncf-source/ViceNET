package main

// (2.2.5) Quests, phase 1: the types. A quest is a job someone you know offers you by text. You choose Accept,
// Deny or Deny (Silent). The quest manager (quest_manager.go) owns every change of state; objectives are checked
// against the game's own snapshots (quest_objectives.go), never decided by the AI.

import "time"

// QuestStatus: where a quest stands.
type QuestStatus string

const (
	QDraft      QuestStatus = "draft"
	QPending    QuestStatus = "pending" // offered, waiting on your answer
	QAccepted   QuestStatus = "accepted"
	QInProgress QuestStatus = "in_progress"
	QSuspended  QuestStatus = "suspended"
	QCompleted  QuestStatus = "completed"
	QFailed     QuestStatus = "failed"
	QDeclined   QuestStatus = "declined" // Deny and Deny (Silent) both; DecisionMode says which
	QExpired    QuestStatus = "expired"
	QAbandoned  QuestStatus = "abandoned"
	QCancelled  QuestStatus = "cancelled"
)

// terminal: a status nothing moves out of (a late game event or AI answer can't bring it back).
func (s QuestStatus) terminal() bool {
	switch s {
	case QCompleted, QFailed, QDeclined, QExpired, QAbandoned, QCancelled:
		return true
	}
	return false
}

// ObjectiveStatus: where one step stands.
type ObjectiveStatus string

const (
	ObjInactive  ObjectiveStatus = "inactive"
	ObjActive    ObjectiveStatus = "active"
	ObjCompleted ObjectiveStatus = "completed"
	ObjFailed    ObjectiveStatus = "failed"
	ObjSkipped   ObjectiveStatus = "skipped"
)

// QuestLocation: a place in a quest, by name ("Ocean Beach"), by a person's home or work, or by coordinates.
// Resolved to a real point when the quest is validated.
type QuestLocation struct {
	Place        string  `json:"place,omitempty"`
	ActorID      string  `json:"actorId,omitempty"`
	LocationType string  `json:"locationType,omitempty"` // home | work | place (default)
	X            float64 `json:"x,omitempty"`
	Y            float64 `json:"y,omitempty"`
	Z            float64 `json:"z,omitempty"`
	Label        string  `json:"label,omitempty"` // what it's called on the phone and the map
	Resolved     bool    `json:"resolved,omitempty"`
}

// QuestParticipant: a person in the quest, by their ViceNet ID (vn-0021).
type QuestParticipant struct {
	ActorID  string `json:"actorId"`
	Role     string `json:"role,omitempty"`
	Required bool   `json:"required,omitempty"`
}

// QuestObjective: one step. Params are checked by the step's handler.
type QuestObjective struct {
	ID          string          `json:"id"`
	Type        string          `json:"type"`
	Params      map[string]any  `json:"params,omitempty"`
	Description string          `json:"description,omitempty"`
	Optional    bool            `json:"optional,omitempty"`
	Status      ObjectiveStatus `json:"status,omitempty"`
	Progress    string          `json:"progress,omitempty"`
	StartedAt   time.Time       `json:"startedAt,omitempty"`
	StartedGame int64           `json:"startedGameMinute,omitempty"`
	DoneAt      time.Time       `json:"doneAt,omitempty"`
	Reason      string          `json:"reason,omitempty"`
	InSince     int64           `json:"inSinceGameMinute,omitempty"` // RemainInArea: since when they've been there
	// (2.2.36) branching: without these, objectives run in order as before
	OnSuccess  string            `json:"onSuccess,omitempty"`  // objective id to go to when this one is done
	OnFailure  string            `json:"onFailure,omitempty"`  // objective id to go to instead of failing the quest
	OnDecision map[string]string `json:"onDecision,omitempty"` // MakeDecision: chosen option -> objective id
	OutcomeID  string            `json:"outcomeId,omitempty"`  // a name for the outcome this objective stands for
	EndsQuest  bool              `json:"endsQuest,omitempty"`  // done: the quest is completed (a branch's last step)
}

// QuestReward: what the giver pays and what it does between you. Money goes through BuckMe, ViceNet's ledger
// (it is not your game wallet). Paid once, by its transaction id, also across restarts.
type QuestReward struct {
	Money    int       `json:"money,omitempty"`
	Affinity int       `json:"affinity,omitempty"`
	TxID     string    `json:"txId,omitempty"`
	Paid     bool      `json:"paid,omitempty"`
	PaidAt   time.Time `json:"paidAt,omitempty"`
	Owed     bool      `json:"owed,omitempty"` // due but not paid yet (the giver couldn't): kept, tried again
	Failed   string    `json:"failed,omitempty"`
	Tries    int       `json:"tries,omitempty"`
	NextTry  time.Time `json:"nextTry,omitempty"`
}

// QuestHistoryEntry: one change, for the history endpoint and the debugger.
type QuestHistoryEntry struct {
	At        time.Time `json:"at"`
	GameMin   int64     `json:"gameMinute,omitempty"`
	Event     string    `json:"event"`
	From      string    `json:"from,omitempty"`
	To        string    `json:"to,omitempty"`
	Objective string    `json:"objectiveId,omitempty"`
	Reason    string    `json:"reason,omitempty"`
}

// Quest: one quest (definition and its state, in one record).
type Quest struct {
	ID           string                    `json:"id"`
	Casual       bool                      `json:"casual,omitempty"` // (2.2.39) a companion's small thing, asked in person
	TemplateID   string                    `json:"templateId,omitempty"`
	Title        string                    `json:"title"`
	Category     string                    `json:"category,omitempty"`
	Summary      string                    `json:"summary,omitempty"` // what the giver says the job is
	GiverID      string                    `json:"giverId"`           // ViceNet ID
	GiverKey     string                    `json:"giverKey,omitempty"`
	GiverName    string                    `json:"giverName,omitempty"`
	Status       QuestStatus               `json:"status"`
	DecisionMode string                    `json:"decisionMode,omitempty"` // explicit | silent (when declined)
	Participants []QuestParticipant        `json:"participants,omitempty"`
	Locations    map[string]*QuestLocation `json:"locations,omitempty"`
	Objectives   []*QuestObjective         `json:"objectives"`
	Current      int                       `json:"currentObjective"`
	Rewards      QuestReward               `json:"rewards"`
	Source       string                    `json:"source,omitempty"`       // api | dashboard | intelengine | mod:<name>
	NewPeople    []string                  `json:"newPeople,omitempty"`    // (2.2.11) people made for this job (ViceNet IDs)
	Transactions []QuestTransaction        `json:"transactions,omitempty"` // (2.2.36) money and items that changed hands for it (quest_txn.go)
	FollowUpOf   string                    `json:"followUpOf,omitempty"`   // (2.2.36) the quest this one follows from (a refusal's consequence)

	OfferDurationGameMinutes      int `json:"offerDurationGameMinutes,omitempty"`
	CompletionDurationGameMinutes int `json:"completionDurationGameMinutes,omitempty"`

	MessageID        string    `json:"messageId,omitempty"`
	OfferText        string    `json:"offerText,omitempty"`
	CreatedAt        time.Time `json:"createdAt"`
	OfferedAt        time.Time `json:"offeredAt,omitempty"`
	DecidedAt        time.Time `json:"decidedAt,omitempty"`
	StartedAt        time.Time `json:"startedAt,omitempty"`
	EndedAt          time.Time `json:"endedAt,omitempty"`
	OfferExpiresGame int64     `json:"expiresAtGameMinute,omitempty"`
	DeadlineGame     int64     `json:"deadlineGameMinute,omitempty"`
	Tracked          bool      `json:"tracked,omitempty"`
	EndReason        string    `json:"endReason,omitempty"`

	// a silent no: the giver only notices you never answered, some game time later
	QuietCheckGame int64 `json:"-"`
	QuietDone      bool  `json:"-"`

	History []QuestHistoryEntry `json:"history,omitempty"`
}

// questSecret: the parts of a quest that never leave ViceNet.exe (saved, never served to the giver's prompts):
// that a "no answer" was really Deny (Silent).
type questSaved struct {
	Quest
	QuietCheckGame int64 `json:"quietCheckGameMinute,omitempty"`
	QuietDone      bool  `json:"quietDone,omitempty"`
}
