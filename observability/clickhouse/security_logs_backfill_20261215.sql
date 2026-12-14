-- One-off backfill (2026-12-15): copies security-relevant lines written before
-- the "security_event" attribute existed from default.otel_logs into
-- default.security_logs. Older lines have no client address or user agent.
-- Already applied; running it again would insert duplicates.
INSERT INTO default.security_logs
    (EventTime, EventType, Outcome, ServiceName, HostName, ClientIP, RemoteAddr,
     Method, Path, UserAgent, Referer, HttpStatus, Message, Loc, Attributes, IngestTime)
SELECT
    coalesce(parseDateTime64BestEffortOrNull(LogAttributes['time'], 6), toDateTime64(Timestamp, 6)),
    multiIf(LogAttributes['msg'] LIKE '%Rejected non-GET%', 'request.method_rejected', 'auth.unauthenticated'),
    'denied',
    ServiceName,
    'backfill',
    LogAttributes['real_ip'],
    LogAttributes['remote_addr'],
    LogAttributes['method'],
    LogAttributes['path'],
    LogAttributes['user_agent'],
    LogAttributes['referer'],
    multiIf(LogAttributes['msg'] LIKE '%Rejected non-GET%', 405, 0),
    LogAttributes['msg'],
    'backfill-20261215',
    LogAttributes,
    Timestamp
FROM default.otel_logs
WHERE LogAttributes['security_event'] = ''
  AND (LogAttributes['msg'] LIKE '%Not logged in. Redirect to%'
       OR LogAttributes['msg'] LIKE '%Rejected non-GET request to a frontend path%');
