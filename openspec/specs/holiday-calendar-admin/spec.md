# holiday-calendar-admin Specification

## Purpose
TBD - created by archiving change holiday-calendar-admin. Update Purpose after archive.
## Requirements
### Requirement: Admin-only access
The Calendar admin page and its backend endpoints SHALL be accessible only to users who are
owner, admin, or have role `admin` or `root`. All other users SHALL receive 401 (unauthenticated)
or 403 (authenticated but unauthorized).

#### Scenario: Non-admin is denied
- **WHEN** an authenticated user without admin/root/owner privileges calls any
  `/api/v1/calendars/*` endpoint
- **THEN** the system returns 403 with an error envelope and performs no data change

#### Scenario: Admin nav entry
- **WHEN** an admin/root user opens Development → System Admin → System
- **THEN** a "Calendar" leaf item is visible and, when selected, renders the calendar admin view

### Requirement: Holiday info management
The system SHALL let an admin create, list, update, and delete year-independent holiday
definitions ("holiday info"), each with a country, name, unique positive per-country display
sequence number, optional description, and optional note. A holiday info SHALL be uniquely
identified by (country, name), and display sequence numbers SHALL be unique within each country.

#### Scenario: New holiday is appended
- **WHEN** an admin creates a holiday definition for a country
- **THEN** the system assigns it one more than the largest display sequence number for that country

#### Scenario: Holiday display order is editable
- **WHEN** an admin changes a holiday definition’s display sequence number
- **THEN** the system moves that holiday to the requested position and shifts affected definitions
  so sequence numbers remain unique and the list displays in sequence order

#### Scenario: Create holiday info
- **WHEN** an admin submits a new holiday info with country, name, and optional description/note
- **THEN** the system creates the record and returns it

#### Scenario: Duplicate holiday info rejected
- **WHEN** an admin submits a holiday info whose (country, name) already exists
- **THEN** the system rejects the request with an error and creates no duplicate

#### Scenario: Delete holiday info still bound to a date
- **WHEN** an admin deletes a holiday info that is still bound to at least one calendar date
- **THEN** the system rejects the deletion with 409 and an error message naming the conflict

#### Scenario: Delete unused holiday info
- **WHEN** an admin deletes a holiday info with no calendar date bindings
- **THEN** the system deletes the record

### Requirement: Year calendar view and selection
The system SHALL let an admin select a year, a country (from a fixed country list), and a
calendar type (defaulting to "holidays"), and view a full 12-month grid for that year with any
bound holiday dates visually marked. Dates bound as holiday days (days off) and dates bound as
adjusted working days SHALL be shown in different colors. Pending holiday-day selections and
pending adjusted-day selections SHALL also be shown in different colors from each other and
from saved bindings, and the page SHALL show a legend for these colors.

#### Scenario: View calendar that does not exist
- **WHEN** an admin selects a (year, country, calendar type) combination with no existing
  `calendars` row
- **THEN** the system renders the 12-month grid for that year with no dates marked and day
  selection disabled, and shows a Create button in the upper panel if the (country, calendar
  type) holiday info exists, or asks the admin to create the holiday info first

#### Scenario: Create a calendar
- **WHEN** an admin clicks the upper panel's Create for a (year, country, calendar type) with
  no `calendars` row
- **THEN** the system creates the empty `calendars` row and enables day selection

#### Scenario: Holiday info shown independent of year
- **WHEN** an admin selects a country and calendar type, whatever the year and whether that
  year's calendar exists
- **THEN** the lower panel shows that (country, calendar type)'s holiday info, or, if it has
  no holidays yet, a Create button that opens the New Holiday form

#### Scenario: Holiday definitions scoped to country and calendar type
- **WHEN** an admin selects a country and a calendar type
- **THEN** the holiday definitions list shows only the definitions of that (country, calendar
  type), in their display order, whatever the selected year

#### Scenario: Holiday from another calendar type rejected
- **WHEN** a client binds dates of a (country, calendar type) calendar to a holiday info of a
  different country or calendar type
- **THEN** the system rejects the request with 400 and changes no data

#### Scenario: Incomplete calendar key
- **WHEN** the year is empty or invalid
- **THEN** the system loads no calendar and hides the day grid, while the lower panel still
  shows the holiday info for the country and calendar type

#### Scenario: View existing calendar
- **WHEN** an admin selects a (year, country, calendar type) combination with an existing
  `calendars` row
- **THEN** the system renders the grid with each bound date marked and labeled with its holiday
  info name, holiday days and adjusted working days in different colors

### Requirement: Bind holiday dates to a calendar
The system SHALL let an admin select one or more day cells in the year grid, as holiday days
and optionally as adjusted working days, and attach an existing or newly-created holiday info
to all selected dates in one action. The system SHALL create the underlying `calendars` row on
first save if it does not already exist. Each date binding SHALL record its day kind, either
`holiday` or `adjusted`. Each date within a calendar SHALL map to at most one holiday info and
one day kind.

#### Scenario: Attach holiday to multiple selected dates
- **WHEN** an admin selects multiple day cells in "Set Holidays" mode and attaches a holiday
  info to the selection
- **THEN** the system creates or updates a `calendars` row for the active (year, country, type)
  and creates one date binding per selected date, all referencing that holiday info with day
  kind `holiday`

#### Scenario: Attach holiday with adjusted working days
- **WHEN** an admin selects Jan 1–3 in "Set Holidays" mode, then selects Jan 4 in "Set Adjusted
  Days" mode, and attaches a holiday info
- **THEN** the system binds Jan 1–3 to that holiday info with day kind `holiday` and binds Jan 4
  with day kind `adjusted`, in a single transaction

#### Scenario: Switching a pending date between modes
- **WHEN** an admin clicks a date that is pending in one mode while the other mode is active
- **THEN** the date moves to the active mode's pending selection and is no longer pending in the
  other mode

#### Scenario: Re-binding an already-bound date
- **WHEN** an admin attaches a holiday info to a date that already has a binding
- **THEN** the system replaces that date's holiday info and day kind with the new ones

#### Scenario: Contradictory request rejected
- **WHEN** a client submits the same date in both `dates` and `adjusted_dates`
- **THEN** the system rejects the request with 400 and changes no data

#### Scenario: Legacy request without adjusted dates
- **WHEN** a client submits `dates` without `adjusted_dates`
- **THEN** the system binds those dates with day kind `holiday`, as before this change

### Requirement: Per-deployment default country
The system SHALL let an admin configure at most one country as the default selection shown when
the Calendar admin page loads. When no default is configured, the page SHALL default to "US".
Setting a new default country SHALL replace any previously configured default, so at most one
country is ever marked as default.

#### Scenario: No default configured
- **WHEN** the Calendar admin page loads and no default country has been configured
- **THEN** the page selects "US" as the initial country

#### Scenario: Set a default country
- **WHEN** an admin checks "Set as default country" while a country is selected
- **THEN** the system records that country as the default, and the Calendar admin page
  subsequently loads with that country pre-selected

#### Scenario: Changing the default country
- **WHEN** an admin sets country B as the default while country A was previously the default
- **THEN** the system records only country B as the default; country A is no longer default

#### Scenario: Clearing the default country
- **WHEN** an admin unchecks "Set as default country" for the currently configured default
- **THEN** the system clears the configured default, and the page reverts to defaulting to "US"

### Requirement: Edit and delete calendar date bindings
The system SHALL let an admin stage changes to saved date bindings (change a date's day kind, or
remove the binding), select new holiday or adjusted days, and save all of these changes to the
active calendar with a "Modify" action, which binds each new day to the holiday of its nearest
saved date without prompting, or delete an entire
calendar (all date bindings for a given year, country, and calendar type) in one action. The
Modify action SHALL be disabled while there are no staged changes.

#### Scenario: Stage and save changes to saved dates
- **WHEN** an admin, in "Set Holidays" mode, clicks a saved holiday day and a saved adjusted day,
  then clicks Modify
- **THEN** the system removes the first date's binding, rebinds the second date to the same
  holiday info with day kind `holiday`, and the grid shows the saved result

#### Scenario: Modify adds a new adjusted day to the nearest holiday
- **WHEN** Jan 1–3 are saved holiday days of 元旦, and an admin selects Jan 4 in "Set Adjusted
  Days" mode and clicks Modify
- **THEN** the system binds Jan 4 to 元旦 with day kind `adjusted`, with no dialog

#### Scenario: Modify disabled without changes
- **WHEN** there are no staged changes, including after an admin clicks a saved date twice so
  that it returns to its saved kind
- **THEN** the Modify button is disabled

#### Scenario: Discard staged changes
- **WHEN** an admin has staged changes and clicks Clear Selection
- **THEN** the system discards them and saved bindings are unchanged

#### Scenario: Delete entire calendar
- **WHEN** an admin deletes the calendar for the active (year, country, calendar type)
- **THEN** the system deletes the `calendars` row and all its date bindings

