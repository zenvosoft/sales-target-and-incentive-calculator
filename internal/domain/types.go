// Package domain holds sales targets, results and the rules that turn them
// into a bonus.
package domain

import (
	"strings"
	"time"

	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/audit"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/store"
)

// Settings hold the working week. There is one record.
type Settings struct {
	store.Meta
	Weekdays string `json:"weekdays"` // digits, 0 is Sunday
}

// Works reports whether people work on this day of the week.
func (s Settings) Works(d time.Weekday) bool {
	return strings.Contains(s.Weekdays, string(rune('0'+int(d))))
}

// Holiday is a day off for everybody.
type Holiday struct {
	store.Meta
	Date Day    `json:"date"`
	Name string `json:"name"`
}

// Rep is a person with targets.
type Rep struct {
	store.Meta
	Code     string `json:"code"`
	Name     string `json:"name"`
	Team     string `json:"team"`
	Username string `json:"username"` // of the login that may see the bonus
	Active   bool   `json:"active"`
	Erased   bool   `json:"erased"`
}

// Label is the code and name.
func (r Rep) Label() string { return r.Code + " " + r.Name }

// Kinds of measures.
const (
	KindSum   = "sum"   // results are added up, for example sales
	KindLevel = "level" // the latest result counts, for example the share of shops reached
)

// Measure is something that has results, for example sales or new shops.
type Measure struct {
	store.Meta
	Code   string `json:"code"`
	Name   string `json:"name"`
	Unit   string `json:"unit"`
	Kind   string `json:"kind"`
	Active bool   `json:"active"`
}

// Label is the code and name.
func (m Measure) Label() string { return m.Code + " " + m.Name }

// KindText is shown to people.
func (m Measure) KindText() string {
	if m.Kind == KindLevel {
		return "latest value counts"
	}
	return "added up"
}

// Result is what a rep reached on a day. Rep, measure, day and ref together
// are unique, so the same file can be sent again.
type Result struct {
	store.Meta
	RepID     int64  `json:"rep_id"`
	MeasureID int64  `json:"measure_id"`
	Date      Day    `json:"date"`
	Ref       string `json:"ref"`
	Value     Num    `json:"value"`
}

// States of a plan.
const (
	PlanDraft    = "draft"
	PlanActive   = "active"
	PlanClosed   = "closed" // the numbers are fixed and wait for approval
	PlanApproved = "approved"
	PlanPaid     = "paid"
)

// Plan is a bonus plan for a period.
type Plan struct {
	store.Meta
	Name       string `json:"name"`
	From       Day    `json:"from"`
	To         Day    `json:"to"`
	Linear     bool   `json:"linear"` // pay in between the steps too
	Cap        Pct    `json:"cap"`    // most that is paid in percent of the bonus at target, 0 for none
	Note       string `json:"note"`
	Status     string `json:"status"`
	ClosedBy   string `json:"closed_by"`
	Reopened   string `json:"reopened"` // why it was opened again
	ApprovedBy string `json:"approved_by"`
	PaidOn     Day    `json:"paid_on"`
}

// StatusText is shown to people.
func (p Plan) StatusText() string {
	return map[string]string{PlanDraft: "Draft", PlanActive: "Running", PlanClosed: "To approve", PlanApproved: "To pay", PlanPaid: "Paid"}[p.Status]
}

// StatusKind is the colour of the badge.
func (p Plan) StatusKind() string {
	return map[string]string{PlanDraft: "muted", PlanActive: "info", PlanClosed: "warn", PlanApproved: "warn", PlanPaid: "good"}[p.Status]
}

// Over reports whether the last day has passed.
func (p Plan) Over() bool { return Today() > p.To }

// Frozen reports whether the results of the plan are fixed.
func (p Plan) Frozen() bool {
	return p.Status == PlanClosed || p.Status == PlanApproved || p.Status == PlanPaid
}

// Metric is a measure in a plan, with its part of the bonus.
type Metric struct {
	store.Meta
	PlanID    int64 `json:"plan_id"`
	MeasureID int64 `json:"measure_id"`
	Weight    Pct   `json:"weight"`
	Gate      Pct   `json:"gate"` // below this achievement nothing at all is paid, 0 for none
}

// Step says what is paid from an achievement on.
type Step struct {
	store.Meta
	PlanID int64 `json:"plan_id"`
	From   Pct   `json:"from"`
	Pay    Pct   `json:"pay"`
}

// Sheet is the part of one rep in a plan.
type Sheet struct {
	store.Meta
	PlanID int64 `json:"plan_id"`
	RepID  int64 `json:"rep_id"`
	Bonus  Money `json:"bonus"` // at 100% for the whole period
	From   Day   `json:"from"`  // first and last day in the plan
	To     Day   `json:"to"`
}

// Target is what a rep has to reach on one metric in the whole period.
type Target struct {
	store.Meta
	SheetID  int64 `json:"sheet_id"`
	MetricID int64 `json:"metric_id"`
	Value    Num   `json:"value"`
}

// Statement keeps the numbers of a sheet from the day the plan was closed.
type Statement struct {
	store.Meta
	SheetID int64 `json:"sheet_id"`
	Calc    Calc  `json:"calc"`
}

// Adjustment is an amount that a person adds or takes away.
type Adjustment struct {
	store.Meta
	SheetID   int64  `json:"sheet_id"`
	Amount    Money  `json:"amount"`
	Reason    string `json:"reason"`
	By        string `json:"by"`
	Status    string `json:"status"` // open, approved or rejected
	DecidedBy string `json:"decided_by"`
}

// StatusText is shown to people.
func (a Adjustment) StatusText() string {
	return map[string]string{"open": "To approve", "approved": "Approved", "rejected": "Rejected"}[a.Status]
}

// StatusKind is the colour of the badge.
func (a Adjustment) StatusKind() string {
	return map[string]string{"open": "warn", "approved": "good", "rejected": "bad"}[a.Status]
}

// Question is what a rep asks about the numbers.
type Question struct {
	store.Meta
	SheetID    int64  `json:"sheet_id"`
	Text       string `json:"text"`
	By         string `json:"by"`
	Answer     string `json:"answer"`
	AnsweredBy string `json:"answered_by"`
}

// Service is the only way to read and change the records.
type Service struct {
	db          *store.DB
	audit       *audit.Log
	settings    *store.Table[Settings, *Settings]
	holidays    *store.Table[Holiday, *Holiday]
	reps        *store.Table[Rep, *Rep]
	measures    *store.Table[Measure, *Measure]
	results     *store.Table[Result, *Result]
	plans       *store.Table[Plan, *Plan]
	metrics     *store.Table[Metric, *Metric]
	steps       *store.Table[Step, *Step]
	sheets      *store.Table[Sheet, *Sheet]
	targets     *store.Table[Target, *Target]
	statements  *store.Table[Statement, *Statement]
	adjustments *store.Table[Adjustment, *Adjustment]
	questions   *store.Table[Question, *Question]
}

// New registers the tables.
func New(db *store.DB, log *audit.Log) *Service {
	return &Service{
		db: db, audit: log,
		settings:    store.NewTable[Settings](db, "settings"),
		holidays:    store.NewTable[Holiday](db, "holidays"),
		reps:        store.NewTable[Rep](db, "reps"),
		measures:    store.NewTable[Measure](db, "measures"),
		results:     store.NewTable[Result](db, "results"),
		plans:       store.NewTable[Plan](db, "plans"),
		metrics:     store.NewTable[Metric](db, "metrics"),
		steps:       store.NewTable[Step](db, "steps"),
		sheets:      store.NewTable[Sheet](db, "sheets"),
		targets:     store.NewTable[Target](db, "targets"),
		statements:  store.NewTable[Statement](db, "statements"),
		adjustments: store.NewTable[Adjustment](db, "adjustments"),
		questions:   store.NewTable[Question](db, "questions"),
	}
}

func code(s string) string { return strings.ToUpper(strings.TrimSpace(s)) }
