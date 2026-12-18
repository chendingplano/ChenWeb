package harnessspending

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"time"

	"github.com/chendingplano/deepdoc/server/api/harnessfrontend"
	"github.com/chendingplano/shared/go/api/ApiTypes"
)

// The two rolling windows.
const (
	FiveHours = 5 * time.Hour
	Week      = 7 * 24 * time.Hour
)

// Codes of a turn stopped by a limit.
const (
	CodeSharedFiveHour = "spending_limit_shared_5h"
	CodeSharedWeekly   = "spending_limit_shared_week"
	CodeOwnFiveHour    = "spending_limit_own_5h"
	CodeOwnWeekly      = "spending_limit_own_week"
)

// ErrBadLimit is a limit that is negative, not a number, or absurdly large.
var ErrBadLimit = errors.New("a limit must be a dollar amount from 0 to 10,000,000")

// ErrUnknownAssistant is an assistant name not configured for own-account limits.
var ErrUnknownAssistant = errors.New("unknown assistant")

// Service records turns and checks limits.
type Service struct {
	Store      Store
	Prices     *PriceTable
	Logger     ApiTypes.JimoLogger
	Now        func() time.Time
	Assistants []string
}

// NewService makes a service; now may be nil for the clock.
func NewService(store Store, prices *PriceTable, logger ApiTypes.JimoLogger) *Service {
	return &Service{Store: store, Prices: prices, Logger: logger, Now: time.Now}
}

// WithAssistants sets the ordered list of assistants that have per-account own limits.
func (s *Service) WithAssistants(assistants []string) *Service {
	s.Assistants = append([]string(nil), assistants...)
	return s
}

var _ harnessfrontend.SpendGuard = (*Service)(nil)

// Record stores a finished turn with its cost. A failure is logged and never reaches the user: the
// turn has already happened.
func (s *Service) Record(ctx context.Context, r harnessfrontend.SpendRecord) {
	usage := Usage{Input: r.Input, Output: r.Output, CacheRead: r.CacheRead, CacheWrite: r.CacheWrite}
	cost, source := 0.0, SourceSubscription
	if r.AccountMode != ModeOwn || r.CredentialKind != KindSubscription {
		cost, source = s.Prices.Cost(r.Assistant, r.Model, usage, r.ReportedCostUSD)
	}
	if source == SourceUnpriced && s.Prices.firstWarning(r.Assistant, r.Model) {
		s.Logger.Warn("assistant turn has no configured price; recorded as unpriced with cost 0: add it in Price Management (MID-20261217-56)",
			"loc", "MID-20261217-56", "assistant", r.Assistant, "model", r.Model)
	}
	err := s.Store.RecordTurn(ctx, Turn{User: r.User, Assistant: r.Assistant, Model: r.Model, SessionID: r.SessionID, Status: r.Status,
		AccountMode: r.AccountMode, CredentialKind: r.CredentialKind, Usage: usage, CostUSD: cost, CostSource: source, EndedAt: s.Now()})
	if err != nil {
		s.Logger.Error("assistant turn not recorded", "loc", "MID-20261201-59", "user", r.User, "assistant", r.Assistant, "error", err.Error())
	}
}

// scopeOf is the limit scope that applies to an account mode.
func scopeOf(mode string) string {
	if mode == ModeSystem {
		return ScopeShared
	}
	return ScopeOwn
}

// Effective is the limits that apply to a user in a scope: the shared key's override, else its
// default; or the user's own limit for an assistant.
func (s *Service) Effective(ctx context.Context, user, scope, assistant string) (Limit, error) {
	stored, err := s.Store.Limit(ctx, user, scope, assistant)
	if err != nil {
		return Limit{}, err
	}
	var out Limit
	if stored != nil {
		out = *stored
	}
	if scope != ScopeShared {
		return out, nil
	}
	def, err := s.Store.Default(ctx)
	if err != nil || def == nil {
		return out, err
	}
	if out.FiveHourUSD == nil {
		out.FiveHourUSD = def.FiveHourUSD
	}
	if out.WeeklyUSD == nil {
		out.WeeklyUSD = def.WeeklyUSD
	}
	return out, nil
}

// Window is spending in one rolling window against its limit.
type Window struct {
	UsedUSD  float64
	LimitUSD *float64
	// ResumeAt is when enough earlier spend has left the window for a turn to run again; set only
	// when the limit is reached.
	ResumeAt *time.Time
}

func (w Window) reached() bool { return w.LimitUSD != nil && w.UsedUSD >= *w.LimitUSD-1e-9 }

func sumSince(rows []SpendRow, since time.Time) (total float64, unpriced int) {
	for _, r := range rows {
		if !r.At.Before(since) {
			total += r.CostUSD
			if r.Unpriced {
				unpriced++
			}
		}
	}
	return
}

// window works out one window from the rows of the last week.
func window(rows []SpendRow, now time.Time, span time.Duration, limit *float64) Window {
	since := now.Add(-span)
	used, _ := sumSince(rows, since)
	w := Window{UsedUSD: used, LimitUSD: limit}
	if !w.reached() {
		return w
	}
	// The turn can run again when the total of what remains in the window drops below the limit.
	remaining := used
	for _, r := range rows {
		if r.At.Before(since) {
			continue
		}
		remaining -= r.CostUSD
		if remaining < *limit-1e-9 {
			at := r.At.Add(span)
			w.ResumeAt = &at
			break
		}
	}
	return w
}

// Check stops a turn whose account has a reached limit. Own-account subscriptions use the
// provider's own limits and are never stopped here; own-account API keys are checked per assistant.
func (s *Service) Check(ctx context.Context, user, mode, kind, assistant string) (*harnessfrontend.SpendStop, error) {
	if mode == ModeOwn && kind == KindSubscription {
		return nil, nil
	}
	scope := scopeOf(mode)
	limitAssistant := ""
	if scope == ScopeOwn {
		limitAssistant = assistant
	}
	limit, err := s.Effective(ctx, user, scope, limitAssistant)
	if err != nil {
		return nil, err
	}
	if limit.FiveHourUSD == nil && limit.WeeklyUSD == nil {
		return nil, nil
	}
	now := s.Now()
	rows, err := s.Store.Rows(ctx, user, scopeMode(scope), limitAssistant, now.Add(-Week))
	if err != nil {
		return nil, err
	}
	for _, c := range []struct {
		span  time.Duration
		limit *float64
		label string
		code  string
	}{
		{FiveHours, limit.FiveHourUSD, "5-hour", pick(scope, CodeSharedFiveHour, CodeOwnFiveHour)},
		{Week, limit.WeeklyUSD, "weekly", pick(scope, CodeSharedWeekly, CodeOwnWeekly)},
	} {
		w := window(rows, now, c.span, c.limit)
		if !w.reached() {
			continue
		}
		who := "shared-key"
		if scope == ScopeOwn {
			if assistant != "" {
				who = fmt.Sprintf("own-account (%s)", assistant)
			} else {
				who = "own-account"
			}
		}
		span := "5 hours"
		if c.span == Week {
			span = "7 days"
		}
		resume := ""
		if w.ResumeAt != nil {
			resume = fmt.Sprintf(" A turn can run again at %s UTC, when earlier spend has aged out.", w.ResumeAt.UTC().Format("2006-01-02 15:04"))
		}
		return &harnessfrontend.SpendStop{Code: c.code, Message: fmt.Sprintf(
			"Your %s %s spending limit is reached: $%.2f of $%.2f used in the last %s.%s The message was not sent on another account (MID-20261201-87)",
			who, c.label, w.UsedUSD, *c.limit, span, resume)}, nil
	}
	return nil, nil
}

func pick(scope, shared, own string) string {
	if scope == ScopeShared {
		return shared
	}
	return own
}

// scopeMode is the account mode whose turns a scope counts.
func scopeMode(scope string) string {
	if scope == ScopeShared {
		return ModeSystem
	}
	return ModeOwn
}

// Spending is what a user sees: the shared key's windows and each own account's windows.
type Spending struct {
	Shared      ScopeSpending       `json:"shared"`
	OwnAccounts []AssistantSpending `json:"own_accounts"`
	Unpriced    int                 `json:"unpriced_turns"`
}

// AssistantSpending is spending against the limits of one own assistant account.
type AssistantSpending struct {
	Assistant string     `json:"assistant"`
	FiveHour  WindowView `json:"five_hour"`
	Weekly    WindowView `json:"weekly"`
	Editable  bool       `json:"editable"`
}

// ScopeSpending is spending against the limits of one scope.
type ScopeSpending struct {
	FiveHour WindowView `json:"five_hour"`
	Weekly   WindowView `json:"weekly"`
	// Editable says whether the user may change this scope's limits.
	Editable bool `json:"editable"`
}

// WindowView is a Window as JSON.
type WindowView struct {
	UsedUSD  float64    `json:"used_usd"`
	LimitUSD *float64   `json:"limit_usd"`
	ResumeAt *time.Time `json:"resume_at,omitempty"`
}

func view(w Window) WindowView {
	return WindowView{UsedUSD: round2(w.UsedUSD), LimitUSD: w.LimitUSD, ResumeAt: w.ResumeAt}
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }

// SpendingOf is a user's spending on the shared key and on each own assistant account.
func (s *Service) SpendingOf(ctx context.Context, user string) (Spending, error) {
	now := s.Now()
	var out Spending
	sharedLimit, err := s.Effective(ctx, user, ScopeShared, "")
	if err != nil {
		return out, err
	}
	sharedRows, err := s.Store.Rows(ctx, user, ModeSystem, "", now.Add(-Week))
	if err != nil {
		return out, err
	}
	_, sharedUnpriced := sumSince(sharedRows, now.Add(-Week))
	out.Unpriced += sharedUnpriced
	out.Shared = ScopeSpending{
		FiveHour: view(window(sharedRows, now, FiveHours, sharedLimit.FiveHourUSD)),
		Weekly:   view(window(sharedRows, now, Week, sharedLimit.WeeklyUSD)),
		Editable: false,
	}
	out.OwnAccounts = make([]AssistantSpending, 0, len(s.Assistants))
	for _, assistant := range s.Assistants {
		limit, err := s.Effective(ctx, user, ScopeOwn, assistant)
		if err != nil {
			return out, err
		}
		rows, err := s.Store.Rows(ctx, user, ModeOwn, assistant, now.Add(-Week))
		if err != nil {
			return out, err
		}
		_, unpriced := sumSince(rows, now.Add(-Week))
		out.Unpriced += unpriced
		out.OwnAccounts = append(out.OwnAccounts, AssistantSpending{
			Assistant: assistant,
			FiveHour:  view(window(rows, now, FiveHours, limit.FiveHourUSD)),
			Weekly:    view(window(rows, now, Week, limit.WeeklyUSD)),
			Editable:  true,
		})
	}
	return out, nil
}

// validLimit checks one dollar amount; nil is valid (no value).
func validLimit(v *float64) error {
	if v == nil {
		return nil
	}
	if math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0 || *v > 1e7 {
		return ErrBadLimit
	}
	return nil
}

func rounded(l Limit) Limit {
	if l.FiveHourUSD != nil {
		v := round2(*l.FiveHourUSD)
		l.FiveHourUSD = &v
	}
	if l.WeeklyUSD != nil {
		v := round2(*l.WeeklyUSD)
		l.WeeklyUSD = &v
	}
	return l
}

// SetOwnLimit sets a user's own limits for one assistant; both nil clears them.
func (s *Service) SetOwnLimit(ctx context.Context, user, assistant string, l Limit) error {
	if assistant == "" || (len(s.Assistants) > 0 && !slices.Contains(s.Assistants, assistant)) {
		return ErrUnknownAssistant
	}
	if err := errors.Join(validLimit(l.FiveHourUSD), validLimit(l.WeeklyUSD)); err != nil {
		return ErrBadLimit
	}
	if l.FiveHourUSD == nil && l.WeeklyUSD == nil {
		return s.Store.DeleteLimit(ctx, user, ScopeOwn, assistant)
	}
	return s.Store.SetLimit(ctx, user, ScopeOwn, assistant, rounded(l), user)
}

// SetSharedOverride sets an administrator's override of the shared key's limits for a user; both nil
// removes the override so that the default applies.
func (s *Service) SetSharedOverride(ctx context.Context, user string, l Limit, by string) error {
	if err := errors.Join(validLimit(l.FiveHourUSD), validLimit(l.WeeklyUSD)); err != nil {
		return ErrBadLimit
	}
	if l.FiveHourUSD == nil && l.WeeklyUSD == nil {
		return s.Store.DeleteLimit(ctx, user, ScopeShared, "")
	}
	return s.Store.SetLimit(ctx, user, ScopeShared, "", rounded(l), by)
}

// SetDefault sets the shared key's default limits.
func (s *Service) SetDefault(ctx context.Context, l Limit, by string) error {
	if err := errors.Join(validLimit(l.FiveHourUSD), validLimit(l.WeeklyUSD)); err != nil {
		return ErrBadLimit
	}
	return s.Store.SetDefault(ctx, rounded(l), by)
}

// AdminUser is one user's line on the administrator page.
type AdminUser struct {
	UserID string `json:"user_id"`
	Name   string `json:"name,omitempty"`
	Email  string `json:"email,omitempty"`
	// Shared and Own are spending in the last 5 hours and 7 days.
	SharedFiveHourUSD float64 `json:"shared_five_hour_usd"`
	SharedWeeklyUSD   float64 `json:"shared_weekly_usd"`
	OwnFiveHourUSD    float64 `json:"own_five_hour_usd"`
	OwnWeeklyUSD      float64 `json:"own_weekly_usd"`
	UnpricedTurns     int     `json:"unpriced_turns"`
	// SharedOverride is the administrator's override, SharedEffective what applies (override, else
	// default); OwnLimits are the user's per-assistant own limits, shown and never changed here.
	SharedOverride  *Limit           `json:"shared_override"`
	SharedEffective Limit            `json:"shared_effective"`
	OwnLimits       map[string]Limit `json:"own_limits,omitempty"`
}

// AdminView is the administrator page: the default and every user with spending or a limit.
type AdminView struct {
	Default *Limit      `json:"default"`
	Users   []AdminUser `json:"users"`
}

// Admin lists the users that have spending in the last week or a stored limit. names maps a user ID
// to a name and e-mail; it may be nil.
func (s *Service) Admin(ctx context.Context, names func(id string) (name, email string)) (AdminView, error) {
	now := s.Now()
	def, err := s.Store.Default(ctx)
	if err != nil {
		return AdminView{}, err
	}
	totals, err := s.Store.Totals(ctx, now.Add(-FiveHours), now.Add(-Week))
	if err != nil {
		return AdminView{}, err
	}
	limits, err := s.Store.Limits(ctx)
	if err != nil {
		return AdminView{}, err
	}
	byUser := map[string]*AdminUser{}
	get := func(id string) *AdminUser {
		u := byUser[id]
		if u == nil {
			u = &AdminUser{UserID: id}
			if names != nil {
				u.Name, u.Email = names(id)
			}
			byUser[id] = u
		}
		return u
	}
	for _, t := range totals {
		u := get(t.User)
		u.UnpricedTurns += t.UnpricedWeek
		if t.Mode == ModeSystem {
			u.SharedFiveHourUSD, u.SharedWeeklyUSD = round2(t.FiveHourUSD), round2(t.WeeklyUSD)
		} else {
			u.OwnFiveHourUSD, u.OwnWeeklyUSD = round2(t.FiveHourUSD), round2(t.WeeklyUSD)
		}
	}
	for _, l := range limits {
		u := get(l.User)
		lim := l.Limit
		if l.Scope == ScopeShared {
			u.SharedOverride = &lim
		} else if l.Assistant != "" {
			if u.OwnLimits == nil {
				u.OwnLimits = map[string]Limit{}
			}
			u.OwnLimits[l.Assistant] = lim
		}
	}
	out := AdminView{Default: def}
	for _, u := range byUser {
		u.SharedEffective = Limit{}
		if def != nil {
			u.SharedEffective = *def
		}
		if u.SharedOverride != nil {
			if u.SharedOverride.FiveHourUSD != nil {
				u.SharedEffective.FiveHourUSD = u.SharedOverride.FiveHourUSD
			}
			if u.SharedOverride.WeeklyUSD != nil {
				u.SharedEffective.WeeklyUSD = u.SharedOverride.WeeklyUSD
			}
		}
		out.Users = append(out.Users, *u)
	}
	sortUsers(out.Users)
	return out, nil
}

// sortUsers orders the page by weekly shared-key spending, highest first, then by ID.
func sortUsers(users []AdminUser) {
	sort.Slice(users, func(i, j int) bool {
		if users[i].SharedWeeklyUSD != users[j].SharedWeeklyUSD {
			return users[i].SharedWeeklyUSD > users[j].SharedWeeklyUSD
		}
		return users[i].UserID < users[j].UserID
	})
}
