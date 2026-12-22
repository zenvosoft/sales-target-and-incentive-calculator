// Package handlers connects the web pages and the API to the domain.
package handlers

import (
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/domain"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/auth"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/web"
)

type server struct{ svc *domain.Service }

// Register adds every route of the application. A sales rep (viewer) only
// reaches the pages with the own numbers; the handlers check whose they are.
func Register(app *web.App, svc *domain.Service) {
	s := &server{svc: svc}

	app.Page("GET /dashboard", auth.Viewer, s.dashboard)
	app.Page("GET /my", auth.Viewer, s.my)
	app.Page("GET /sheets/{id}", auth.Viewer, s.sheetView)
	app.Page("POST /sheets/{id}/ask", auth.Viewer, s.sheetAsk)
	app.Page("GET /sheets/{id}/edit", auth.Operator, s.sheetEdit)
	app.Page("POST /sheets/{id}/edit", auth.Operator, s.sheetUpdate)
	app.Page("POST /sheets/{id}/remove", auth.Operator, s.sheetRemove)
	app.Page("POST /sheets/{id}/adjust", auth.Operator, s.sheetAdjust)
	app.Page("POST /questions/{id}/answer", auth.Operator, s.questionAnswer)
	app.Page("POST /adjustments/{id}/approve", auth.Supervisor, s.adjustmentApprove)
	app.Page("POST /adjustments/{id}/reject", auth.Supervisor, s.adjustmentReject)

	app.Page("GET /plans", auth.Operator, s.planList)
	app.Page("GET /plans/new", auth.Supervisor, s.planNew)
	app.Page("POST /plans/new", auth.Supervisor, s.planCreate)
	app.Page("GET /plans/{id}", auth.Operator, s.planView)
	app.Page("GET /plans/{id}/edit", auth.Supervisor, s.planEdit)
	app.Page("POST /plans/{id}/edit", auth.Supervisor, s.planUpdate)
	app.Page("POST /plans/{id}/metrics", auth.Supervisor, s.metricAdd)
	app.Page("POST /metrics/{id}/remove", auth.Supervisor, s.metricRemove)
	app.Page("POST /plans/{id}/steps", auth.Supervisor, s.stepAdd)
	app.Page("POST /steps/{id}/remove", auth.Supervisor, s.stepRemove)
	app.Page("GET /plans/{id}/add", auth.Operator, s.sheetNew)
	app.Page("POST /plans/{id}/add", auth.Operator, s.sheetCreate)
	app.Page("GET /plans/{id}/import", auth.Operator, s.targetForm)
	app.Page("POST /plans/{id}/import", auth.Operator, s.targetImport)
	app.Page("GET /plans/{id}/targets.csv", auth.Operator, s.targetExport)
	app.Page("POST /plans/{id}/start", auth.Supervisor, s.planStart)
	app.Page("POST /plans/{id}/close", auth.Operator, s.planClose)
	app.Page("POST /plans/{id}/reopen", auth.Supervisor, s.planReopen)
	app.Page("POST /plans/{id}/approve", auth.Supervisor, s.planApprove)
	app.Page("POST /plans/{id}/pay", auth.Supervisor, s.planPay)
	app.Page("POST /plans/{id}/copy", auth.Supervisor, s.planCopy)
	app.Page("POST /plans/{id}/delete", auth.Supervisor, s.planDelete)
	app.Page("GET /plans/{id}/payroll.csv", auth.Operator, s.payroll)

	app.Page("GET /results", auth.Operator, s.resultList)
	app.Page("GET /results/export.csv", auth.Operator, s.resultExport)
	app.Page("GET /results/new", auth.Operator, s.resultNew)
	app.Page("POST /results/new", auth.Operator, s.resultCreate)
	app.Page("GET /results/import", auth.Operator, s.resultForm)
	app.Page("POST /results/import", auth.Operator, s.resultImport)
	app.Page("POST /results/{id}/delete", auth.Operator, s.resultDelete)

	app.Page("GET /reps", auth.Operator, s.repList)
	app.Page("GET /reps/new", auth.Operator, s.repNew)
	app.Page("POST /reps/new", auth.Operator, s.repCreate)
	app.Page("GET /reps/{id}", auth.Operator, s.repView)
	app.Page("GET /reps/{id}/edit", auth.Operator, s.repEdit)
	app.Page("POST /reps/{id}/edit", auth.Operator, s.repUpdate)
	app.Page("POST /reps/{id}/erase", auth.Admin, s.repErase)

	app.Page("GET /measures", auth.Operator, s.measureList)
	app.Page("GET /measures/new", auth.Supervisor, s.measureNew)
	app.Page("POST /measures/new", auth.Supervisor, s.measureCreate)
	app.Page("GET /measures/{id}/edit", auth.Supervisor, s.measureEdit)
	app.Page("POST /measures/{id}/edit", auth.Supervisor, s.measureUpdate)
	app.Page("GET /calendar", auth.Operator, s.calendar)
	app.Page("POST /calendar/week", auth.Supervisor, s.weekSave)
	app.Page("POST /calendar/holidays", auth.Supervisor, s.holidayAdd)
	app.Page("POST /holidays/{id}/delete", auth.Supervisor, s.holidayDelete)

	app.Page("GET /reports", auth.Operator, s.report)
	app.Page("GET /reports/export.csv", auth.Operator, s.reportExport)

	app.API("POST /api/v1/results", auth.Operator, s.apiResults)
	app.API("GET /api/v1/reps/{code}/bonus", auth.Operator, s.apiBonus)
	app.API("GET /api/v1/plans/{id}/payroll", auth.Supervisor, s.apiPayroll)
}

// dashboard shows the work to managers and analysts; a rep gets the own page.
func (s *server) dashboard(c *web.Ctx) error {
	if !c.User.Can(auth.Operator) {
		return s.my(c)
	}
	d, err := s.svc.Dashboard()
	if err != nil {
		return err
	}
	return c.Render("dashboard", "Dashboard", d)
}
