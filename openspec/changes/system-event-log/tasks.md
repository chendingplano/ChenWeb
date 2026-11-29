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

## 4. Not done

- [ ] 4.1 Deploy; production `config.toml` is maintained by hand on the machine and must be edited there
- [ ] 4.2 Check PostgreSQL's server limit against four processes at 30 connections each
- [ ] 4.3 A screen to read `kb.system_events` (query it with SQL for now)
- [ ] 4.4 `deploy-runner` build kind and `docsync-import`, `doc-recovery` services record nothing yet
- [ ] 4.5 Register `sysevents` in the reusable module catalogue
