-- Security log table for ChenWeb, in the telemetry ClickHouse server.
--
-- How rows arrive: the Go server logs each security event as a normal JSON log
-- line with the attribute "security_event" (package
-- github.com/chendingplano/shared/go/api/securitylog). The OpenTelemetry
-- collector ships the log file into default.otel_logs (kept 30 days). The
-- materialized view below copies every line that has "security_event" into
-- default.security_logs (kept 365 days) with typed columns.
--
-- Event types: auth.unauthenticated, auth.forbidden, auth.login_succeeded,
-- auth.login_failed, auth.logout, request.method_rejected, request.rate_limited.
--
-- Idempotent: safe to run again. Apply on the ClickHouse server with
--   clickhouse client --multiquery < security_logs.sql
-- Changing the view's SELECT later: DROP VIEW default.security_logs_mv, then
-- run this file again (the table and its data are kept).

CREATE TABLE IF NOT EXISTS default.security_logs
(
    EventTime     DateTime64(6) CODEC(Delta(8), ZSTD(1)),
    EventType     LowCardinality(String),
    Outcome       LowCardinality(String),
    ServiceName   LowCardinality(String),
    HostName      LowCardinality(String),
    ClientIP      String,
    RemoteAddr    String,
    ForwardedFor  String,
    Method        LowCardinality(String),
    Path          String,
    Query         String,
    RequestHost   String,
    UserAgent     String,
    Referer       String,
    Origin        String,
    HttpStatus    UInt16,
    UserID        String,
    Identifier    String,
    LoginMethod   LowCardinality(String),
    FailureReason String,
    Message       String,
    Loc           String,
    Attributes    Map(LowCardinality(String), String) CODEC(ZSTD(1)),
    IngestTime    DateTime64(9),
    INDEX idx_client_ip ClientIP TYPE bloom_filter(0.01) GRANULARITY 1,
    INDEX idx_path Path TYPE tokenbf_v1(32768, 3, 0) GRANULARITY 1
)
ENGINE = MergeTree
PARTITION BY toYYYYMM(EventTime)
ORDER BY (EventType, EventTime)
TTL toDateTime(EventTime) + INTERVAL 365 DAY
SETTINGS ttl_only_drop_parts = 1;

CREATE MATERIALIZED VIEW IF NOT EXISTS default.security_logs_mv
TO default.security_logs
AS SELECT
    coalesce(parseDateTime64BestEffortOrNull(LogAttributes['time'], 6), toDateTime64(Timestamp, 6)) AS EventTime,
    LogAttributes['security_event']                    AS EventType,
    LogAttributes['security_outcome']                  AS Outcome,
    ServiceName                                        AS ServiceName,
    LogAttributes['host_name']                         AS HostName,
    LogAttributes['client_ip']                         AS ClientIP,
    LogAttributes['remote_addr']                       AS RemoteAddr,
    LogAttributes['forwarded_for']                     AS ForwardedFor,
    LogAttributes['method']                            AS Method,
    LogAttributes['path']                              AS Path,
    LogAttributes['query']                             AS Query,
    LogAttributes['request_host']                      AS RequestHost,
    LogAttributes['user_agent']                        AS UserAgent,
    LogAttributes['referer']                           AS Referer,
    LogAttributes['origin']                            AS Origin,
    toUInt16OrZero(LogAttributes['http_status'])       AS HttpStatus,
    LogAttributes['user_id']                           AS UserID,
    LogAttributes['identifier']                        AS Identifier,
    LogAttributes['login_method']                      AS LoginMethod,
    LogAttributes['failure_reason']                    AS FailureReason,
    LogAttributes['msg']                               AS Message,
    LogAttributes['loc']                               AS Loc,
    LogAttributes                                      AS Attributes,
    Timestamp                                          AS IngestTime
FROM default.otel_logs
WHERE LogAttributes['security_event'] != '';
