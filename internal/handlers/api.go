package handlers

import (
	"strings"

	"zenvosoft.com/sales-target-and-incentive-calculator/internal/domain"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/fault"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/store"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/web"
)

// apiResults books results from an ERP or a sales app. Sending them again
// changes nothing; another value for the same key replaces the old one.
func (s *server) apiResults(c *web.Ctx) error {
	var in struct {
		Results []struct {
			Rep     string   `json:"rep"`
			Measure string   `json:"measure"`
			Date    string   `json:"date"`
			Ref     string   `json:"ref"`
			Value   *float64 `json:"value"`
		} `json:"results"`
	}
	if err := c.ReadJSON(&in); err != nil {
		return err
	}
	if len(in.Results) == 0 || len(in.Results) > 5000 {
		return fault.Invalid("results", "Send between 1 and 5000 results.")
	}
	list := make([]domain.ResultInput, 0, len(in.Results))
	for i, r := range in.Results {
		day, ok := domain.ParseDay(r.Date)
		if !ok || r.Value == nil {
			return fault.Invalid("results", "Line %d: send date as YYYY-MM-DD and a value.", i+1)
		}
		list = append(list, domain.ResultInput{Rep: r.Rep, Measure: r.Measure, Date: day, Ref: r.Ref, Value: *r.Value})
	}
	added, changed, err := s.svc.AddResults(c.Actor(), list)
	if err != nil {
		return err
	}
	return c.JSON(200, map[string]any{"added": added, "changed": changed})
}

// apiBonus answers what a sales app shows to a rep: all running plans.
func (s *server) apiBonus(c *web.Ctx) error {
	reps, err := s.svc.Reps("", false)
	if err != nil {
		return err
	}
	for _, r := range reps {
		if !strings.EqualFold(r.Code, c.R.PathValue("code")) {
			continue
		}
		sheets, err := s.svc.SheetsOf(r.ID)
		if err != nil {
			return err
		}
		plans := []map[string]any{}
		for _, x := range sheets {
			if x.Plan.Status != domain.PlanActive {
				continue
			}
			rows := []map[string]any{}
			for _, m := range x.Calc.Rows {
				rows = append(rows, map[string]any{"measure": m.Name, "unit": m.Unit, "target": m.Target.Float(), "actual": m.Actual.Float(),
					"achieved_percent": m.Achieved.Float(), "forecast": m.Forecast.Float(), "missing_to_next_step": m.Missing.Float(), "needed_per_day": m.PerDay.Float()})
			}
			plans = append(plans, map[string]any{"plan": x.Plan.Name, "from": x.Plan.From, "to": x.Plan.To, "results_to": x.Calc.AsOf, "working_days_left": x.Calc.Left(),
				"bonus_at_target": x.Calc.Bonus.Float(), "bonus_now": x.Payout().Float(), "bonus_expected": (x.Calc.Expected.Total + x.Adjusted).Float(), "measures": rows})
		}
		return c.JSON(200, map[string]any{"rep": r.Code, "plans": plans})
	}
	return store.ErrNotFound
}

func (s *server) apiPayroll(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	p, rows, err := s.svc.Payroll(id)
	if err != nil {
		return err
	}
	out := []map[string]any{}
	for _, r := range rows {
		out = append(out, map[string]any{"rep": r.Rep.Code, "bonus": r.Calc.Now.Total.Float(), "adjustments": r.Adjusted.Float(), "to_pay": r.Payout().Float()})
	}
	return c.JSON(200, map[string]any{"plan": p.Name, "status": p.Status, "payments": out})
}
