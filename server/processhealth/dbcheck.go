package processhealth

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/lib/pq"
)

// Why a database ping failed. Each cause has a fixed, credential-safe description.
const (
	DBCausePoolExhausted      = "pool_exhausted"       // every connection of this process's pool is in use
	DBCauseStartingUp         = "starting_up"          // the server is starting, recovering or shutting down
	DBCauseTooManyConnections = "too_many_connections" // the server refused: its connection limit is reached
	DBCauseUnreachable        = "unreachable"          // connection refused, reset, closed or timed out
	DBCauseCredentials        = "credentials_rejected"
	DBCauseUnknown            = "unknown"
)

var dbCauseMessage = map[string]string{
	DBCausePoolExhausted:      "The database is running but every connection in this process's pool is busy; waiting for one to free up",
	DBCauseStartingUp:         "The database server is starting up, recovering or shutting down; waiting for it to return",
	DBCauseTooManyConnections: "The database server refused the connection because its connection limit is reached; waiting for connections to free up",
	DBCauseUnreachable:        "The database server could not be reached; waiting for it to return",
	DBCauseCredentials:        "The database rejected this service's credentials or database name; operator action required",
	DBCauseUnknown:            "Document processor cannot access its database for an unrecognised reason",
}

// ClassifyDatabaseError says why a ping failed and whether the condition passes by itself.
// stats is the pool's state at the time of the failure: a ping that timed out while every
// connection was in use means a busy pool, not a database problem. An unrecognised error is
// not temporary, so it keeps the old behavior of asking for a restart.
func ClassifyDatabaseError(err error, stats sql.DBStats) (cause string, temporary bool) {
	var pqErr *pq.Error
	if errors.As(err, &pqErr) {
		code := string(pqErr.Code)
		switch {
		case strings.HasPrefix(code, "28") || code == "3D000" || code == "42501":
			return DBCauseCredentials, false
		case code == "53300":
			return DBCauseTooManyConnections, true
		case code == "57P01" || code == "57P02" || code == "57P03":
			return DBCauseStartingUp, true
		case strings.HasPrefix(code, "08"):
			return DBCauseUnreachable, true
		}
		return DBCauseUnknown, false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		if stats.MaxOpenConnections > 0 && stats.InUse >= stats.MaxOpenConnections {
			return DBCausePoolExhausted, true
		}
		return DBCauseUnreachable, true
	}
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET) ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, driver.ErrBadConn) {
		return DBCauseUnreachable, true
	}
	return DBCauseUnknown, false
}

// DBOutage describes one stretch during which the database check failed.
type DBOutage struct {
	Cause     string
	Temporary bool
	Since     time.Time
	Pool      sql.DBStats
}

// DBCheck is the functional database check of a service. Compared with a bare ping it
//   - names the cause of a failure,
//   - asks for no restart while a temporary condition is passing (a restart cancels the
//     work in flight and cannot fix a busy pool or a database that is starting), and asks for
//     one only if it lasts RestartAfter or has no recognised cause,
//   - reports the start and the end of each outage once, through OnUnavailable and OnRecovered.
type DBCheck struct {
	DB           *sql.DB
	Resource     string        // for example "project database"
	RestartAfter time.Duration // a temporary outage this long asks for a restart; default 5 minutes
	// OnUnavailable runs once when an outage starts; OnRecovered once when it ends, with
	// the outage as first observed and its length. Both may be nil.
	OnUnavailable func(DBOutage)
	OnRecovered   func(o DBOutage, lasted time.Duration)

	Now func() time.Time

	mu     sync.Mutex
	outage *DBOutage
}

func (c *DBCheck) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Check is a processhealth GoCheck function.
func (c *DBCheck) Check(ctx context.Context) *Issue {
	resource := c.Resource
	if resource == "" {
		resource = "project database"
	}
	if c.DB == nil {
		return &Issue{Reason: "database_unavailable", Resource: resource, Message: "The database handle was never created", Recovery: Restart}
	}
	err := c.DB.PingContext(ctx)
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	if err == nil {
		if c.outage != nil {
			o := *c.outage
			c.outage = nil
			if c.OnRecovered != nil {
				c.OnRecovered(o, now.Sub(o.Since))
			}
		}
		return nil
	}
	stats := c.DB.Stats()
	cause, temporary := ClassifyDatabaseError(err, stats)
	if c.outage == nil {
		c.outage = &DBOutage{Cause: cause, Temporary: temporary, Since: now, Pool: stats}
		if c.OnUnavailable != nil {
			c.OnUnavailable(*c.outage)
		}
	}
	issue := &Issue{Reason: "database_unavailable", Resource: resource, Message: dbCauseMessage[cause]}
	switch {
	case cause == DBCauseCredentials:
		issue.Recovery = OperatorAction
	case !temporary:
		issue.Recovery = Restart
	case now.Sub(c.outage.Since) >= c.restartAfter():
		issue.Recovery = Restart
		issue.Message += "; it has lasted too long, so a restart is requested"
	default:
		issue.Recovery = None
	}
	return issue
}

func (c *DBCheck) restartAfter() time.Duration {
	if c.RestartAfter > 0 {
		return c.RestartAfter
	}
	return 5 * time.Minute
}
