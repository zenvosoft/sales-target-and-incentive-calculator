# Sales Target and Incentive Calculator

Shows every sales rep the target, the progress and the bonus to expect, and turns the results of a period into
an approved list for payroll.

**Status:** compiled with Go 1.27.5 and checked on Windows on 22 December 2026 by an automated run through its
pages, forms and API with test data. The bonus calculation has unit tests whose expected amounts were worked out
by hand. It has not been used in production: compare it with your own plan for a period before you pay by it.

## Features

- **A page for each rep,** readable on a phone: achievement by measure, bonus so far, bonus expected at this pace,
  what is missing to the next step, how much that is per working day, and what the step is worth.
- **Try numbers:** the rep enters results for the end of the period and sees the bonus.
- **Plans** with weighted measures, steps, an optional gate, an optional cap, and pay that either jumps from step to
  step or grows evenly in between.
- **Measures** are added up (sales, new shops) or count with their latest value (share of shops reached).
- **Joining late or leaving early** reduces bonus and targets by working days, with your own week and holidays.
- **Targets and results as CSV files,** or results through the API. The same file can be sent twice.
- **Fixed numbers:** closing a plan keeps the calculation. If results change later, the plan says so.
- **Four eyes:** nobody approves a plan that they closed or an adjustment that they proposed.
- **Questions:** a rep asks on the page, and a plan cannot be approved while a question is open.
- **Cost in advance:** managers see the expected payout of the running plan, and a report by plan and team.
- **Copy a plan** to the next period, with targets raised by a percentage.
- **Personal data** of a rep who has left can be erased.

<!-- included -->
## Included in the application

- Setup page that creates the first administrator with a one-time code from the console
- Users with four roles, password change and an administrator page to manage them
- API tokens with their own role, which can be revoked at any time
- Audit trail of changes, with who, when and what
- Download of a backup of all records from the browser
- Pages that adapt to phones, tablets and wide screens, and a print layout
- One program file with all pages inside: no database server, no Node.js, no Docker, no third-party packages
<!-- /included -->

## Run

Needs Go 1.24 or later. There are no other dependencies.

    go run .

Open http://127.0.0.1:8136. On the first start, the console prints a setup code for creating the administrator.

| Variable | Default | Purpose |
| --- | --- | --- |
| `ADDR` | `127.0.0.1:8136` | Address to listen on. Use `0.0.0.0:8136` to reach it from other computers |
| `DATA_DIR` | `data` | Folder for the records |
| `TLS_CERT`, `TLS_KEY` | empty | Certificate files for HTTPS |
| `COOKIE_SECURE` | empty | Set to `true` behind an HTTPS proxy |

## Set up

1. Set working days and holidays under "Calendar".
2. Add measures and reps. For a rep who should see the own bonus, create a user with the role Sales rep and enter
   its username on the rep.
3. Add a plan with measures, weights and steps, import the targets, and start it.

Targets, with one column for each measure code of the plan:

    rep,bonus,SALES,SHOPS
    R100,1000,50000,90

Results:

    rep,measure,date,value,ref
    R100,SALES,2026-03-02,1840.50,INV-7001
    R100,SALES,2026-03-04,-120.00,RET-0099

Rep, measure, date and ref together name a result. Another value for the same key replaces the old one, so two
sales of one day need different references. One wrong line stops the whole file.

## Rules and formulas

- Achieved = result ÷ target, cut off after two decimals. 99.999% is 99.99%, not 100%.
- Bonus of a measure = bonus at target × weight × what the step pays, rounded to the cent.
- Steps: the highest step that was reached counts. With even growth, the pay between two steps is interpolated.
  Below the first step nothing is paid, and above the last step the pay stays.
- Bonus of the plan = sum of the measures, limited by the cap. If one measure is below its gate, it is 0.
- Part of a period: bonus and added-up targets × working days of the rep ÷ working days of the plan. Results
  outside of these days do not count. Targets for a level stay as they are.
- At this pace = result ÷ working days done × all working days. Days are done up to the last day for which any rep
  has a result of an added-up measure. A level is expected to stay where it is.
- Per day = what is missing to the next step ÷ working days left.
- Example: bonus 1,000, sales 70% and shops 30%, steps 80% pays 50%, 100% pays 100%, 120% pays 150%. Sales at 120%
  give 1,000 × 70% × 150% = 1,050, shops at 100% give 300. Together 1,350, and with a cap of 130% it is 1,300.

A running plan cannot change its measures, weights, steps or dates. Bonus and targets of a rep can change, and
the history keeps the old and new values.

<!-- pages -->
## Pages

| Page | Address | Lowest role |
|---|---|---|
| Dashboard | `/dashboard` | Sales analyst |
| My bonus | `/my` | Sales rep |
| Plans | `/plans` | Sales analyst |
| Results | `/results` | Sales analyst |
| Reps | `/reps` | Sales analyst |
| Measures | `/measures` | Sales analyst |
| Calendar | `/calendar` | Sales analyst |
| Report | `/reports` | Sales analyst |
| Users | `/admin/users` | Administrator |
| API tokens | `/admin/tokens` | Administrator |
| Audit trail | `/admin/audit` | Administrator |
| Download backup | `/admin/backup` | Administrator |
| Public start page | `/` | none |
| Health check | `/healthz` | none |
<!-- /pages -->

## Roles

| Role | Can do |
| --- | --- |
| Sales rep | See only the own plans, try numbers, ask questions |
| Sales analyst | See everything, enter reps, targets and results, answer questions, propose adjustments, close plans |
| Sales manager | Also set up measures, calendar and plans, approve plans and adjustments, mark plans as paid |
| Administrator | Also erase personal data, users, API tokens and backups |

## API

An administrator creates tokens under "API tokens". Results and bonus need the role Sales analyst, payroll needs
Sales manager.

    curl -X POST http://127.0.0.1:8136/api/v1/results -H "Authorization: Bearer TOKEN" \
      -d '{"results":[{"rep":"R100","measure":"SALES","date":"2026-03-02","ref":"INV-7001","value":1840.5}]}'

    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8136/api/v1/reps/R100/bonus
    curl -H "Authorization: Bearer TOKEN" http://127.0.0.1:8136/api/v1/plans/1/payroll

Sending results again changes nothing. The payroll list is available after the approval. A refused request
answers 422 with an `error` text.

<!-- endpoints -->
### All API endpoints

| Method | Address | Lowest role |
|---|---|---|
| POST | `/api/v1/results` | Sales analyst |
| GET | `/api/v1/reps/{code}/bonus` | Sales analyst |
| GET | `/api/v1/plans/{id}/payroll` | Sales manager |
<!-- /endpoints -->

## Limits

- It pays nobody. Payroll gets a CSV file or reads the API. Taxes and social security are not calculated.
- Bonus plans can be part of the employment contract, and some countries require an agreement with employee
  representatives or limit the comparison of people. The application does not check this; ask a lawyer.
- The forecast is a straight line. Seasons, weekdays with more sales, or a large order at the end are not known to it.
- A higher result is always better. There are no plans for teams, no split of one sale between reps, and no bonus
  for managers from the results of their team.
- A plan has one set of steps for all its measures.
- An amount to pay back is not possible: an adjustment cannot take a payout below zero. Use the next plan.
- No emails are sent.
- After an erasure, results and amounts stay under the code of the rep, and so does the data in older backups.
- One currency for the bonus, and one server process per data folder. The records are held in memory, which suits
  some hundred reps with daily results.

<!-- zenvosoft -->
## Data and security

- Data is stored in the data folder. Every change is written to disk before it is confirmed, and replayed after a crash.
- Passwords are stored as salted PBKDF2-SHA256 hashes with 600,000 rounds. API tokens are stored as hashes only.
- Sign-in is blocked for a few minutes after repeated wrong passwords, and sessions end after 12 hours.
- Forms are protected against cross-site requests, and pages are sent with a content security policy.
- The server listens on this computer only until you change `ADDR`. Turn on HTTPS before you use it over a network.
- To restore the records, save the backup as `snapshot.json` in an empty data folder and start the application. Files that the application keeps outside its records, where it has any, must be copied separately.

## Project layout

    main.go                 settings and start
    internal/domain/        records, business rules and calculations
    internal/handlers/      pages, forms, CSV exports and JSON API
    internal/platform/      storage, sign-in, audit trail and web server
    ui/templates/           HTML pages
    ui/static/              styles

Build one program file with `go build -trimpath -o bin/ .`

## About Zenvosoft

[Zenvosoft](https://www.zenvosoft.com) provides engineering and technology services for small and medium
businesses, with 20+ years of experience in software, automation and IT projects. We start with the work
your team does today, agree on a measurable result, and hand over code and documentation your team can maintain.

**What we do**

- [AI engineering](https://www.zenvosoft.com/services/ai-solutions)
- [Factory automation](https://www.zenvosoft.com/services/factory-automation)
- [Custom software](https://www.zenvosoft.com/services/custom-software-development)
- [Business automation](https://www.zenvosoft.com/services/business-process-automation)
- [Cloud and DevOps](https://www.zenvosoft.com/services/cloud-devops)
- [Data and analytics](https://www.zenvosoft.com/services/data-engineering-analytics)
- [Managed IT and security](https://www.zenvosoft.com/services/managed-it-cybersecurity)
- [Digital platforms](https://www.zenvosoft.com/services/commerce-digital-platforms)
- [SEO, technical SEO and AEO](https://www.zenvosoft.com/services/seo-technical-seo-aeo)

## Contact

Do you want this application adapted to your site, connected to your machines or ERP, or installed for you?

- Contact page: https://www.zenvosoft.com/contact
- Email: [hello@zenvosoft.com](mailto:hello@zenvosoft.com)
- Website: https://www.zenvosoft.com

## Contributors

Designed, written and maintained by **Zenvosoft**.

Copyright 2026 Zenvosoft.
<!-- /zenvosoft -->
