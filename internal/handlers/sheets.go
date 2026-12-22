package handlers

import (
	"fmt"
	"math"
	"strconv"

	"zenvosoft.com/sales-target-and-incentive-calculator/internal/domain"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/auth"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/fault"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/web"
)

type myPage struct {
	Linked bool
	Rep    domain.Rep
	Sheets []domain.RepSheet
}

// my shows the plans of the rep who is signed in.
func (s *server) my(c *web.Ctx) error {
	r, ok, err := s.svc.RepOf(c.User.Username)
	if err != nil {
		return err
	}
	d := myPage{Linked: ok, Rep: r}
	if ok {
		if d.Sheets, err = s.svc.SheetsOf(r.ID); err != nil {
			return err
		}
	}
	return c.Render("my", "My bonus", d)
}

// mayRead lets reps see only their own sheets, and no drafts.
func mayRead(c *web.Ctx, v domain.SheetView) error {
	if c.User.Can(auth.Operator) {
		return nil
	}
	if v.Rep.Username == "" || v.Rep.Username != c.User.Username || v.Plan.Status == domain.PlanDraft {
		return fault.Denied("You can only see your own bonus.")
	}
	return nil
}

type sheetPage struct {
	domain.SheetView
	Trying bool
	Try    map[int64]string
	Own    bool
	CanAsk bool
}

func (s *server) sheetView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	v, err := s.svc.SheetByID(id, nil)
	if err != nil {
		return err
	}
	if err := mayRead(c, v); err != nil {
		return err
	}
	d := sheetPage{SheetView: v, Try: map[int64]string{}, Own: v.Rep.Username != "" && v.Rep.Username == c.User.Username}
	d.CanAsk = v.Plan.Status == domain.PlanActive || v.Plan.Status == domain.PlanClosed
	suppose := map[int64]domain.Num{}
	for _, r := range v.Calc.Rows {
		text := c.Query(fmt.Sprintf("try_%d", r.MetricID))
		x, err := strconv.ParseFloat(text, 64)
		if err != nil || x < 0 || x > domain.MaxValue || math.IsNaN(x) {
			d.Try[r.MetricID] = r.Forecast.Plain()
			continue
		}
		suppose[r.MetricID], d.Try[r.MetricID] = domain.NumOf(x), text
	}
	if d.Trying = len(suppose) > 0 && !v.Fixed; d.Trying {
		if d.SheetView, err = s.svc.SheetByID(id, suppose); err != nil {
			return err
		}
	}
	return c.Render("sheet", v.Rep.Name+", "+v.Plan.Name, d)
}

func (s *server) sheetAsk(c *web.Ctx) error {
	return action(c, "/sheets/%d", "Question sent.", func(f *web.Form, id int64) error {
		v, err := s.svc.SheetByID(id, nil)
		if err != nil {
			return err
		}
		if err := mayRead(c, v); err != nil {
			return err
		}
		text := f.Text("text", "Question", 500, true)
		if err := bad(f); err != nil {
			return err
		}
		return s.svc.Ask(c.Actor(), id, text)
	})
}

func (s *server) questionAnswer(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	f := c.Form()
	text := f.Text("text", "Answer", 500, true)
	if err := bad(f); err != nil {
		return err
	}
	sheet, err := s.svc.Answer(c.Actor(), id, text)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/sheets/%d", sheet), "ok", "Answer saved.")
}

func (s *server) sheetAdjust(c *web.Ctx) error {
	return action(c, "/sheets/%d", "Adjustment proposed. A sales manager has to approve it.", func(f *web.Form, id int64) error {
		amount := domain.MoneyOf(f.Float("amount", "Amount", -domain.MaxBonus, domain.MaxBonus, true))
		reason := f.Text("reason", "Reason", 300, true)
		if err := bad(f); err != nil {
			return err
		}
		return s.svc.Adjust(c.Actor(), id, amount, reason)
	})
}

func (s *server) decide(c *web.Ctx, approve bool, done string) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	sheet, err := s.svc.DecideAdjustment(c.Actor(), id, approve)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/sheets/%d", sheet), "ok", done)
}

func (s *server) adjustmentApprove(c *web.Ctx) error {
	return s.decide(c, true, "Adjustment approved.")
}

func (s *server) adjustmentReject(c *web.Ctx) error {
	return s.decide(c, false, "Adjustment rejected.")
}

// sheetChoices are the lists and fields of the page for bonus and targets.
type sheetChoices struct {
	Plan    domain.Plan
	Reps    []web.Option
	Metrics []domain.MetricRow
}

func (s *server) sheetEditor(planID int64) (editor, error) {
	v, err := s.svc.PlanByID(planID)
	if err != nil {
		return editor{}, err
	}
	x := sheetChoices{Plan: v.Plan, Metrics: v.Metrics}
	in := map[int64]bool{}
	for _, r := range v.Sheets {
		in[r.RepID] = true
	}
	reps, err := s.svc.Reps("", true)
	if err != nil {
		return editor{}, err
	}
	for _, r := range reps {
		if !in[r.ID] {
			x.Reps = append(x.Reps, web.Option{Value: whole(r.ID), Label: r.Label()})
		}
	}
	return editor{X: x}, nil
}

func readSheet(f *web.Form, x sheetChoices) domain.SheetInput {
	in := domain.SheetInput{Bonus: domain.MoneyOf(f.Float("bonus", "Bonus", 0, domain.MaxBonus, true)),
		From: readDay(f, "from", "First day", true), To: readDay(f, "to", "Last day", true), Targets: map[int64]domain.Num{}}
	for _, m := range x.Metrics {
		in.Targets[m.ID] = domain.NumOf(f.Float(fmt.Sprintf("target_%d", m.ID), m.Measure.Name, 0, domain.MaxValue, true))
	}
	return in
}

func (s *server) newSheet(c *web.Ctx) (editor, int64, error) {
	id, err := c.PathID()
	if err != nil {
		return editor{}, 0, err
	}
	e, err := s.sheetEditor(id)
	e.Title, e.Action, e.Back, e.New = "Add a rep", fmt.Sprintf("/plans/%d/add", id), fmt.Sprintf("/plans/%d", id), true
	return e, id, err
}

func (s *server) sheetNew(c *web.Ctx) error {
	e, _, err := s.newSheet(c)
	if err != nil {
		return err
	}
	p := e.X.(sheetChoices).Plan
	e.F = web.NewForm(map[string]string{"from": p.From.ISO(), "to": p.To.ISO()})
	return c.Render("sheet_form", e.Title, e)
}

func (s *server) sheetCreate(c *web.Ctx) error {
	e, id, err := s.newSheet(c)
	if err != nil {
		return err
	}
	return saveForm(c, "sheet_form", e, "Rep added.", func(f *web.Form) (string, error) {
		rep, in := f.ID("rep_id", "Rep", true), readSheet(f, e.X.(sheetChoices))
		if !f.OK() {
			return "", nil
		}
		return e.Back, s.svc.AddRep(c.Actor(), id, rep, in)
	})
}

func (s *server) oldSheet(c *web.Ctx) (editor, domain.SheetView, error) {
	id, err := c.PathID()
	if err != nil {
		return editor{}, domain.SheetView{}, err
	}
	v, err := s.svc.SheetByID(id, nil)
	if err != nil {
		return editor{}, v, err
	}
	e, err := s.sheetEditor(v.PlanID)
	e.Title, e.Action, e.Back = "Targets of "+v.Rep.Label(), fmt.Sprintf("/sheets/%d/edit", id), fmt.Sprintf("/sheets/%d", id)
	return e, v, err
}

func (s *server) sheetEdit(c *web.Ctx) error {
	e, v, err := s.oldSheet(c)
	if err != nil {
		return err
	}
	values := map[string]string{"bonus": v.Bonus.Plain(), "from": v.From.ISO(), "to": v.To.ISO()}
	for id, t := range v.Targets {
		values[fmt.Sprintf("target_%d", id)] = t.Plain()
	}
	e.F = web.NewForm(values)
	return c.Render("sheet_form", e.Title, e)
}

func (s *server) sheetUpdate(c *web.Ctx) error {
	e, v, err := s.oldSheet(c)
	if err != nil {
		return err
	}
	return saveForm(c, "sheet_form", e, "Targets saved.", func(f *web.Form) (string, error) {
		in := readSheet(f, e.X.(sheetChoices))
		if !f.OK() {
			return "", nil
		}
		return e.Back, s.svc.SaveSheet(c.Actor(), v.ID, in)
	})
}

func (s *server) sheetRemove(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	plan, err := s.svc.RemoveSheet(c.Actor(), id)
	if err != nil {
		return err
	}
	return c.Redirect(fmt.Sprintf("/plans/%d", plan), "ok", "Rep taken out of the plan.")
}
