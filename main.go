// Command sales-target-and-incentive-calculator shows sales reps how far they
// are, what bonus to expect, and turns the results into a payroll list.
package main

import (
	"log"

	"zenvosoft.com/sales-target-and-incentive-calculator/internal/domain"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/handlers"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/auth"
	"zenvosoft.com/sales-target-and-incentive-calculator/internal/platform/web"
	"zenvosoft.com/sales-target-and-incentive-calculator/ui"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	app, err := web.New(web.Config{
		Name:      "Sales Bonus",
		Tagline:   "Every rep sees the target, the progress and the bonus to expect.",
		Accent:    "#4b3f9e",
		Port:      8136,
		RoleNames: map[string]string{auth.Viewer: "Sales rep", auth.Operator: "Sales analyst", auth.Supervisor: "Sales manager"},
		Nav: []web.NavItem{
			{Label: "Dashboard", Path: "/dashboard", Role: auth.Operator},
			{Label: "My bonus", Path: "/my", Role: auth.Viewer},
			{Label: "Plans", Path: "/plans", Role: auth.Operator},
			{Label: "Results", Path: "/results", Role: auth.Operator},
			{Label: "Reps", Path: "/reps", Role: auth.Operator},
			{Label: "Measures", Path: "/measures", Role: auth.Operator},
			{Label: "Calendar", Path: "/calendar", Role: auth.Operator},
			{Label: "Report", Path: "/reports", Role: auth.Operator},
		},
		Templates: ui.Templates,
		Static:    ui.Static,
	})
	if err != nil {
		return err
	}
	handlers.Register(app, domain.New(app.DB, app.Audit))
	return app.Run()
}
