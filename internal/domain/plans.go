package domain

import (
	"fmt"
	"sort"
	"strconv"

	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/audit"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/fault"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/store"
)

// Limits that keep the calculation exact.
const (
	MaxBonus = 10_000_000
	MaxPay   = 1000
)

// change loads a plan, checks its status, runs do and stores the plan.
func (s *Service) change(actor string, id int64, action string, from []string, do func(tx *store.Tx, p *Plan) (detail string, err error)) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.plans.Get(tx, id)
		if err != nil {
			return err
		}
		legal := false
		for _, st := range from {
			legal = legal || p.Status == st
		}
		if !legal {
			return fault.Invalid("", "The plan has the status %q, so this is not possible.", p.StatusText())
		}
		detail, err := do(tx, &p)
		if err != nil {
			return err
		}
		if err := s.plans.Update(tx, &p); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, action, "plan", id, detail)
	})
}

var onlyDraft = []string{PlanDraft}

func checkPlan(in Plan) error {
	switch {
	case in.To < in.From:
		return fault.Invalid("to", "The end is before the start.")
	case in.From.DaysUntil(in.To) > 400:
		return fault.Invalid("to", "A plan can cover at most 400 days.")
	}
	return nil
}

// SavePlan adds (id 0) or changes a draft.
func (s *Service) SavePlan(actor string, id int64, in Plan) (int64, error) {
	if err := checkPlan(in); err != nil {
		return id, err
	}
	detail := fmt.Sprintf("%s, %s to %s, linear %t, cap %s", in.Name, in.From, in.To, in.Linear, in.Cap)
	if id == 0 {
		err := s.db.Update(func(tx *store.Tx) error {
			in.Status = PlanDraft
			if err := s.plans.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
			return s.audit.Add(tx, actor, "created", "plan", id, detail)
		})
		return id, err
	}
	return id, s.change(actor, id, "changed", onlyDraft, func(tx *store.Tx, p *Plan) (string, error) {
		for _, x := range s.sheets.List(tx, func(x Sheet) bool { return x.PlanID == id }) {
			// People who were in for the whole period stay in for the whole period.
			if x.From == p.From || x.From < in.From || x.From > in.To {
				x.From = in.From
			}
			if x.To == p.To || x.To > in.To || x.To < x.From {
				x.To = in.To
			}
			if err := s.sheets.Update(tx, &x); err != nil {
				return "", err
			}
		}
		p.Name, p.From, p.To, p.Linear, p.Cap, p.Note = in.Name, in.From, in.To, in.Linear, in.Cap, in.Note
		return detail, nil
	})
}

// AddMetric puts a measure into a draft.
func (s *Service) AddMetric(actor string, planID, measureID int64, weight, gate Pct) error {
	return s.change(actor, planID, "added measure", onlyDraft, func(tx *store.Tx, _ *Plan) (string, error) {
		m, err := s.measures.Get(tx, measureID)
		if err != nil {
			return "", err
		}
		sum := weight
		for _, x := range s.metrics.List(tx, func(x Metric) bool { return x.PlanID == planID }) {
			if x.MeasureID == measureID {
				return "", fault.Invalid("", "%s is already in the plan.", m.Label())
			}
			sum += x.Weight
		}
		if sum > full {
			return "", fault.Invalid("", "The weights would add up to %s.", sum)
		}
		return fmt.Sprintf("%s, weight %s, gate %s", m.Code, weight, gate),
			s.metrics.Insert(tx, &Metric{PlanID: planID, MeasureID: measureID, Weight: weight, Gate: gate})
	})
}

// RemoveMetric takes a measure and its targets out of a draft.
func (s *Service) RemoveMetric(actor string, id int64) (planID int64, err error) {
	planID, err = planOf(s, s.metrics, id, func(m Metric) int64 { return m.PlanID })
	if err != nil {
		return 0, err
	}
	return planID, s.change(actor, planID, "removed measure", onlyDraft, func(tx *store.Tx, _ *Plan) (string, error) {
		for _, t := range s.targets.List(tx, func(t Target) bool { return t.MetricID == id }) {
			if err := s.targets.Delete(tx, t.ID); err != nil {
				return "", err
			}
		}
		return "", s.metrics.Delete(tx, id)
	})
}

// planOf finds the plan of a record that belongs to one.
func planOf[T any, P store.Row[T]](s *Service, table *store.Table[T, P], id int64, of func(T) int64) (planID int64, err error) {
	err = s.db.View(func(tx *store.Tx) error {
		x, err := table.Get(tx, id)
		planID = of(x)
		return err
	})
	return planID, err
}

// AddStep says what is paid from an achievement on.
func (s *Service) AddStep(actor string, planID int64, from, pay Pct) error {
	return s.change(actor, planID, "added step", onlyDraft, func(tx *store.Tx, _ *Plan) (string, error) {
		for _, x := range s.steps.List(tx, func(x Step) bool { return x.PlanID == planID }) {
			switch {
			case x.From == from:
				return "", fault.Invalid("", "There is already a step at %s.", from)
			case (x.From < from && x.Pay > pay) || (x.From > from && x.Pay < pay):
				return "", fault.Invalid("", "The step at %s pays %s. A higher achievement cannot pay less.", x.From, x.Pay)
			}
		}
		return fmt.Sprintf("from %s: %s", from, pay), s.steps.Insert(tx, &Step{PlanID: planID, From: from, Pay: pay})
	})
}

// RemoveStep takes a step out of a draft.
func (s *Service) RemoveStep(actor string, id int64) (planID int64, err error) {
	planID, err = planOf(s, s.steps, id, func(x Step) int64 { return x.PlanID })
	if err != nil {
		return 0, err
	}
	return planID, s.change(actor, planID, "removed step", onlyDraft, func(tx *store.Tx, _ *Plan) (string, error) {
		return "", s.steps.Delete(tx, id)
	})
}

// SheetInput holds the bonus and the targets of one rep.
type SheetInput struct {
	Bonus   Money
	From    Day // empty for the whole period
	To      Day
	Targets map[int64]Num // by metric
}

var openPlans = []string{PlanDraft, PlanActive}

func (s *Service) checkSheet(p Plan, in *SheetInput) error {
	if in.From == "" {
		in.From = p.From
	}
	if in.To == "" {
		in.To = p.To
	}
	if in.From < p.From || in.To > p.To || in.To < in.From {
		return fault.Invalid("from", "The days must be inside the plan: %s to %s.", p.From, p.To)
	}
	return nil
}

func (s *Service) saveTargets(tx *store.Tx, p Plan, sheetID int64, in SheetInput) error {
	metrics := s.metrics.List(tx, func(m Metric) bool { return m.PlanID == p.ID })
	for _, m := range metrics {
		v := in.Targets[m.ID]
		if v <= 0 && p.Status == PlanActive {
			return fault.Invalid(fmt.Sprintf("target_%d", m.ID), "The plan is running, so every target must be more than 0.")
		}
		t, ok := s.targets.First(tx, func(t Target) bool { return t.SheetID == sheetID && t.MetricID == m.ID })
		t.SheetID, t.MetricID, t.Value = sheetID, m.ID, v
		var err error
		if ok {
			err = s.targets.Update(tx, &t)
		} else {
			err = s.targets.Insert(tx, &t)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) addSheet(tx *store.Tx, p Plan, repID int64, in SheetInput) (Sheet, error) {
	r, err := s.reps.Get(tx, repID)
	if err != nil {
		return Sheet{}, err
	}
	if !r.Active {
		return Sheet{}, fault.Invalid("rep_id", "%s is not active.", r.Label())
	}
	if _, dup := s.sheets.First(tx, func(x Sheet) bool { return x.PlanID == p.ID && x.RepID == repID }); dup {
		return Sheet{}, fault.Invalid("rep_id", "%s is already in the plan.", r.Label())
	}
	if err := s.checkSheet(p, &in); err != nil {
		return Sheet{}, err
	}
	x := Sheet{PlanID: p.ID, RepID: repID, Bonus: in.Bonus, From: in.From, To: in.To}
	if err := s.sheets.Insert(tx, &x); err != nil {
		return x, err
	}
	return x, s.saveTargets(tx, p, x.ID, in)
}

// AddRep puts a rep into a plan.
func (s *Service) AddRep(actor string, planID, repID int64, in SheetInput) error {
	return s.change(actor, planID, "added rep", openPlans, func(tx *store.Tx, p *Plan) (string, error) {
		x, err := s.addSheet(tx, *p, repID, in)
		if err != nil {
			return "", err
		}
		r, err := s.reps.Get(tx, repID)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s, bonus %s", r.Code, x.Bonus), nil
	})
}

// targetsText lists the targets of a sheet for the history.
func (s *Service) targetsText(tx *store.Tx, x Sheet) string {
	text := fmt.Sprintf("bonus %s, %s to %s", x.Bonus, x.From.ISO(), x.To.ISO())
	for _, t := range s.targets.List(tx, func(t Target) bool { return t.SheetID == x.ID }) {
		if m, err := s.metrics.Get(tx, t.MetricID); err == nil {
			if q, err := s.measures.Get(tx, m.MeasureID); err == nil {
				text += ", " + q.Code + " " + t.Value.String()
			}
		}
	}
	return text
}

// SaveSheet changes bonus, days and targets. The history shows old and new
// values, because reps ask for them.
func (s *Service) SaveSheet(actor string, id int64, in SheetInput) error {
	planID, err := planOf(s, s.sheets, id, func(x Sheet) int64 { return x.PlanID })
	if err != nil {
		return err
	}
	return s.change(actor, planID, "changed targets", openPlans, func(tx *store.Tx, p *Plan) (string, error) {
		x, err := s.sheets.Get(tx, id)
		if err != nil {
			return "", err
		}
		r, err := s.reps.Get(tx, x.RepID)
		if err != nil {
			return "", err
		}
		if err := s.checkSheet(*p, &in); err != nil {
			return "", err
		}
		before := s.targetsText(tx, x)
		x.Bonus, x.From, x.To = in.Bonus, in.From, in.To
		if err := s.sheets.Update(tx, &x); err != nil {
			return "", err
		}
		if err := s.saveTargets(tx, *p, id, in); err != nil {
			return "", err
		}
		detail := "from " + before + " to " + s.targetsText(tx, x)
		return r.Code + " " + detail, s.audit.Add(tx, actor, "changed targets", "sheet", id, detail)
	})
}

// RemoveSheet takes a rep out of a plan.
func (s *Service) RemoveSheet(actor string, id int64) (planID int64, err error) {
	planID, err = planOf(s, s.sheets, id, func(x Sheet) int64 { return x.PlanID })
	if err != nil {
		return 0, err
	}
	return planID, s.change(actor, planID, "removed rep", openPlans, func(tx *store.Tx, _ *Plan) (string, error) {
		x, err := s.sheets.Get(tx, id)
		if err != nil {
			return "", err
		}
		r, err := s.reps.Get(tx, x.RepID)
		if err != nil {
			return "", err
		}
		if s.adjustments.Count(tx, func(a Adjustment) bool { return a.SheetID == id })+s.questions.Count(tx, func(q Question) bool { return q.SheetID == id }) > 0 {
			return "", fault.Invalid("", "%s has adjustments or questions in this plan. Change the last day instead.", r.Label())
		}
		return r.Code, s.dropSheet(tx, id)
	})
}

func (s *Service) dropSheet(tx *store.Tx, id int64) error {
	for _, t := range s.targets.List(tx, func(t Target) bool { return t.SheetID == id }) {
		if err := s.targets.Delete(tx, t.ID); err != nil {
			return err
		}
	}
	return s.sheets.Delete(tx, id)
}

// ImportTargets reads bonus and targets of many reps from a CSV file. The
// first columns are rep and bonus, then one column for each measure code. Reps
// that are in the plan are changed, others are added.
func (s *Service) ImportTargets(actor string, planID int64, raw []byte) (added, changed int, err error) {
	rows, err := readCSV(raw)
	if err != nil {
		return 0, 0, err
	}
	err = s.change(actor, planID, "imported targets", openPlans, func(tx *store.Tx, p *Plan) (string, error) {
		col := map[string]int{}
		for i, h := range rows[0] {
			col[code(h)] = i
		}
		for _, need := range []string{"REP", "BONUS"} {
			if _, ok := col[need]; !ok {
				return "", fault.Invalid("text", "The column %s is missing.", need)
			}
		}
		metrics := s.metrics.List(tx, func(m Metric) bool { return m.PlanID == planID })
		where := map[int64]int{}
		for _, m := range metrics {
			q, err := s.measures.Get(tx, m.MeasureID)
			if err != nil {
				return "", err
			}
			i, ok := col[q.Code]
			if !ok {
				return "", fault.Invalid("text", "The column %s is missing.", q.Code)
			}
			where[m.ID] = i
		}
		if len(col) != len(metrics)+2 {
			return "", fault.Invalid("text", "There is a column that is not in the plan, or one that stands twice.")
		}
		for n, row := range rows[1:] {
			number := func(i int, most float64) (float64, error) {
				v, err := strconv.ParseFloat(row[i], 64)
				if err != nil || v < 0 || v > most || v != v {
					return 0, fault.Invalid("text", "Line %d: %q is not a number that can be right.", n+1, row[i])
				}
				return v, nil
			}
			r, ok := s.reps.First(tx, func(r Rep) bool { return r.Code == code(row[col["REP"]]) })
			if !ok {
				return "", fault.Invalid("text", "Line %d: there is no rep %s.", n+1, code(row[col["REP"]]))
			}
			bonus, err := number(col["BONUS"], MaxBonus)
			if err != nil {
				return "", err
			}
			in := SheetInput{Bonus: MoneyOf(bonus), Targets: map[int64]Num{}}
			for id, i := range where {
				v, err := number(i, MaxValue)
				if err != nil {
					return "", err
				}
				in.Targets[id] = NumOf(v)
			}
			x, exists := s.sheets.First(tx, func(x Sheet) bool { return x.PlanID == planID && x.RepID == r.ID })
			if !exists {
				if _, err := s.addSheet(tx, *p, r.ID, in); err != nil {
					return "", err
				}
				added++
				continue
			}
			before := s.targetsText(tx, x)
			x.Bonus = in.Bonus
			if err := s.sheets.Update(tx, &x); err != nil {
				return "", err
			}
			if err := s.saveTargets(tx, *p, x.ID, in); err != nil {
				return "", err
			}
			if after := s.targetsText(tx, x); after != before {
				changed++
				if err := s.audit.Add(tx, actor, "changed targets", "sheet", x.ID, "from "+before+" to "+after); err != nil {
					return "", err
				}
			}
		}
		return fmt.Sprintf("%d new, %d changed", added, changed), nil
	})
	return added, changed, err
}

// Activate starts a plan: from now on the reps see it, and its rules are fixed.
func (s *Service) Activate(actor string, id int64) error {
	return s.change(actor, id, "started", onlyDraft, func(tx *store.Tx, p *Plan) (string, error) {
		metrics := s.metrics.List(tx, func(m Metric) bool { return m.PlanID == id })
		var sum Pct
		for _, m := range metrics {
			sum += m.Weight
		}
		sheets := s.sheets.List(tx, func(x Sheet) bool { return x.PlanID == id })
		switch {
		case sum != full:
			return "", fault.Invalid("", "The weights add up to %s, not 100%%.", sum)
		case s.steps.Count(tx, func(x Step) bool { return x.PlanID == id }) == 0:
			return "", fault.Invalid("", "The plan has no steps, so it would pay nothing.")
		case len(sheets) == 0:
			return "", fault.Invalid("", "There are no reps in the plan.")
		case s.calendar(tx).days(p.From, p.To) == 0:
			return "", fault.Invalid("", "There is no working day in the plan.")
		}
		for _, x := range sheets {
			for _, m := range metrics {
				if t, ok := s.targets.First(tx, func(t Target) bool { return t.SheetID == x.ID && t.MetricID == m.ID }); !ok || t.Value <= 0 {
					r, _ := s.reps.Get(tx, x.RepID)
					return "", fault.Invalid("", "%s has a target that is missing.", r.Label())
				}
			}
		}
		p.Status = PlanActive
		return fmt.Sprintf("reps: %d", len(sheets)), nil
	})
}

// DeletePlan removes a draft.
func (s *Service) DeletePlan(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		p, err := s.plans.Get(tx, id)
		if err != nil {
			return err
		}
		if p.Status != PlanDraft {
			return fault.Invalid("", "Only a draft can be deleted.")
		}
		for _, x := range s.sheets.List(tx, func(x Sheet) bool { return x.PlanID == id }) {
			if err := s.dropSheet(tx, x.ID); err != nil {
				return err
			}
		}
		for _, m := range s.metrics.List(tx, func(m Metric) bool { return m.PlanID == id }) {
			if err := s.metrics.Delete(tx, m.ID); err != nil {
				return err
			}
		}
		for _, x := range s.steps.List(tx, func(x Step) bool { return x.PlanID == id }) {
			if err := s.steps.Delete(tx, x.ID); err != nil {
				return err
			}
		}
		if err := s.plans.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "deleted", "plan", id, p.Name)
	})
}

// CopyPlan makes a draft for another period with the same rules, reps and
// targets. Targets of measures that are added up are multiplied by growth.
func (s *Service) CopyPlan(actor string, id int64, name string, from, to Day, growth Pct) (int64, error) {
	var newID int64
	err := s.db.Update(func(tx *store.Tx) error {
		p, err := s.plans.Get(tx, id)
		if err != nil {
			return err
		}
		c := Plan{Name: name, From: from, To: to, Linear: p.Linear, Cap: p.Cap, Note: p.Note, Status: PlanDraft}
		if err := checkPlan(c); err != nil {
			return err
		}
		if err := s.plans.Insert(tx, &c); err != nil {
			return err
		}
		newID = c.ID
		metric, grows := map[int64]int64{}, map[int64]bool{}
		for _, m := range s.metrics.List(tx, func(m Metric) bool { return m.PlanID == id }) {
			old := m.ID
			m.PlanID = c.ID
			if err := s.metrics.Insert(tx, &m); err != nil {
				return err
			}
			metric[old] = m.ID
			// A level, such as the share of shops reached, does not grow.
			if q, err := s.measures.Get(tx, m.MeasureID); err != nil {
				return err
			} else if q.Kind == KindSum {
				grows[old] = true
			}
		}
		for _, x := range s.steps.List(tx, func(x Step) bool { return x.PlanID == id }) {
			x.PlanID = c.ID
			if err := s.steps.Insert(tx, &x); err != nil {
				return err
			}
		}
		n := 0
		for _, x := range s.sheets.List(tx, func(x Sheet) bool { return x.PlanID == id }) {
			if r, err := s.reps.Get(tx, x.RepID); err != nil || !r.Active {
				continue
			}
			in := SheetInput{Bonus: x.Bonus, Targets: map[int64]Num{}}
			for _, t := range s.targets.List(tx, func(t Target) bool { return t.SheetID == x.ID }) {
				v := t.Value
				if grows[t.MetricID] {
					v = Num(divide(int64(v)*int64(growth), int64(full)))
				}
				in.Targets[metric[t.MetricID]] = v
			}
			if _, err := s.addSheet(tx, c, x.RepID, in); err != nil {
				return err
			}
			n++
		}
		return s.audit.Add(tx, actor, "copied", "plan", newID, fmt.Sprintf("from %s, targets at %s, reps: %d", p.Name, growth, n))
	})
	return newID, err
}

// PlanRow is a plan with its totals.
type PlanRow struct {
	Plan
	Reps     int
	AtTarget Money // bonus if everybody is on target
	Now      Money // including approved adjustments
	Expected Money
}

// Plans lists plans, the latest first.
func (s *Service) Plans() ([]PlanRow, error) {
	var out []PlanRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, p := range s.plans.List(tx, nil) {
			rows, err := s.compute(tx, p, 0, nil)
			if err != nil {
				return err
			}
			out = append(out, total(p, rows))
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].From > out[b].From })
	return out, err
}

func total(p Plan, rows []SheetRow) PlanRow {
	r := PlanRow{Plan: p, Reps: len(rows)}
	for _, x := range rows {
		r.AtTarget += x.Calc.Bonus
		r.Now += x.Payout()
		r.Expected += x.Calc.Expected.Total + x.Adjusted
	}
	return r
}

// MetricRow is a metric with its measure.
type MetricRow struct {
	Metric
	Measure Measure
}

// PlanView is everything on the page of a plan.
type PlanView struct {
	PlanRow
	Metrics   []MetricRow
	Weights   Pct
	Steps     []Step
	Sheets    []SheetRow
	Questions int // without an answer
	Pending   int // adjustments to approve
	Changed   int // sheets whose results changed after the plan was closed
	History   []audit.Entry
}

func (s *Service) metricRows(tx *store.Tx, planID int64) ([]MetricRow, error) {
	var out []MetricRow
	for _, m := range s.metrics.List(tx, func(m Metric) bool { return m.PlanID == planID }) {
		q, err := s.measures.Get(tx, m.MeasureID)
		if err != nil {
			return nil, err
		}
		out = append(out, MetricRow{m, q})
	}
	return out, nil
}

func (s *Service) sortedSteps(tx *store.Tx, planID int64) []Step {
	out := s.steps.List(tx, func(x Step) bool { return x.PlanID == planID })
	sort.Slice(out, func(a, b int) bool { return out[a].From < out[b].From })
	return out
}

// PlanByID returns a plan with a fresh calculation for every rep.
func (s *Service) PlanByID(id int64) (PlanView, error) {
	var v PlanView
	err := s.db.View(func(tx *store.Tx) error {
		p, err := s.plans.Get(tx, id)
		if err != nil {
			return err
		}
		if v.Metrics, err = s.metricRows(tx, id); err != nil {
			return err
		}
		for _, m := range v.Metrics {
			v.Weights += m.Weight
		}
		v.Steps = s.sortedSteps(tx, id)
		if v.Sheets, err = s.compute(tx, p, 0, nil); err != nil {
			return err
		}
		v.PlanRow = total(p, v.Sheets)
		for _, x := range v.Sheets {
			v.Questions += x.Open
			v.Pending += x.Pending
			if x.Changed() {
				v.Changed++
			}
		}
		sort.SliceStable(v.Sheets, func(a, b int) bool { return v.Sheets[a].Calc.Expected.Percent > v.Sheets[b].Calc.Expected.Percent })
		v.History = s.audit.For(tx, "plan", id)
		return nil
	})
	return v, err
}
