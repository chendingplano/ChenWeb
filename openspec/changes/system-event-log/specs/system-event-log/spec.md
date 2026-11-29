## ADDED Requirements

### Requirement: System events are recorded in one table

The system SHALL record each system-level event as a row in `kb.system_events` with its time, category, type, severity, service, host, process ID, build number, message and details.

#### Scenario: A service starts or stops
- **WHEN** `chenweb`, `doc-service`, `doc-processor` or `parser-result-converter` has its database, or receives a stop signal
- **THEN** a `process_started` or `process_stopping` event names the service and, for a stop, the signal

#### Scenario: A record cannot be written
- **WHEN** the database refuses the write
- **THEN** the failure is logged and the caller continues; recording never stops the work it describes

### Requirement: Restarts requested by the process monitor are recorded with their reason

#### Scenario: The monitor restarts a service
- **WHEN** the process monitor asks systemd to restart a service
- **THEN** it appends a record with the service, unit, reason, message and whether systemd accepted it
- **AND** the web application copies it into `kb.system_events` as `restart_requested`, or `restart_failed` if systemd refused
- **AND** reading the same file again adds no second row

### Requirement: Deployments are bracketed in the log

#### Scenario: A deployment runs
- **WHEN** `deploy-runner` claims a deployment
- **THEN** a `deploying-in-progress` event is written before the deployment script runs
- **AND** a `deploy-finished` event with the status is written when it ends, whether it succeeded or failed, including when the runner itself fails part-way

### Requirement: Database outages are recorded with a cause

#### Scenario: The database check fails
- **WHEN** a service's database check fails
- **THEN** one `database_unavailable` event records the cause and the pool's state (open, in use, idle, limit, waits)
- **AND** one `database_recovered` event records how long the outage lasted when the check passes again
- **AND** if the database refused the first write, the outage is written again at recovery, dated to its start

### Requirement: A passing database condition does not restart the service

#### Scenario: Every pool connection is busy
- **WHEN** the check times out while all connections of the pool are in use, or the server is starting, or the server's connection limit is reached, or the server cannot be reached
- **THEN** the service reports `degraded` with recovery `none` and the monitor raises an alarm without restarting it

#### Scenario: The condition does not pass
- **WHEN** a temporary condition lasts five minutes
- **THEN** the service asks for a restart

#### Scenario: Credentials are rejected or the cause is unknown
- **WHEN** the database rejects the credentials or database name
- **THEN** the service asks for operator action, not a restart
- **WHEN** the cause is not recognised
- **THEN** the service asks for a restart, as before

### Requirement: System events can be read on a page

#### Scenario: An administrator opens System Admin > Logs > System Logs
- **WHEN** an administrator opens the page
- **THEN** it lists events newest first, and can be filtered by category, event, service, severity, message text and date, and paged
- **AND** a row can be opened to show its host, process ID, build and details

#### Scenario: Anyone else asks for the list
- **WHEN** the caller is not signed in, or is not an administrator
- **THEN** the API answers 401 or 403 with a message that ends in its MID tag
