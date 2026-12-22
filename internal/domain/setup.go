package domain

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"

	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/audit"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/fault"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/store"
)

// MaxValue is the largest result or target that is accepted.
const MaxValue = 1_000_000_000

// calendar counts working days.
type calendar struct {
	Settings
	off map[Day]bool
}

func (s *Service) calendar(tx *store.Tx) calendar {
	c := calendar{Settings{Weekdays: "12345"}, map[Day]bool{}}
	if x, ok := s.settings.First(tx, nil); ok {
		c.Settings = x
	}
	for _, h := range s.holidays.List(tx, nil) {
		c.off[h.Date] = true
	}
	return c
}

// days counts the working days from one date to another, both included.
func (c calendar) days(from, to Day) int {
	n := 0
	for d := from; d <= to; d = d.Add(1) {
		if c.Works(d.time().Weekday()) && !c.off[d] {
			n++
		}
	}
	return n
}

// Calendar returns the working week and the holidays, the latest first.
func (s *Service) Calendar() (Settings, []Holiday, error) {
	var x Settings
	var list []Holiday
	err := s.db.View(func(tx *store.Tx) error {
		x, list = s.calendar(tx).Settings, s.holidays.List(tx, nil)
		return nil
	})
	sort.Slice(list, func(a, b int) bool { return list[a].Date > list[b].Date })
	return x, list, err
}

// SaveWeek changes the working days of the week.
func (s *Service) SaveWeek(actor, weekdays string) error {
	return s.db.Update(func(tx *store.Tx) error {
		if weekdays == "" {
			return fault.Invalid("", "Tick at least one working day.")
		}
		x, ok := s.settings.First(tx, nil)
		x.Weekdays = weekdays
		var err error
		if ok {
			err = s.settings.Update(tx, &x)
		} else {
			err = s.settings.Insert(tx, &x)
		}
		if err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "changed", "calendar", x.ID, "working days "+weekdays)
	})
}

// AddHoliday adds a day on which nobody works.
func (s *Service) AddHoliday(actor string, day Day, name string) error {
	return s.db.Update(func(tx *store.Tx) error {
		if h, dup := s.holidays.First(tx, func(h Holiday) bool { return h.Date == day }); dup {
			return fault.Invalid("date", "%s is already in the list: %s.", day, h.Name)
		}
		h := Holiday{Date: day, Name: name}
		if err := s.holidays.Insert(tx, &h); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "added holiday", "calendar", h.ID, day.ISO()+" "+name)
	})
}

// DeleteHoliday makes a holiday a normal day again.
func (s *Service) DeleteHoliday(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		h, err := s.holidays.Get(tx, id)
		if err != nil {
			return err
		}
		if err := s.holidays.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "removed holiday", "calendar", id, h.Date.ISO())
	})
}

// Reps lists people by code.
func (s *Service) Reps(q string, activeOnly bool) ([]Rep, error) {
	var out []Rep
	q = strings.ToLower(q)
	err := s.db.View(func(tx *store.Tx) error {
		out = s.reps.List(tx, func(r Rep) bool {
			return (r.Active || !activeOnly) && strings.Contains(strings.ToLower(r.Label()+" "+r.Team), q)
		})
		return nil
	})
	sort.Slice(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// Teams lists the teams in use.
func (s *Service) Teams() ([]string, error) {
	list, err := s.Reps("", false)
	seen, out := map[string]bool{"": true}, []string{}
	for _, r := range list {
		if !seen[r.Team] {
			seen[r.Team] = true
			out = append(out, r.Team)
		}
	}
	sort.Strings(out)
	return out, err
}

// RepByID returns a rep with its history.
func (s *Service) RepByID(id int64) (Rep, []audit.Entry, error) {
	var r Rep
	var history []audit.Entry
	err := s.db.View(func(tx *store.Tx) (err error) {
		r, err = s.reps.Get(tx, id)
		history = s.audit.For(tx, "rep", id)
		return err
	})
	return r, history, err
}

// RepOf finds the rep that a login belongs to.
func (s *Service) RepOf(username string) (Rep, bool, error) {
	var r Rep
	var ok bool
	err := s.db.View(func(tx *store.Tx) error {
		r, ok = s.reps.First(tx, func(r Rep) bool { return r.Username != "" && strings.EqualFold(r.Username, username) })
		return nil
	})
	return r, ok, err
}

// SaveRep adds (id 0) or changes a rep.
func (s *Service) SaveRep(actor string, id int64, in Rep) (int64, error) {
	err := s.db.Update(func(tx *store.Tx) error {
		in.Code, in.Username = code(in.Code), strings.ToLower(in.Username)
		if _, dup := s.reps.First(tx, func(x Rep) bool { return x.Code == in.Code && x.ID != id }); dup {
			return fault.Invalid("code", "There is already a rep with this code.")
		}
		if x, dup := s.reps.First(tx, func(x Rep) bool { return in.Username != "" && x.Username == in.Username && x.ID != id }); dup {
			return fault.Invalid("username", "This login belongs to %s.", x.Label())
		}
		if id == 0 {
			if err := s.reps.Insert(tx, &in); err != nil {
				return err
			}
			id = in.ID
		} else {
			x, err := s.reps.Get(tx, id)
			if err != nil {
				return err
			}
			if x.Erased {
				return fault.Invalid("", "The data of this rep was erased.")
			}
			in.Meta = x.Meta
			if err := s.reps.Update(tx, &in); err != nil {
				return err
			}
		}
		return s.audit.Add(tx, actor, "saved", "rep", id, fmt.Sprintf("%s, team %s, active %t", in.Code, in.Team, in.Active))
	})
	return id, err
}

// EraseRep removes the name and login of a rep that has left, and the texts
// about the rep. Results and amounts stay under the code.
func (s *Service) EraseRep(actor string, id int64) error {
	err := s.db.Update(func(tx *store.Tx) error {
		r, err := s.reps.Get(tx, id)
		if err != nil {
			return err
		}
		if r.Active || r.Erased {
			return fault.Invalid("", "Only the data of a rep that is not active can be erased, and only once.")
		}
		own := map[int64]bool{}
		for _, x := range s.sheets.List(tx, func(x Sheet) bool { return x.RepID == id }) {
			p, err := s.plans.Get(tx, x.PlanID)
			if err != nil {
				return err
			}
			if p.Status != PlanPaid {
				return fault.Invalid("", "The plan %s is not paid yet.", p.Name)
			}
			own[x.ID] = true
		}
		for _, a := range s.adjustments.List(tx, func(a Adjustment) bool { return own[a.SheetID] }) {
			a.Reason = "Erased"
			if err := s.adjustments.Update(tx, &a); err != nil {
				return err
			}
		}
		for _, q := range s.questions.List(tx, func(q Question) bool { return own[q.SheetID] }) {
			if err := s.questions.Delete(tx, q.ID); err != nil {
				return err
			}
		}
		r.Name, r.Username, r.Erased = "Erased", "", true
		if err := s.reps.Update(tx, &r); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "erased personal data", "rep", id, r.Code)
	})
	if err != nil {
		return err
	}
	return s.db.Purge()
}

// Measures lists measures by code.
func (s *Service) Measures(activeOnly bool) ([]Measure, error) {
	var out []Measure
	err := s.db.View(func(tx *store.Tx) error {
		out = s.measures.List(tx, func(m Measure) bool { return m.Active || !activeOnly })
		return nil
	})
	sort.Slice(out, func(a, b int) bool { return out[a].Code < out[b].Code })
	return out, err
}

// MeasureByID returns a measure.
func (s *Service) MeasureByID(id int64) (Measure, error) {
	var m Measure
	err := s.db.View(func(tx *store.Tx) (err error) {
		m, err = s.measures.Get(tx, id)
		return err
	})
	return m, err
}

// SaveMeasure adds (id 0) or changes a measure. The way it counts is fixed as
// soon as a plan uses it.
func (s *Service) SaveMeasure(actor string, id int64, in Measure) error {
	return s.db.Update(func(tx *store.Tx) error {
		in.Code = code(in.Code)
		if _, dup := s.measures.First(tx, func(x Measure) bool { return x.Code == in.Code && x.ID != id }); dup {
			return fault.Invalid("code", "There is already a measure with this code.")
		}
		if in.Code == "REP" || in.Code == "BONUS" {
			return fault.Invalid("code", "This code is used for a column of the import. Choose another one.")
		}
		var err error
		if id == 0 {
			err = s.measures.Insert(tx, &in)
			id = in.ID
		} else {
			x, gerr := s.measures.Get(tx, id)
			if gerr != nil {
				return gerr
			}
			if _, used := s.metrics.First(tx, func(m Metric) bool { return m.MeasureID == id }); used && x.Kind != in.Kind {
				return fault.Invalid("kind", "A plan uses this measure, so the way it counts cannot change.")
			}
			in.Meta = x.Meta
			err = s.measures.Update(tx, &in)
		}
		if err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "saved", "measure", id, fmt.Sprintf("%s, %s, active %t", in.Code, in.KindText(), in.Active))
	})
}

// ResultInput is a result as it arrives.
type ResultInput struct {
	Rep, Measure, Ref string
	Date              Day
	Value             float64
}

// AddResults books results. A line with the same rep, measure, day and ref
// replaces the value from before.
func (s *Service) AddResults(actor string, list []ResultInput) (added, changed int, err error) {
	err = s.db.Update(func(tx *store.Tx) error {
		reps, measures := map[string]Rep{}, map[string]Measure{}
		for _, r := range s.reps.List(tx, nil) {
			reps[r.Code] = r
		}
		for _, m := range s.measures.List(tx, func(m Measure) bool { return m.Active }) {
			measures[m.Code] = m
		}
		type key struct {
			rep, measure int64
			day          Day
			ref          string
		}
		old := map[key]Result{}
		for _, r := range s.results.List(tx, nil) {
			old[key{r.RepID, r.MeasureID, r.Date, r.Ref}] = r
		}
		for i, in := range list {
			at := ""
			if len(list) > 1 {
				at = fmt.Sprintf("Line %d: ", i+1)
			}
			rep, ok := reps[code(in.Rep)]
			if !ok {
				return fault.Invalid("rep", "%sthere is no rep %s.", at, code(in.Rep))
			}
			m, ok := measures[code(in.Measure)]
			if !ok {
				return fault.Invalid("measure", "%sthere is no active measure %s.", at, code(in.Measure))
			}
			if in.Date == "" || in.Date > Today() {
				return fault.Invalid("date", "%sthe date is missing or in the future.", at)
			}
			if in.Value > MaxValue || in.Value < -MaxValue || in.Value != in.Value {
				return fault.Invalid("value", "%sthe value cannot be right.", at)
			}
			r := Result{RepID: rep.ID, MeasureID: m.ID, Date: in.Date, Ref: strings.TrimSpace(in.Ref), Value: NumOf(in.Value)}
			if len(r.Ref) > 60 {
				return fault.Invalid("ref", "%sthe reference is longer than 60 characters.", at)
			}
			k := key{r.RepID, r.MeasureID, r.Date, r.Ref}
			have, dup := old[k]
			switch {
			case dup && have.Value == r.Value:
				continue
			case dup:
				r.Meta = have.Meta
				if err := s.results.Update(tx, &r); err != nil {
					return err
				}
				changed++
			default:
				if err := s.results.Insert(tx, &r); err != nil {
					return err
				}
				added++
			}
			old[k] = r
		}
		if added+changed == 0 {
			return nil
		}
		return s.audit.Add(tx, actor, "booked", "results", 0, fmt.Sprintf("%d new, %d changed", added, changed))
	})
	return added, changed, err
}

// ParseResults reads a CSV file with the columns rep, measure, date, value and
// ref.
func ParseResults(raw []byte) ([]ResultInput, error) {
	rows, err := readCSV(raw)
	if err != nil {
		return nil, err
	}
	if h := strings.Join(rows[0], ","); h != "rep,measure,date,value,ref" && h != "rep,measure,date,value" {
		return nil, fault.Invalid("text", "The first line must be: rep,measure,date,value,ref")
	}
	out := make([]ResultInput, 0, len(rows)-1)
	for i, row := range rows[1:] {
		day, ok := ParseDay(row[2])
		if !ok {
			return nil, fault.Invalid("text", "Line %d: write the date as YYYY-MM-DD.", i+1)
		}
		v, err := strconv.ParseFloat(row[3], 64)
		if err != nil {
			return nil, fault.Invalid("text", "Line %d: %q is not a number. Write it like 1234.50.", i+1, row[3])
		}
		in := ResultInput{Rep: row[0], Measure: row[1], Date: day, Value: v}
		if len(row) > 4 {
			in.Ref = row[4]
		}
		out = append(out, in)
	}
	return out, nil
}

// readCSV returns the lines of a file, with the names of the columns in lower
// case first. Comma or semicolon separates the columns.
func readCSV(raw []byte) ([][]string, error) {
	text := strings.ReplaceAll(strings.ReplaceAll(strings.TrimPrefix(string(raw), "\ufeff"), "\r\n", "\n"), "\r", "\n")
	r := csv.NewReader(strings.NewReader(text))
	r.TrimLeadingSpace = true
	if head, _, _ := strings.Cut(text, "\n"); strings.Count(head, ";") > strings.Count(head, ",") {
		r.Comma = ';'
	}
	var rows [][]string
	for {
		row, err := r.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fault.Invalid("text", "The file cannot be read: %v.", err)
		}
		for i := range row {
			row[i] = strings.TrimSpace(row[i])
			if len(rows) == 0 {
				row[i] = strings.ToLower(row[i])
			}
		}
		if rows = append(rows, row); len(rows) > 50_001 {
			return nil, fault.Invalid("text", "Send at most 50000 lines in one file.")
		}
	}
	if len(rows) < 2 {
		return nil, fault.Invalid("text", "The file needs a line with the column names and at least one line below it.")
	}
	return rows, nil
}

// ResultRow is a result with its names.
type ResultRow struct {
	Result
	Rep     Rep
	Measure Measure
}

// Results lists results, the latest first.
func (s *Service) Results(repID, measureID int64, from, to Day) ([]ResultRow, error) {
	var out []ResultRow
	err := s.db.View(func(tx *store.Tx) error {
		for _, r := range s.results.List(tx, func(r Result) bool {
			return (repID == 0 || r.RepID == repID) && (measureID == 0 || r.MeasureID == measureID) && r.Date >= from && (to == "" || r.Date <= to)
		}) {
			x := ResultRow{Result: r}
			x.Rep, _ = s.reps.Get(tx, r.RepID)
			x.Measure, _ = s.measures.Get(tx, r.MeasureID)
			out = append(out, x)
		}
		return nil
	})
	sort.SliceStable(out, func(a, b int) bool { return out[a].Date > out[b].Date })
	return out, err
}

// DeleteResult removes a result that was booked by mistake.
func (s *Service) DeleteResult(actor string, id int64) error {
	return s.db.Update(func(tx *store.Tx) error {
		r, err := s.results.Get(tx, id)
		if err != nil {
			return err
		}
		rep, err := s.reps.Get(tx, r.RepID)
		if err != nil {
			return err
		}
		if err := s.results.Delete(tx, id); err != nil {
			return err
		}
		return s.audit.Add(tx, actor, "deleted", "results", id, fmt.Sprintf("%s on %s: %s", rep.Code, r.Date.ISO(), r.Value))
	})
}
