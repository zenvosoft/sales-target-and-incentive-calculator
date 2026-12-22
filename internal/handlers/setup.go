package handlers

import (
	"fmt"
	"strconv"

	"zenvosoft.com/sales-target-and-incentive-calculator/internal/domain"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/audit"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/fault"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/web"
)

// listPage is a list with an optional filter.
type listPage[T any] struct {
	F        *web.Form
	Rows     []T
	Pager    web.Pager
	Reps     []web.Option
	Measures []web.Option
	Export   string
}

// pasted returns the text of a form, or else the file that came with it.
func pasted(c *web.Ctx) ([]byte, error) {
	if text := c.Form().Get("text"); text != "" {
		return []byte(text), nil
	}
	return c.Upload("file")
}

func (s *server) repOptions(activeOnly, byCode bool) ([]web.Option, error) {
	list, err := s.svc.Reps("", activeOnly)
	out := make([]web.Option, 0, len(list))
	for _, r := range list {
		o := web.Option{Value: whole(r.ID), Label: r.Label()}
		if byCode {
			o.Value = r.Code
		}
		out = append(out, o)
	}
	return out, err
}

func (s *server) measureOptions(activeOnly, byCode bool) ([]web.Option, error) {
	list, err := s.svc.Measures(activeOnly)
	out := make([]web.Option, 0, len(list))
	for _, m := range list {
		o := web.Option{Value: whole(m.ID), Label: m.Label()}
		if byCode {
			o.Value = m.Code
		}
		out = append(out, o)
	}
	return out, err
}

func (s *server) resultRows(c *web.Ctx) ([]domain.ResultRow, error) {
	return s.svc.Results(queryID(c, "rep"), queryID(c, "measure"), queryDay(c, "from", ""), queryDay(c, "to", ""))
}

func (s *server) resultList(c *web.Ctx) error {
	rows, err := s.resultRows(c)
	if err != nil {
		return err
	}
	d := listPage[domain.ResultRow]{F: filters(c, "rep", "measure", "from", "to"), Export: exportLink(c, "/results/export.csv")}
	if d.Reps, err = s.repOptions(false, false); err != nil {
		return err
	}
	if d.Measures, err = s.measureOptions(false, false); err != nil {
		return err
	}
	d.Rows, d.Pager = web.Paginate(c, rows, 50)
	return c.Render("results", "Results", d)
}

func (s *server) resultExport(c *web.Ctx) error {
	rows, err := s.resultRows(c)
	if err != nil {
		return err
	}
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string{r.Rep.Code, r.Measure.Code, r.Date.ISO(), r.Value.Plain(), r.Ref})
	}
	return c.CSV("results.csv", []string{"rep", "measure", "date", "value", "ref"}, out)
}

func (s *server) resultEditor() (editor, error) {
	var d listPage[domain.ResultRow]
	var err error
	if d.Reps, err = s.repOptions(true, true); err != nil {
		return editor{}, err
	}
	d.Measures, err = s.measureOptions(true, true)
	return editor{Title: "Enter a result", Action: "/results/new", Back: "/results", New: true, X: d}, err
}

func (s *server) resultNew(c *web.Ctx) error {
	e, err := s.resultEditor()
	if err != nil {
		return err
	}
	e.F = web.NewForm(map[string]string{"date": domain.Today().ISO()})
	return c.Render("result_form", e.Title, e)
}

func (s *server) resultCreate(c *web.Ctx) error {
	e, err := s.resultEditor()
	if err != nil {
		return err
	}
	return saveForm(c, "result_form", e, "Result saved.", func(f *web.Form) (string, error) {
		in := domain.ResultInput{Rep: f.Text("rep", "Rep", 20, true), Measure: f.Text("measure", "Measure", 20, true), Date: readDay(f, "date", "Date", true),
			Value: f.Float("value", "Value", -domain.MaxValue, domain.MaxValue, true), Ref: f.Text("ref", "Reference", 60, false)}
		if !f.OK() {
			return "", nil
		}
		_, _, err := s.svc.AddResults(c.Actor(), []domain.ResultInput{in})
		return "/results", err
	})
}

func (s *server) resultForm(c *web.Ctx) error {
	return c.Render("result_import", "Import results", editor{F: web.NewForm(nil)})
}

func (s *server) resultImport(c *web.Ctx) error {
	f := c.Form()
	raw, err := pasted(c)
	if err == nil {
		var list []domain.ResultInput
		if list, err = domain.ParseResults(raw); err == nil {
			var added, changed int
			if added, changed, err = s.svc.AddResults(c.Actor(), list); err == nil {
				return c.Redirect("/results", "ok", fmt.Sprintf("New results: %d, changed: %d.", added, changed))
			}
		}
	}
	// Errors about one column belong to the text as a whole here.
	if !f.Absorb(err) {
		return err
	}
	return c.RenderInvalid("result_import", "Import results", editor{F: f})
}

func (s *server) resultDelete(c *web.Ctx) error {
	return action(c, "/results", "Result deleted.", func(_ *web.Form, id int64) error {
		return s.svc.DeleteResult(c.Actor(), id)
	})
}

func (s *server) repList(c *web.Ctx) error {
	list, err := s.svc.Reps(c.Query("q"), false)
	if err != nil {
		return err
	}
	d := listPage[domain.Rep]{F: filters(c, "q")}
	d.Rows, d.Pager = web.Paginate(c, list, 50)
	return c.Render("reps", "Reps", d)
}

type repPage struct {
	domain.Rep
	Sheets  []domain.RepSheet
	Bars    []web.Point
	History []audit.Entry
}

func (s *server) repView(c *web.Ctx) error {
	id, err := c.PathID()
	if err != nil {
		return err
	}
	var d repPage
	if d.Rep, d.History, err = s.svc.RepByID(id); err != nil {
		return err
	}
	if d.Sheets, err = s.svc.SheetsOf(id); err != nil {
		return err
	}
	for i := min(12, len(d.Sheets)) - 1; i >= 0; i-- {
		x := d.Sheets[i]
		d.Bars = append(d.Bars, web.Point{Label: x.Plan.Name, Value: max(0, x.Payout().Float()), Text: x.Payout().String()})
	}
	return c.Render("rep", d.Label(), d)
}

func (s *server) repEditor(title, act, back string) (editor, error) {
	teams, err := s.svc.Teams()
	return editor{Title: title, Action: act, Back: back, X: teams}, err
}

func (s *server) repNew(c *web.Ctx) error {
	e, err := s.repEditor("Add rep", "/reps/new", "/reps")
	if err != nil {
		return err
	}
	e.F = web.NewForm(map[string]string{"active": web.Checked(true)})
	return c.Render("rep_form", e.Title, e)
}

func (s *server) repSave(c *web.Ctx, e editor, id int64) error {
	return saveForm(c, "rep_form", e, "Rep saved.", func(f *web.Form) (string, error) {
		in := domain.Rep{Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 100, true), Team: f.Text("team", "Team", 60, false),
			Username: f.Text("username", "Login", 60, false), Active: f.Bool("active")}
		if !f.OK() {
			return "", nil
		}
		id, err := s.svc.SaveRep(c.Actor(), id, in)
		return fmt.Sprintf("/reps/%d", id), err
	})
}

func (s *server) repCreate(c *web.Ctx) error {
	e, err := s.repEditor("Add rep", "/reps/new", "/reps")
	if err != nil {
		return err
	}
	return s.repSave(c, e, 0)
}

func (s *server) repOpen(c *web.Ctx) (editor, domain.Rep, error) {
	id, err := c.PathID()
	if err != nil {
		return editor{}, domain.Rep{}, err
	}
	r, _, err := s.svc.RepByID(id)
	if err != nil {
		return editor{}, r, err
	}
	if r.Erased {
		return editor{}, r, fault.Invalid("", "The data of this rep was erased.")
	}
	e, err := s.repEditor("Edit "+r.Code, fmt.Sprintf("/reps/%d/edit", id), fmt.Sprintf("/reps/%d", id))
	return e, r, err
}

func (s *server) repEdit(c *web.Ctx) error {
	e, r, err := s.repOpen(c)
	if err != nil {
		return err
	}
	e.F = web.NewForm(map[string]string{"code": r.Code, "name": r.Name, "team": r.Team, "username": r.Username, "active": web.Checked(r.Active)})
	return c.Render("rep_form", e.Title, e)
}

func (s *server) repUpdate(c *web.Ctx) error {
	e, r, err := s.repOpen(c)
	if err != nil {
		return err
	}
	return s.repSave(c, e, r.ID)
}

func (s *server) repErase(c *web.Ctx) error {
	return action(c, "/reps/%d", "Personal data erased.", func(_ *web.Form, id int64) error {
		return s.svc.EraseRep(c.Actor(), id)
	})
}

func (s *server) measureList(c *web.Ctx) error {
	list, err := s.svc.Measures(false)
	if err != nil {
		return err
	}
	return c.Render("measures", "Measures", list)
}

var kinds = []web.Option{{Value: domain.KindSum, Label: "Add the results up (sales, new shops)"}, {Value: domain.KindLevel, Label: "The latest result counts (share of shops reached)"}}

func (s *server) measureNew(c *web.Ctx) error {
	return c.Render("measure_form", "Add measure", editor{Title: "Add measure", Action: "/measures/new", Back: "/measures", New: true, X: kinds,
		F: web.NewForm(map[string]string{"kind": domain.KindSum, "active": web.Checked(true)})})
}

func (s *server) measureSave(c *web.Ctx, e editor, id int64) error {
	e.X = kinds
	return saveForm(c, "measure_form", e, "Measure saved.", func(f *web.Form) (string, error) {
		in := domain.Measure{Code: f.Text("code", "Code", 20, true), Name: f.Text("name", "Name", 60, true), Unit: f.Text("unit", "Unit", 20, false),
			Kind: f.Choice("kind", "How it counts", kinds, true), Active: f.Bool("active")}
		if !f.OK() {
			return "", nil
		}
		return "/measures", s.svc.SaveMeasure(c.Actor(), id, in)
	})
}

func (s *server) measureCreate(c *web.Ctx) error {
	return s.measureSave(c, editor{Title: "Add measure", Action: "/measures/new", Back: "/measures", New: true}, 0)
}

func (s *server) measureOpen(c *web.Ctx) (editor, domain.Measure, error) {
	id, err := c.PathID()
	if err != nil {
		return editor{}, domain.Measure{}, err
	}
	m, err := s.svc.MeasureByID(id)
	return editor{Title: "Edit " + m.Code, Action: fmt.Sprintf("/measures/%d/edit", id), Back: "/measures", X: kinds}, m, err
}

func (s *server) measureEdit(c *web.Ctx) error {
	e, m, err := s.measureOpen(c)
	if err != nil {
		return err
	}
	e.F = web.NewForm(map[string]string{"code": m.Code, "name": m.Name, "unit": m.Unit, "kind": m.Kind, "active": web.Checked(m.Active)})
	return c.Render("measure_form", e.Title, e)
}

func (s *server) measureUpdate(c *web.Ctx) error {
	e, m, err := s.measureOpen(c)
	if err != nil {
		return err
	}
	return s.measureSave(c, e, m.ID)
}

// weekday is a tick box on the calendar page, starting with Monday.
type weekday struct {
	Key, Name string
	On        bool
}

type calendarPage struct {
	Week     []weekday
	Holidays []domain.Holiday
}

func (s *server) calendar(c *web.Ctx) error {
	x, list, err := s.svc.Calendar()
	if err != nil {
		return err
	}
	d := calendarPage{Holidays: list}
	names := []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}
	for i := 1; i <= 7; i++ {
		key := strconv.Itoa(i % 7)
		on := false
		for _, r := range x.Weekdays {
			on = on || string(r) == key
		}
		d.Week = append(d.Week, weekday{key, names[i%7], on})
	}
	return c.Render("calendar", "Calendar", d)
}

func (s *server) weekSave(c *web.Ctx) error {
	f, days := c.Form(), ""
	for i := range 7 {
		if f.Bool(fmt.Sprintf("day_%d", i)) {
			days += strconv.Itoa(i)
		}
	}
	if err := s.svc.SaveWeek(c.Actor(), days); err != nil {
		return err
	}
	return c.Redirect("/calendar", "ok", "Working days saved.")
}

func (s *server) holidayAdd(c *web.Ctx) error {
	f := c.Form()
	day, name := readDay(f, "date", "Date", true), f.Text("name", "Name", 60, true)
	if err := bad(f); err != nil {
		return err
	}
	if err := s.svc.AddHoliday(c.Actor(), day, name); err != nil {
		return err
	}
	return c.Redirect("/calendar", "ok", "Holiday added.")
}

func (s *server) holidayDelete(c *web.Ctx) error {
	return action(c, "/calendar", "Holiday removed.", func(_ *web.Form, id int64) error {
		return s.svc.DeleteHoliday(c.Actor(), id)
	})
}
