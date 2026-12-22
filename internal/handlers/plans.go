package handlers

import (
	"fmt"

	"zenvosoft.com/sales-target-and-incentive-calculator/internal/domain"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/web"
)

func readPct(f *web.Form, name, label string, most float64, required bool) domain.Pct {
	return domain.PctOf(f.Float(name, label, 0, most, required))
}

func (s *server) planList(c *web.Ctx) error {
	rows, err := s.svc.Plans()
	if err != nil {
		return err
	}
	d := listPage[domain.PlanRow]{}
	d.Rows, d.Pager = web.Paginate(c, rows, 25)
	return c.Render("plans", "Plans", d)
}

type planPage struct {
	domain.PlanView
	Free   []web.Option // measures that are not in the plan
	Today  domain.Day
	NextIn domain.Day // proposal for a copy
	NextTo domain.Day
}

func (s *server) planView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.PlanByID(id)
	if err != nil {
		return err
	}
	d := planPage{PlanView: v, Today: domain.Today(), NextIn: v.To.Add(1)}
	// A plan for whole months is followed by one for as many whole months.
	d.NextTo = d.NextIn.Add(v.From.DaysUntil(v.To))
	if v.From.ISO()[8:] == "01" && v.To == v.To.MonthEnd() {
		months := 0
		for m := v.From; m <= v.To; m = m.AddMonths(1) {
			months++
		}
		d.NextTo = d.NextIn.AddMonths(months - 1).MonthEnd()
	}
	in := map[int64]bool{}
	for _, m := range v.Metrics {
		in[m.MeasureID] = true
	}
	measures, err := s.svc.Measures(true)
	if err != nil {
		return err
	}
	for _, m := range measures {
		if !in[m.ID] {
			d.Free = append(d.Free, web.Option{Value: whole(m.ID), Label: m.Label()})
		}
	}
	return c.Render("plan", v.Name, d)
}

func (s *server) planNew(c *web.Ctx) error {
	first := domain.Day(domain.Today().ISO()[:8] + "01")
	return c.Render("plan_form", "Add plan", editor{Title: "Add plan", Action: "/plans/new", Back: "/plans", New: true,
		F: web.NewForm(map[string]string{"from": first.ISO(), "to": first.MonthEnd().ISO()})})
}

func (s *server) planSave(c *web.Ctx, e editor, id int64) error {
	return saveForm(c, "plan_form", e, "Plan saved.", func(f *web.Form) (string, error) {
		in := domain.Plan{Name: f.Text("name", "Name", 100, true), From: readDay(f, "from", "First day", true), To: readDay(f, "to", "Last day", true),
			Linear: f.Bool("linear"), Cap: readPct(f, "cap", "Cap", domain.MaxPay, false), Note: f.Text("note", "Note", 1000, false)}
		if !f.OK() {
			return "", nil
		}
		id, err := s.svc.SavePlan(c.Actor(), id, in)
		return fmt.Sprintf("/plans/%d", id), err
	})
}

func (s *server) planCreate(c *web.Ctx) error {
	return s.planSave(c, editor{Title: "Add plan", Action: "/plans/new", Back: "/plans", New: true}, 0)
}

func (s *server) planOpen(c *web.Ctx) (editor, domain.PlanView, error) {
	id, err := c.PathID()
	if err != nil {
		return editor{}, domain.PlanView{}, err
	}
	v, err := s.svc.PlanByID(id)
	return editor{Title: "Edit plan", Action: fmt.Sprintf("/plans/%d/edit", id), Back: fmt.Sprintf("/plans/%d", id)}, v, err
}

func (s *server) planEdit(c *web.Ctx) error {
	e, v, err := s.planOpen(c)
	if err != nil {
		return err
	}
	e.F = web.NewForm(map[string]string{"name": v.Name, "from": v.From.ISO(), "to": v.To.ISO(), "linear": web.Checked(v.Linear), "cap": v.Cap.Plain(), "note": v.Note})
	return c.Render("plan_form", e.Title, e)
}

func (s *server) planUpdate(c *web.Ctx) error {
	e, v, err := s.planOpen(c)
	if err != nil {
		return err
	}
	return s.planSave(c, e, v.ID)
}

func (s *server) metricAdd(c *web.Ctx) error {
	return action(c, "/plans/%d", "Measure added.", func(f *web.Form, id int64) error {
		measure, weight, gate := f.ID("measure_id", "Measure", true), readPct(f, "weight", "Weight", 100, true), readPct(f, "gate", "Gate", domain.MaxPay, false)
		if weight == 0 {
			f.Fail("weight", "The weight must be more than 0.")
		}
		if err := bad(f); err != nil {
			return err
		}
		return s.svc.AddMetric(c.Actor(), id, measure, weight, gate)
	})
}

// removeFrom handles the small buttons that take a part out of a plan.
func removeFrom(c *web.Ctx, done string, do func(actor string, id int64) (int64, error)) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	plan, err := do(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/plans/%d", plan), "ok", done)
}

func (s *server) metricRemove(c *web.Ctx) error {
	return removeFrom(c, "Measure taken out.", s.svc.RemoveMetric)
}

func (s *server) stepRemove(c *web.Ctx) error {
	return removeFrom(c, "Step taken out.", s.svc.RemoveStep)
}

func (s *server) stepAdd(c *web.Ctx) error {
	return action(c, "/plans/%d", "Step added.", func(f *web.Form, id int64) error {
		from, pay := readPct(f, "from", "Achievement", domain.MaxPay, true), readPct(f, "pay", "Pay", domain.MaxPay, true)
		if err := bad(f); err != nil {
			return err
		}
		return s.svc.AddStep(c.Actor(), id, from, pay)
	})
}

func (s *server) targetForm(c *web.Ctx) error {
	e, v, err := s.planOpen(c)
	if err != nil {
		return err
	}
	e.F, e.X, e.Action = web.NewForm(nil), v, e.Back+"/import"
	return c.Render("target_import", "Import targets", e)
}

func (s *server) targetImport(c *web.Ctx) error {
	e, v, err := s.planOpen(c)
	if err != nil {
		return err
	}
	e.F, e.X, e.Action = c.Form(), v, e.Back+"/import"
	raw, err := pasted(c)
	if err == nil {
		var added, changed int
		if added, changed, err = s.svc.ImportTargets(c.Actor(), v.ID, raw); err == nil {
			return c.Redirect(e.Back, "ok", fmt.Sprintf("Reps added: %d, changed: %d.", added, changed))
		}
	}
	if !e.F.Absorb(err) {
		return err
	}
	return c.RenderInvalid("target_import", "Import targets", e)
}

// targetExport writes the file that the import reads.
func (s *server) targetExport(c *web.Ctx) error {
	_, v, err := s.planOpen(c)
	if err != nil {
		return err
	}
	header := []string{"rep", "bonus"}
	for _, m := range v.Metrics {
		header = append(header, m.Measure.Code)
	}
	var rows [][]string
	for _, x := range v.Sheets {
		sheet, err := s.svc.SheetByID(x.ID, nil)
		if err != nil {
			return err
		}
		row := []string{x.Rep.Code, x.Bonus.Plain()}
		for _, m := range v.Metrics {
			row = append(row, sheet.Targets[m.ID].Plain())
		}
		rows = append(rows, row)
	}
	return c.CSV("targets.csv", header, rows)
}

func (s *server) planStart(c *web.Ctx) error {
	return action(c, "/plans/%d", "The plan is running. The reps can see it now.", func(_ *web.Form, id int64) error {
		return s.svc.Activate(c.Actor(), id)
	})
}

func (s *server) planClose(c *web.Ctx) error {
	return action(c, "/plans/%d", "The plan is closed and its numbers are fixed. A sales manager has to approve it.", func(_ *web.Form, id int64) error {
		return s.svc.ClosePlan(c.Actor(), id)
	})
}

func (s *server) planReopen(c *web.Ctx) error {
	return action(c, "/plans/%d", "The plan is open again.", func(f *web.Form, id int64) error {
		reason := f.Text("reason", "Reason", 200, true)
		if err := bad(f); err != nil {
			return err
		}
		return s.svc.Reopen(c.Actor(), id, reason)
	})
}

func (s *server) planApprove(c *web.Ctx) error {
	return action(c, "/plans/%d", "Plan approved. The list for payroll is ready.", func(_ *web.Form, id int64) error {
		return s.svc.ApprovePlan(c.Actor(), id)
	})
}

func (s *server) planPay(c *web.Ctx) error {
	return action(c, "/plans/%d", "Plan marked as paid.", func(f *web.Form, id int64) error {
		on := readDay(f, "on", "Date", true)
		if err := bad(f); err != nil {
			return err
		}
		return s.svc.MarkPaid(c.Actor(), id, on)
	})
}

func (s *server) planCopy(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	name, from, to := f.Text("name", "Name", 100, true), readDay(f, "from", "First day", true), readDay(f, "to", "Last day", true)
	growth := readPct(f, "growth", "Targets", domain.MaxPay, true)
	if err := bad(f); err != nil {
		return err
	}
	newID, err := s.svc.CopyPlan(c.Actor(), id, name, from, to, growth)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/plans/%d", newID), "ok", "Draft created. Check it before you start it.")
}

func (s *server) planDelete(c *web.Ctx) error {
	return action(c, "/plans", "Draft deleted.", func(_ *web.Form, id int64) error {
		return s.svc.DeletePlan(c.Actor(), id)
	})
}

func (s *server) payroll(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, rows, err := s.svc.Payroll(id)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{r.Rep.Code, r.Rep.Name, r.Rep.Team, p.Name, r.Calc.Now.Total.Plain(), r.Adjusted.Plain(), r.Payout().Plain()})
	}
	return c.CSV("payroll.csv", []string{"rep", "name", "team", "plan", "bonus", "adjustments", "to_pay"}, out)
}

type reportPage struct {
	F      *web.Form
	From   domain.Day
	To     domain.Day
	Rows   []domain.TeamRow
	All    domain.TeamRow
	Export string
}

func (s *server) reportData(c *web.Ctx) (reportPage, error) {
	today := domain.Today()
	d := reportPage{From: queryDay(c, "from", today.AddMonths(-12)), To: queryDay(c, "to", today.AddMonths(3)), Export: exportLink(c, "/reports/export.csv")}
	d.F = web.NewForm(map[string]string{"from": d.From.ISO(), "to": d.To.ISO()})
	var err error
	d.Rows, d.All, err = s.svc.Report(d.From, d.To)
	return d, err
}

func (s *server) report(c *web.Ctx) error {
	d, err := s.reportData(c)
	if err != nil {
		return err
	}
	return c.Render("report", "Report", d)
}

func (s *server) reportExport(c *web.Ctx) error {
	d, err := s.reportData(c)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(d.Rows))
	for _, r := range d.Rows {
		out = append(out, []string{r.Plan.Name, r.Plan.From.ISO(), r.Plan.To.ISO(), r.Plan.Status, r.Team, whole(r.Reps), whole(r.Hit),
			r.AtTarget.Plain(), r.Bonus.Plain(), r.Adjusted.Plain(), r.Payout.Plain(), web.FormatFloat(r.Share())})
	}
	return c.CSV("bonus-by-team.csv", []string{"plan", "from", "to", "status", "team", "reps", "reps_on_target", "bonus_at_target", "bonus", "adjustments", "payout", "payout_percent"}, out)
}
