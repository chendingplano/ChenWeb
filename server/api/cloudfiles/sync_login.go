package cloudfiles

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Signing a device in from a terminal with email and password, and a device removing itself
// (openspec cloud-file-driver, file-sync-devices). The password is checked by the identity
// service through Service.PasswordCheck and is never stored or logged.

const (
	signInMaxFails   = 5
	signInFailWindow = 15 * time.Minute
	maxIdentifier    = 320
	maxPassword      = 1024
)

// failLimiter counts failed password sign-ins per key (an email or a client address) over the
// last signInFailWindow. It is kept in memory: a restart forgets the counts.
type failLimiter struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

func (l *failLimiter) recent(key string, now time.Time) []time.Time {
	kept := l.fails[key][:0]
	for _, t := range l.fails[key] {
		if now.Sub(t) < signInFailWindow {
			kept = append(kept, t)
		}
	}
	if len(kept) == 0 {
		delete(l.fails, key)
		return nil
	}
	l.fails[key] = kept
	return kept
}

// blocked reports whether any key has reached the limit, and how long until the oldest counted
// failure leaves the window.
func (l *failLimiter) blocked(now time.Time, keys ...string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fails == nil {
		return false, 0
	}
	for _, k := range keys {
		if r := l.recent(k, now); len(r) >= signInMaxFails {
			return true, signInFailWindow - now.Sub(r[0])
		}
	}
	return false, 0
}

func (l *failLimiter) fail(now time.Time, keys ...string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.fails == nil {
		l.fails = map[string][]time.Time{}
	}
	for _, k := range keys {
		l.fails[k] = append(l.recent(k, now), now)
	}
}

func (l *failLimiter) clear(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, key)
}

// PasswordSignIn checks an email and password with the identity service and, when they are
// right, makes a device for that user. Every failure gets the same answer, so it tells nobody
// which accounts exist. Five failures for an email or from an address within 15 minutes block
// further tries without asking the identity service.
func (s *Service) PasswordSignIn(ctx context.Context, identifier, password, name, osName, clientIP string) (*NewDevice, *apiError) {
	if err := s.syncReady(); err != nil {
		return nil, err
	}
	if s.PasswordCheck == nil {
		return nil, fail(http.StatusServiceUnavailable, "password_sign_in_off", "Signing in with a password is not available on this server; use the sign-in code", "MID-20261207-88")
	}
	name, osName, nerr := deviceNaming(name, osName)
	if nerr != nil {
		return nil, nerr
	}
	identifier = strings.TrimSpace(identifier)
	idKey, ipKey := "id:"+strings.ToLower(identifier), "ip:"+clientIP
	now := s.now()
	if blocked, wait := s.signInFails.blocked(now, idKey, ipKey); blocked {
		minutes := int(wait/time.Minute) + 1
		if s.Logger != nil {
			s.Logger.Warn("password sign-in blocked after repeated failures", "ip", clientIP, "loc", "MID-20261207-00")
		}
		return nil, fail(http.StatusTooManyRequests, "sign_in_throttled",
			"Too many failed sign-ins; try again in "+strconv.Itoa(minutes)+" minutes", "MID-20261207-03", "minutes", strconv.Itoa(minutes))
	}
	refused := fail(http.StatusUnauthorized, "sign_in_refused",
		"The email or password is wrong. Accounts that sign in with Google or a phone code use semos-sync login --code", "MID-20261207-06")
	if identifier == "" || password == "" || utf8.RuneCountInString(identifier) > maxIdentifier || len(password) > maxPassword {
		s.signInFails.fail(now, idKey, ipKey)
		s.deviceRefused(ctx, "", 0, "password sign-in: email or password missing or too long")
		return nil, refused
	}
	userID, ok, err := s.PasswordCheck(ctx, identifier, password)
	if err != nil {
		s.syncLogError("password not checked", "MID-20261207-14", "error", err)
		return nil, fail(http.StatusBadGateway, "sign_in_unavailable", "The password could not be checked now; try again later", "MID-20261207-15")
	}
	if !ok || userID == "" {
		s.signInFails.fail(now, idKey, ipKey)
		s.deviceRefused(ctx, "", 0, "password sign-in: email or password wrong")
		return nil, refused
	}
	s.signInFails.clear(idKey)
	return s.issueDevice(ctx, userID, name, osName)
}
