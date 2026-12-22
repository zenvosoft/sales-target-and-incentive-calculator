package domain

import (
	"math"
	"strconv"
	"strings"
)

// All arithmetic is done with whole numbers: money in cents, results in
// hundredths and percentages in hundredths of a percent. So 99.99% is never
// taken for 100%, and the same input always gives the same bonus.

// Num is a result or a target in hundredths.
type Num int64

// NumOf rounds to hundredths.
func NumOf(v float64) Num { return Num(math.Round(v * 100)) }

// Float converts for charts and JSON.
func (n Num) Float() float64 { return float64(n) / 100 }

// Plain is the number for form fields and files.
func (n Num) Plain() string { return strconv.FormatFloat(n.Float(), 'f', -1, 64) }

// String groups thousands and leaves out empty decimals.
func (n Num) String() string { return strings.TrimSuffix(Money(n).String(), ".00") }

// Pct is a percentage in hundredths of a percent; 10000 is 100%.
type Pct int64

const full Pct = 100_00

// PctOf rounds to hundredths of a percent.
func PctOf(v float64) Pct { return Pct(math.Round(v * 100)) }

// Float converts for charts and JSON.
func (p Pct) Float() float64 { return float64(p) / 100 }

// Plain is the number for form fields and files.
func (p Pct) Plain() string { return strconv.FormatFloat(p.Float(), 'f', -1, 64) }

// String is the number with a percent sign.
func (p Pct) String() string { return p.Plain() + "%" }

// divide rounds a / b half away from zero.
func divide(a, b int64) int64 {
	if b == 0 {
		return 0
	}
	if b < 0 {
		a, b = -a, -b
	}
	if a < 0 {
		return -((-a + b/2) / b)
	}
	return (a + b/2) / b
}

// achievement = actual / target, cut off (not rounded) after two decimals.
func achievement(actual, target Num) Pct {
	if target <= 0 || actual <= 0 {
		return 0
	}
	return Pct(int64(actual) * int64(full) / int64(target))
}

// payFor finds what is paid for an achievement. Without linear, it is the pay
// of the highest step that was reached. With linear, the pay grows evenly from
// one step to the next. Below the first step nothing is paid, and above the
// last step its pay stays. The steps must be sorted.
func payFor(steps []Step, linear bool, a Pct) Pct {
	var pay Pct
	for i, s := range steps {
		if a < s.From {
			break
		}
		pay = s.Pay
		if linear && i+1 < len(steps) {
			if next := steps[i+1]; a < next.From {
				pay += Pct(divide(int64(a-s.From)*int64(next.Pay-s.Pay), int64(next.From-s.From)))
			}
		}
	}
	return pay
}

// amount = bonus x weight x pay, rounded to the cent.
func amount(bonus Money, weight, pay Pct) Money {
	return Money(divide(int64(bonus)*int64(weight)*int64(pay), int64(full)*int64(full)))
}

// prorate = v x days / all.
func prorate(v int64, days, all int) int64 {
	if all <= 0 {
		return 0
	}
	return divide(v*int64(days), int64(all))
}

// Outcome is the bonus for one set of results.
type Outcome struct {
	Before  Money  `json:"before"` // sum of the metrics
	Total   Money  `json:"total"`  // after gate and cap
	Missed  string `json:"missed"` // measure whose gate was not reached
	Capped  bool   `json:"capped"`
	Percent Pct    `json:"percent"` // total / bonus at target
}

// Row is one metric of a sheet.
type Row struct {
	MetricID    int64  `json:"metric_id"`
	Name        string `json:"name"`
	Unit        string `json:"unit"`
	Kind        string `json:"kind"`
	Weight      Pct    `json:"weight"`
	Gate        Pct    `json:"gate"`
	Target      Num    `json:"target"` // for the days in the plan
	Actual      Num    `json:"actual"`
	Achieved    Pct    `json:"achieved"`
	Pay         Pct    `json:"pay"`
	Amount      Money  `json:"amount"`
	Forecast    Num    `json:"forecast"`
	ForecastPct Pct    `json:"forecast_pct"`
	Expected    Money  `json:"expected"`
	NextFrom    Pct    `json:"next_from"` // next step above the achievement, 0 for none
	NextPay     Pct    `json:"next_pay"`
	Missing     Num    `json:"missing"` // to the next step
	PerDay      Num    `json:"per_day"`
	Gain        Money  `json:"gain"` // what the next step adds for this metric
}

// Calc is a complete calculation for one rep.
type Calc struct {
	AsOf      Day     `json:"as_of"` // last day with results
	Bonus     Money   `json:"bonus"` // at target, for the days in the plan
	Days      int     `json:"days"`  // working days of the rep in the plan
	PlanDays  int     `json:"plan_days"`
	Done      int     `json:"done"`
	Rows      []Row   `json:"rows"`
	Now       Outcome `json:"now"`
	Expected  Outcome `json:"expected"`
	Projected bool    `json:"projected"` // enough days have passed for a forecast
}

// Left is the number of working days that are left.
func (c Calc) Left() int { return c.Days - c.Done }

// Partly reports whether the rep was not in the plan for the whole period.
func (c Calc) Partly() bool { return c.Days != c.PlanDays }

// calcInput is what a calculation needs.
type calcInput struct {
	Steps    []Step
	Linear   bool
	Cap      Pct
	Bonus    Money // for the whole period
	Days     int
	PlanDays int
	Done     int
	Over     bool // the period has ended, so nothing is projected
	Metrics  []metricInput
}

type metricInput struct {
	ID           int64
	Name, Unit   string
	Kind         string
	Weight, Gate Pct
	Target       Num // for the whole period
	Actual       Num
	Suppose      *Num // a result to try out, instead of the forecast
}

// calculate works out the bonus of a rep now and at the end of the period.
//
//	bonus at target = bonus x working days in the plan / working days of the plan
//	target          = likewise, for measures that are added up
//	forecast        = actual / working days done x working days in the plan
//	bonus           = sum over the metrics of bonus at target x weight x pay,
//	                  0 if a gate is missed, and not more than the cap
func calculate(in calcInput) Calc {
	c := Calc{Days: in.Days, PlanDays: in.PlanDays, Done: in.Done}
	c.Bonus = Money(prorate(int64(in.Bonus), in.Days, in.PlanDays))
	c.Projected = in.Over || in.Done > 0
	for _, m := range in.Metrics {
		r := Row{MetricID: m.ID, Name: m.Name, Unit: m.Unit, Kind: m.Kind, Weight: m.Weight, Gate: m.Gate, Target: m.Target, Actual: m.Actual}
		r.Forecast = m.Actual
		if m.Kind == KindSum {
			r.Target = Num(prorate(int64(m.Target), in.Days, in.PlanDays))
			if !in.Over && in.Done > 0 {
				r.Forecast = Num(prorate(int64(m.Actual), in.Days, in.Done))
			}
		}
		if m.Suppose != nil {
			r.Forecast = *m.Suppose
		}
		r.Achieved, r.ForecastPct = achievement(r.Actual, r.Target), achievement(r.Forecast, r.Target)
		r.Pay = payFor(in.Steps, in.Linear, r.Achieved)
		r.Amount = amount(c.Bonus, m.Weight, r.Pay)
		r.Expected = amount(c.Bonus, m.Weight, payFor(in.Steps, in.Linear, r.ForecastPct))
		for _, s := range in.Steps {
			if s.From > r.Achieved && r.Target > 0 {
				r.NextFrom, r.NextPay = s.From, s.Pay
				// Rounded up: with this result the step is reached for sure.
				need := (int64(s.From)*int64(r.Target) + int64(full) - 1) / int64(full)
				r.Missing = Num(need) - r.Actual
				if left := in.Days - in.Done; left > 0 && m.Kind == KindSum {
					r.PerDay = Num((int64(r.Missing) + int64(left) - 1) / int64(left))
				}
				r.Gain = amount(c.Bonus, m.Weight, s.Pay) - r.Amount
				break
			}
		}
		c.Rows = append(c.Rows, r)
	}
	c.Now = outcome(c, in.Cap, func(r Row) (Pct, Money) { return r.Achieved, r.Amount })
	c.Expected = outcome(c, in.Cap, func(r Row) (Pct, Money) { return r.ForecastPct, r.Expected })
	return c
}

func outcome(c Calc, most Pct, of func(Row) (Pct, Money)) Outcome {
	var o Outcome
	for _, r := range c.Rows {
		achieved, money := of(r)
		o.Before += money
		if achieved < r.Gate && o.Missed == "" {
			o.Missed = r.Name
		}
	}
	o.Total = o.Before
	if limit := amount(c.Bonus, full, most); most > 0 && o.Total > limit {
		o.Total, o.Capped = limit, true
	}
	if o.Missed != "" {
		o.Total = 0
	}
	if c.Bonus > 0 {
		o.Percent = Pct(divide(int64(o.Total)*int64(full), int64(c.Bonus)))
	}
	return o
}
