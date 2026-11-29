## 1. Table and recording

- [x] 1.1 Migration `kb.system_events`
- [x] 1.2 `sysevents` package (record, best effort, start/stop, outage callbacks, deployment events) with tests
- [x] 1.3 Start and stop events in `chenweb`, `doc-service`, `doc-processor`, `parser-result-converter`

## 2. Restarts and deployments

- [x] 2.1 Process monitor records each restart; bridge copies them into the table, idempotently
- [x] 2.2 `deploy-runner` writes `deploying-in-progress` and `deploy-finished`

## 3. Database outages

- [x] 3.1 `DBCheck`: cause classification, no restart for passing causes, restart after five minutes
- [x] 3.2 Use it in the four services; record outages and recoveries
- [x] 3.3 Pool limit 30 in `config.toml`

## 4. Viewer and catalogue

- [x] 4.1 `GET /system-admin/system-events` and `/filter-options`, admin only, with tests
- [x] 4.2 System Admin > Logs > System Logs page (filters, detail, paging; English and Chinese; retained across navigation)
- [x] 4.3 Registered as reusable module `20261129-01`; module `20261116-01` updated to 2.1.0

## 5. Not done

- [ ] 5.1 Deploy; production `config.toml` is maintained by hand on the machine and must be edited there
- [ ] 5.2 Check PostgreSQL's server limit against four processes at 30 connections each
- [ ] 5.3 `deploy-runner` build kind and `docsync-import`, `doc-recovery` services record nothing yet
