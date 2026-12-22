package domain

import (
	"fmt"
	"sort"

	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/audit"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/fault"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/store"
)

// SheetRow is a sheet with its calculation.
type SheetRow struct {
	Sheet
	Rep      Rep
	Calc     Calc // the fixed one after the plan was closed
	Fresh    Calc // from the results as they are now
	Fixed    bool
	Adjusted Money // approved adjustments
	Pending  int
	Open     int // questions without an answer
}

// Payout is what will be paid: the bonus and the approved adjustments.
func (r SheetRow) Payout() Money { return r.Calc.Now.Total + r.Adjusted }

// Changed reports whether results that came later would give another bonus.
func (r SheetRow) Changed() bool { return r.Fixed && r.Fresh.Now.Total != r.Calc.Now.Total }

// compute works out the sheets of a plan, or only one of them. suppose holds
// results by metric that a rep wants to try out.
func (s *Service) compute(tx *store.Tx, p Plan, only int64, suppose map[int64]Num) ([]SheetRow, error) {
	metrics, err := s.metricRows(tx, p.ID)
	if err != nil {
		return nil, err
	}
	steps, cal := s.sortedSteps(tx, p.ID), s.calendar(tx)

	// Collect the results of the plan once, by rep and measure.
	type who struct{ rep, measure int64 }
	used := map[int64]string{}
	for _, m := range metrics {
		used[m.MeasureID] = m.Measure.Kind
	}
	results, asOf := map[who][]Result{}, Day("")
	for _, r := range s.results.List(tx, func(r Result) bool { return used[r.MeasureID] != "" && r.Date >= p.From && r.Date <= p.To }) {
		k := who{r.RepID, r.MeasureID}
		results[k] = append(results[k], r)
		// Days count as done up to the last day for which results arrived, so a
		// late file does not make everybody look slow.
		if used[r.MeasureID] == KindSum && r.Date > asOf {
			asOf = r.Date
		}
	}
	if p.Over() {
		asOf = p.To
	}
	targets := map[int64]map[int64]Num{}
	for _, t := range s.targets.List(tx, nil) {
		if targets[t.SheetID] == nil {
			targets[t.SheetID] = map[int64]Num{}
		}
		targets[t.SheetID][t.MetricID] = t.Value
	}

	var out []SheetRow
	planDays := cal.days(p.From, p.To)
	for _, x := range s.sheets.List(tx, func(x Sheet) bool { return x.PlanID == p.ID && (only == 0 || x.ID == only) }) {
		in := calcInput{Steps: steps, Linear: p.Linear, Cap: p.Cap, Bonus: x.Bonus, PlanDays: planDays, Days: cal.days(x.From, x.To), Over: p.Over()}
		if asOf != "" {
			in.Done = cal.days(x.From, min(asOf, x.To))
		}
		for _, m := range metrics {
			mi := metricInput{ID: m.ID, Name: m.Measure.Name, Unit: m.Measure.Unit, Kind: m.Measure.Kind, Weight: m.Weight, Gate: m.Gate, Target: targets[x.ID][m.ID]}
			var last Day
			for _, r := range results[who{x.RepID, m.MeasureID}] {
				if r.Date < x.From || r.Date > x.To {
					continue
				}
				if m.Measure.Kind == KindSum {
					mi.Actual += r.Value
				} else if r.Date >= last {
					last, mi.Actual = r.Date, r.Value
				}
			}
			if v, ok := suppose[m.ID]; ok {
				mi.Suppose = &v
			}
			in.Metrics = append(in.Metrics, mi)
		}
		row := SheetRow{Sheet: x, Fresh: calculate(in)}
		row.Fresh.AsOf = asOf
		row.Calc = row.Fresh
		if p.Frozen() {
			if st, ok := s.statements.First(tx, func(st Statement) bool { return st.SheetID == x.ID }); ok {
				row.Calc, row.Fixed = st.Calc, true
			}
		}
		if row.Rep, err = s.reps.Get(tx, x.RepID); err != nil {
			return nil, err
		}
		for _, a := range s.adjustments.List(tx, func(a Adjustment) bool { return a.SheetID == x.ID }) {
			switch a.Status {
			case "approved":
				row.Adjusted += a.Amount
			case "open":
				row.Pending++
			}
		}
		row.Open = s.questions.Count(tx, func(q Question) bool { return q.SheetID == x.ID && q.Answer == "" })
		out = append(out, row)
	}
	return out, nil
}

// SheetView is everything on the page of a sheet.
type SheetView struct {
	SheetRow
	Plan        Plan
	Steps       []Step
	Targets     map[int64]Num // for the whole period
	Adjustments []Adjustment
	Questions   []Question
	History     []audit.Entry
}

// SheetByID returns a sheet. suppose is optional.
func (s *Service) SheetByID(id int64, suppose map[int64]Num) (SheetView, error) {
	var v SheetView
	err := s.db.View(func(tx *store.Tx) error {
		x, err := s.sheets.Get(tx, id)
		if err != nil {
			return err
		}
		if v.Plan, err = s.plans.Get(tx, x.PlanID); err != nil {
			return err
		}
		rows, err := s.compute(tx, v.Plan, id, suppose)
		if err != nil {
			return err
		}
		v.SheetRow = rows[0]
		v.Steps = s.sortedSteps(tx, x.PlanID)
		v.Targets = map[int64]Num{}
		for _, t := range s.targets.List(tx, func(t Target) bool { return t.SheetID == id }) {
			v.Targets[t.MetricID] = t.Value
		}
		v.Adjustments = s.adjustments.List(tx, func(a Adjustment) bool { return a.SheetID == id })
		v.Questions = s.questions.List(tx, func(q Question) bool { return q.SheetID == id })
		v.History = s.audit.For(tx, "sheet", id)
		return nil
	})
	return v, err
}

// RepSheet is one plan of a rep.
type RepSheet struct {
	Plan Plan
	SheetRow
}

// SheetsOf lists the plans of a rep, the latest first. Drafts are left out.
func (s *Service) SheetsOf(repID int64) ([]RepSheet, error) {
	var out []RepSheet
	err := s.db.View(func(tx *store.Tx) error {
		for _, x := range s.sheets.List(tx, func(x Sheet) bool { return x.RepID == repID }) {
			p, err := s.plans.Get(tx, x.PlanID)
			if err != nil {
				return err
			}
			if p.Status == PlanDraft {
				continue
			}
			rows, err := s.compute(tx, p, x.ID, nil)
			if err != nil {
				return err
			}
			out = append(out, RepSheet{p, rows[0]})
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Plan.From > out[b].Plan.From })
	return out, err
}

// ClosePlan fixes the numbers after the last day.
func (s *Service) ClosePlan(actor string, id int64) error {
	return s.change(actor, id, "closed", []string{PlanActive}, func(tx *store.Tx, p *Plan) (string, error) {
		if !p.Over() {
			return "", fault.Invalid("", "The plan runs until %s. Close it after that day.", p.To)
		}
		rows, err := s.compute(tx, *p, 0, nil)
		if err != nil {
			return "", err
		}
		for _, r := range rows {
			if err := s.statements.Insert(tx, &Statement{SheetID: r.ID, Calc: r.Fresh}); err != nil {
				return "", err
			}
		}
		p.Status, p.ClosedBy = PlanClosed, actor
		return "bonus " + total(*p, rows).Now.String(), nil
	})
}

// Reopen throws the fixed numbers away, for example because results were
// missing.
func (s *Service) Reopen(actor string, id int64, reason string) error {
	return s.change(actor, id, "reopened", []string{PlanClosed}, func(tx *store.Tx, p *Plan) (string, error) {
		own := map[int64]bool{}
		for _, x := range s.sheets.List(tx, func(x Sheet) bool { return x.PlanID == id }) {
			own[x.ID] = true
		}
		for _, st := range s.statements.List(tx, func(st Statement) bool { return own[st.SheetID] }) {
			if err := s.statements.Delete(tx, st.ID); err != nil {
				return "", err
			}
		}
		p.Status, p.ClosedBy, p.Reopened = PlanActive, "", reason
		return "", nil
	})
}

// ApprovePlan releases a closed plan for payment.
func (s *Service) ApprovePlan(actor string, id int64) error {
	return s.change(actor, id, "approved", []string{PlanClosed}, func(tx *store.Tx, p *Plan) (string, error) {
		if p.ClosedBy == actor {
			return "", fault.Invalid("", "You closed this plan. Someone else has to approve it.")
		}
		rows, err := s.compute(tx, *p, 0, nil)
		if err != nil {
			return "", err
		}
		for _, r := range rows {
			switch {
			case r.Open > 0:
				return "", fault.Invalid("", "%s has a question without an answer.", r.Rep.Label())
			case r.Pending > 0:
				return "", fault.Invalid("", "%s has an adjustment that is not decided.", r.Rep.Label())
			case r.Payout() < 0:
				return "", fault.Invalid("", "%s would have to pay back %s. Lower the adjustment.", r.Rep.Label(), -r.Payout())
			}
		}
		p.Status, p.ApprovedBy = PlanApproved, actor
		return total(*p, rows).Now.String(), nil
	})
}

// MarkPaid notes that payroll has paid the plan.
func (s *Service) MarkPaid(actor string, id int64, on Day) error {
	return s.change(actor, id, "marked as paid", []string{PlanApproved}, func(_ *store.Tx, p *Plan) (string, error) {
		if on > Today() || on <= p.To {
			return "", fault.Invalid("", "The date must be after the plan and not in the future.")
		}
		p.Status, p.PaidOn = PlanPaid, on
		return on.ISO(), nil
	})
}

// Adjust proposes an amount that is added to a bonus or taken from it.
func (s *Service) Adjust(actor string, sheetID int64, amount Money, reason string) error {
	return s.db.Update(func(tx *store.Tx) error {
		if err := s.adjustable(tx, sheetID); err != nil {
			return err
		}
		if amount == 0 {
			return fault.Invalid("", "The amount is 0.")
		}
		if err := s.adjustments.Insert(tx, &Adjustment{SheetID: sheetID, Amount: amount, Reason: reason, By: actor, Status: "open"}); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "proposed adjustment", "sheet", sheetID, amount.String())
	})
}

func (s *Service) adjustable(tx *store.Tx, sheetID int64) error {
	x, err := s.sheets.Get(tx, sheetID)
	if err != nil {
		return err
	}
	p, err := s.plans.Get(tx, x.PlanID)
	if err != nil {
		return err
	}
	if p.Status != PlanActive && p.Status != PlanClosed {
		return fault.Invalid("", "The plan has the status %q, so its adjustments are fixed.", p.StatusText())
	}
	return nil
}

// DecideAdjustment approves or rejects an adjustment of somebody else.
func (s *Service) DecideAdjustment(actor string, id int64, approve bool) (sheetID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		a, err := s.adjustments.Get(tx, id)
		if err != nil {
			return err
		}
		sheetID = a.SheetID
		if err := s.adjustable(tx, a.SheetID); err != nil {
			return err
		}
		if a.Status != "open" {
			return fault.Invalid("", "This adjustment is decided already.")
		}
		if approve && a.By == actor {
			return fault.Invalid("", "You proposed this adjustment. Someone else has to approve it.")
		}
		a.Status, a.DecidedBy = "rejected", actor
		if approve {
			a.Status = "approved"
		}
		if err := s.adjustments.Update(tx, &a); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, a.Status+" adjustment", "sheet", a.SheetID, a.Amount.String())
	})
	return sheetID, err
}

// Ask keeps a question about a sheet.
func (s *Service) Ask(actor string, sheetID int64, text string) error {
	return s.db.Update(func(tx *store.Tx) error {
		if err := s.adjustable(tx, sheetID); err != nil {
			return err
		}
		if s.questions.Count(tx, func(q Question) bool { return q.SheetID == sheetID && q.Answer == "" }) >= 5 {
			return fault.Invalid("", "Five questions are open already. Please wait for the answers.")
		}
		if err := s.questions.Insert(tx, &Question{SheetID: sheetID, Text: text, By: actor}); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "asked", "sheet", sheetID, "")
	})
}

// Answer closes a question.
func (s *Service) Answer(actor string, id int64, text string) (sheetID int64, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		q, err := s.questions.Get(tx, id)
		if err != nil {
			return err
		}
		sheetID = q.SheetID
		if q.Answer != "" {
			return fault.Invalid("", "This question has an answer already.")
		}
		q.Answer, q.AnsweredBy = text, actor
		if err := s.questions.Update(tx, &q); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "answered", "sheet", q.SheetID, "")
	})
	return sheetID, err
}

// OpenItem is something that waits for a person.
type OpenItem struct {
	SheetID    int64
	Rep        Rep
	Plan       Plan
	Question   Question
	Adjustment Adjustment
}

// Dashboard shows the running plans and what waits.
type Dashboard struct {
	Plans       []PlanView
	Questions   []OpenItem
	Adjustments []OpenItem
	ToClose     []Plan // the last day has passed
	ToApprove   []Plan
	ToPay       []Plan
}

// Dashboard collects the open work.
func (s *Service) Dashboard() (Dashboard, error) {
	var d Dashboard
	plans, err := s.Plans()
	if err != nil {
		return d, err
	}
	for _, p := range plans {
		switch {
		case p.Status == PlanActive && p.Over():
			d.ToClose = append(d.ToClose, p.Plan)
		case p.Status == PlanClosed:
			d.ToApprove = append(d.ToApprove, p.Plan)
		case p.Status == PlanApproved:
			d.ToPay = append(d.ToPay, p.Plan)
		}
		if p.Status == PlanActive {
			v, err := s.PlanByID(p.ID)
			if err != nil {
				return d, err
			}
			d.Plans = append(d.Plans, v)
		}
	}
	err = s.db.View(func(tx *store.Tx) error {
		item := func(sheetID int64) OpenItem {
			o := OpenItem{SheetID: sheetID}
			if x, err := s.sheets.Get(tx, sheetID); err == nil {
				o.Rep, _ = s.reps.Get(tx, x.RepID)
				o.Plan, _ = s.plans.Get(tx, x.PlanID)
			}
			return o
		}
		for _, q := range s.questions.List(tx, func(q Question) bool { return q.Answer == "" }) {
			o := item(q.SheetID)
			o.Question = q
			d.Questions = append(d.Questions, o)
		}
		for _, a := range s.adjustments.List(tx, func(a Adjustment) bool { return a.Status == "open" }) {
			o := item(a.SheetID)
			o.Adjustment = a
			d.Adjustments = append(d.Adjustments, o)
		}
		return nil
	})
	return d, err
}

// TeamRow adds up one team in one plan.
type TeamRow struct {
	Plan     Plan
	Team     string
	Reps     int
	Hit      int // reps with at least the bonus at target
	AtTarget Money
	Bonus    Money
	Adjusted Money
	Payout   Money
}

// Share is the payout in percent of the bonus at target.
func (t TeamRow) Share() float64 {
	if t.AtTarget <= 0 {
		return 0
	}
	return t.Payout.Float() / t.AtTarget.Float() * 100
}

// Report adds up plans by team. Plans count when their last day is in the
// period; running plans show the bonus as it is now.
func (s *Service) Report(from, to Day) (rows []TeamRow, all TeamRow, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		for _, p := range s.plans.List(tx, func(p Plan) bool { return p.Status != PlanDraft && p.To >= from && p.To <= to }) {
			sheets, err := s.compute(tx, p, 0, nil)
			if err != nil {
				return err
			}
			teams := map[string]*TeamRow{}
			for _, x := range sheets {
				t := teams[x.Rep.Team]
				if t == nil {
					t = &TeamRow{Plan: p, Team: x.Rep.Team}
					teams[x.Rep.Team] = t
				}
				for _, t := range []*TeamRow{t, &all} {
					t.Reps++
					t.AtTarget += x.Calc.Bonus
					t.Bonus += x.Calc.Now.Total
					t.Adjusted += x.Adjusted
					t.Payout += x.Payout()
					if x.Calc.Now.Percent >= full {
						t.Hit++
					}
				}
			}
			for _, t := range teams {
				rows = append(rows, *t)
			}
		}
		return nil
	})
	sort.Slice(rows, func(a, b int) bool {
		if rows[a].Plan.ID != rows[b].Plan.ID {
			return rows[a].Plan.ID > rows[b].Plan.ID
		}
		return rows[a].Team < rows[b].Team
	})
	return rows, all, err
}

// Payroll returns the sheets of an approved or paid plan by rep code.
func (s *Service) Payroll(id int64) (Plan, []SheetRow, error) {
	v, err := s.PlanByID(id)
	if err != nil {
		return Plan{}, nil, err
	}
	if v.Status != PlanApproved && v.Status != PlanPaid {
		return v.Plan, nil, fault.Invalid("", "The plan has the status %q. Payroll gets the amounts after the approval.", v.StatusText())
	}
	sort.Slice(v.Sheets, func(a, b int) bool { return v.Sheets[a].Rep.Code < v.Sheets[b].Rep.Code })
	return v.Plan, v.Sheets, nil
}

// Describe names a plan for messages.
func (p Plan) Describe() string { return fmt.Sprintf("%s (%s to %s)", p.Name, p.From, p.To) }
