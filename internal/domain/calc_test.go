package domain

import (
	"math"
	"testing"
	"time"
)

// Every expected number in this file was worked out by hand; the way is in the
// comment next to it.

var steps = []Step{{From: 80_00, Pay: 50_00}, {From: 100_00, Pay: 100_00}, {From: 120_00, Pay: 150_00}}

func TestAchievementIsCutOff(t *testing.T) {
	for _, c := range []struct {
		actual, target Num
		want           Pct
	}{
		{99_999_99, 100_000_00, 99_99},   // 99.99999%, not 100%
		{100_000_00, 100_000_00, 100_00}, // exactly on target
		{1_00, 3_00, 33_33},              // 33.333%
		{5_00, 0, 0},                     // no target
		{-5_00, 10_00, 0},                // more returns than sales
	} {
		if got := achievement(c.actual, c.target); got != c.want {
			t.Errorf("%s of %s: got %s, want %s", c.actual, c.target, got, c.want)
		}
	}
}

func TestPayFor(t *testing.T) {
	for _, c := range []struct {
		achieved     Pct
		stepped, lin Pct
	}{
		{79_99, 0, 0},            // below the first step
		{80_00, 50_00, 50_00},    // on it
		{90_00, 50_00, 75_00},    // half way from 80 to 100: 50 + 25
		{99_99, 50_00, 99_98},    // 50 + 19.99 / 20 x 50 = 99.975
		{100_00, 100_00, 100_00}, // on target
		{110_00, 100_00, 125_00}, // half way from 100 to 120
		{300_00, 150_00, 150_00}, // the last step stays
	} {
		if got := payFor(steps, false, c.achieved); got != c.stepped {
			t.Errorf("stepped %s: got %s, want %s", c.achieved, got, c.stepped)
		}
		if got := payFor(steps, true, c.achieved); got != c.lin {
			t.Errorf("linear %s: got %s, want %s", c.achieved, got, c.lin)
		}
	}
	if got := payFor(nil, true, 100_00); got != 0 {
		t.Errorf("without steps: %s", got)
	}
}

func TestAmountRoundsToTheCent(t *testing.T) {
	for _, c := range []struct {
		bonus       Money
		weight, pay Pct
		want        Money
	}{
		{1000_00, 60_00, 50_00, 300_00},                  // 1000 x 0.6 x 0.5
		{333_33, 33_33, 100_00, 111_10},                  // 111.098889
		{0_01, 50_00, 100_00, 0_01},                      // half a cent goes up
		{0_01, 49_00, 100_00, 0},                         // 0.49 cents
		{10_000_000_00, 100_00, 1000_00, 100_000_000_00}, // the largest bonus does not overflow
	} {
		if got := amount(c.bonus, c.weight, c.pay); got != c.want {
			t.Errorf("%s x %s x %s: got %s, want %s", c.bonus, c.weight, c.pay, got, c.want)
		}
	}
}

func TestDivide(t *testing.T) {
	for _, c := range []struct{ a, b, want int64 }{{5, 2, 3}, {-5, 2, -3}, {4, 3, 1}, {-4, 3, -1}, {5, -2, -3}, {5, 0, 0}} {
		if got := divide(c.a, c.b); got != c.want {
			t.Errorf("%d / %d: got %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func two(sales, shops Num) calcInput {
	return calcInput{Steps: steps, Bonus: 1000_00, Days: 20, PlanDays: 20, Done: 10, Metrics: []metricInput{
		{ID: 1, Name: "Sales", Kind: KindSum, Weight: 70_00, Target: 50_000_00, Actual: sales},
		{ID: 2, Name: "Shops reached", Kind: KindLevel, Weight: 30_00, Gate: 80_00, Target: 90_00, Actual: shops},
	}}
}

func TestCalculateHalfWay(t *testing.T) {
	// Sales 25,000 of 50,000 = 50%: nothing yet.
	// Shops 81 of 90 = 90%: 50% of 1000 x 30% = 150.
	// At this pace, sales are 50,000 = 100%: 700. Together 850.
	c := calculate(two(25_000_00, 81_00))
	if c.Now.Total != 150_00 || c.Expected.Total != 850_00 || c.Expected.Percent != 85_00 {
		t.Errorf("now %s, expected %s (%s)", c.Now.Total, c.Expected.Total, c.Expected.Percent)
	}
	// Next step 80% = 40,000: 15,000 more in 10 days = 1,500 a day, worth 350.
	r := c.Rows[0]
	if r.NextFrom != 80_00 || r.Missing != 15_000_00 || r.PerDay != 1_500_00 || r.Gain != 350_00 {
		t.Errorf("next step: %+v", r)
	}
	// A level has no amount per day: 100% = 90, so 9 are missing.
	if r = c.Rows[1]; r.Missing != 9_00 || r.PerDay != 0 || r.Gain != 150_00 {
		t.Errorf("next step of the level: %+v", r)
	}
}

func TestGateTakesEverything(t *testing.T) {
	// Shops 71 of 90 = 78.88% is below the gate of 80%, so 1050 for sales are lost.
	c := calculate(two(60_000_00, 71_00))
	if c.Now.Before != 1050_00 || c.Now.Total != 0 || c.Now.Missed != "Shops reached" {
		t.Errorf("got %+v", c.Now)
	}
	// 72 of 90 is exactly 80%: 1050 + 150.
	if c = calculate(two(60_000_00, 72_00)); c.Now.Total != 1200_00 || c.Now.Missed != "" {
		t.Errorf("on the gate: %+v", c.Now)
	}
}

func TestCap(t *testing.T) {
	// 1050 + 450 = 1500, the cap of 130% allows 1300.
	in := two(60_000_00, 108_00)
	in.Cap = 130_00
	if c := calculate(in); c.Now.Before != 1500_00 || c.Now.Total != 1300_00 || !c.Now.Capped {
		t.Errorf("got %+v", c.Now)
	}
}

func TestJoinedLate(t *testing.T) {
	// 15 of 20 days: bonus 750, sales target 37,500. The level stays at 90.
	// 45,000 of 37,500 = 120%: 750 x 70% x 150% = 787.50.
	// 90 of 90 = 100%: 750 x 30% = 225. Together 1,012.50.
	in := two(45_000_00, 90_00)
	in.Days, in.Done, in.Over = 15, 15, true
	c := calculate(in)
	if c.Bonus != 750_00 || c.Rows[0].Target != 37_500_00 || c.Rows[1].Target != 90_00 {
		t.Errorf("bonus %s, targets %s and %s", c.Bonus, c.Rows[0].Target, c.Rows[1].Target)
	}
	if c.Now.Total != 1012_50 || c.Expected.Total != c.Now.Total {
		t.Errorf("now %s, expected %s", c.Now.Total, c.Expected.Total)
	}
}

func TestLinearPlan(t *testing.T) {
	// Sales 45,000 = 90% pays 75%: 525. Shops 81 = 90% pays 75%: 225.
	in := two(45_000_00, 81_00)
	in.Linear, in.Over = true, true
	if c := calculate(in); c.Now.Total != 750_00 {
		t.Errorf("got %s, want 750.00", c.Now.Total)
	}
}

func TestSuppose(t *testing.T) {
	in := two(25_000_00, 81_00)
	try := Num(60_000_00) // 120%: 1050, with 150 for the shops
	in.Metrics[0].Suppose = &try
	if c := calculate(in); c.Expected.Total != 1200_00 || c.Now.Total != 150_00 {
		t.Errorf("expected %s, now %s", c.Expected.Total, c.Now.Total)
	}
}

func TestFirstDayHasNoForecast(t *testing.T) {
	in := two(0, 0)
	in.Done = 0
	if c := calculate(in); c.Projected || c.Expected.Total != 0 || c.Left() != 20 {
		t.Errorf("got %+v", c)
	}
}

func TestMissingIsEnough(t *testing.T) {
	// 80% of 33.33 is 26.664; 26.66 would be 79.98%, so 26.67 are needed.
	in := calcInput{Steps: steps, Bonus: 100_00, Days: 1, PlanDays: 1, Metrics: []metricInput{{Kind: KindSum, Weight: 100_00, Target: 33_33}}}
	c := calculate(in)
	if c.Rows[0].Missing != 26_67 || achievement(26_67, 33_33) < 80_00 || achievement(26_66, 33_33) >= 80_00 {
		t.Errorf("missing %s", c.Rows[0].Missing)
	}
}

func TestWorkdays(t *testing.T) {
	cal := calendar{Settings{Weekdays: "12345"}, map[Day]bool{"2026-05-01": true}}
	for _, c := range []struct {
		from, to Day
		want     int
	}{
		{"2026-05-01", "2026-05-31", 20}, // 21 weekdays less the holiday on Friday the 1st
		{"2026-05-02", "2026-05-03", 0},  // a weekend
		{"2026-05-04", "2026-05-08", 5},
		{"2026-05-08", "2026-05-04", 0}, // the wrong way round
	} {
		if got := cal.days(c.from, c.to); got != c.want {
			t.Errorf("%s to %s: got %d, want %d", c.from, c.to, got, c.want)
		}
	}
	if !(Settings{Weekdays: "06"}).Works(time.Saturday) || (Settings{Weekdays: "06"}).Works(time.Monday) {
		t.Error("weekend shift")
	}
}

func TestTexts(t *testing.T) {
	for got, want := range map[string]string{Num(1_234_50).String(): "1,234.50", Num(1_234_00).String(): "1,234", Num(5_10).Plain(): "5.1",
		Pct(87_50).String(): "87.5%", Pct(100_00).String(): "100%"} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if math.Abs(Num(-1_50).Float()+1.5) > 1e-9 {
		t.Error("negative number")
	}
}
