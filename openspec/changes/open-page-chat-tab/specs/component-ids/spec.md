## ADDED Requirements

### Requirement: Component ID format
Components SHALL be identified by a literal `data-cid` attribute in the source:
`p-N` for an element of a page and `r-N` for an element inside a reusable component, with
N a positive integer without leading zeros. IDs SHALL be shown and typed as `p-V-N` /
`r-V-N`, where V is the code version, which is 1 in this change. A typed ID without V
(`p-12`) SHALL mean the current version, and a `#k` suffix SHALL pick the k-th visible
copy of a repeated element in page order, counting from 1.

#### Scenario: Displayed form
- **WHEN** an element has `data-cid="p-12"`
- **THEN** it is shown as `p-1-12`

#### Scenario: Typed forms
- **WHEN** the user writes `p-12`, `p-1-12` or `p-1-14#3`
- **THEN** the first two refer to element 12 at the current version, and the third to the third visible copy of element 14

#### Scenario: Older version typed
- **WHEN** the user writes `p-2-12` while the current version is 1
- **THEN** the page context notes that the user referred to version 2 and the code is at version 1

### Requirement: Component ID rules
A page SHALL be one (view, child) pair. `p-` numbers SHALL be unique within a page's own
files. A reusable component (a feature-level component used by more than one page) SHALL
number its own elements with `r-`, and `r-` numbers SHALL be unique across all reusable
components. A page SHALL NOT give IDs to the reusable components it uses. UI kit controls
under `components/ui/` SHALL be treated as page elements and get `p-` IDs where used. A
file SHALL hold either `p-` or `r-` IDs, not both. Numbers SHALL never change and SHALL
NOT be reused after an element is deleted. A page with more than about 30 parts SHALL give
IDs only to large parts. Menu items, the header and the footer SHALL NOT get IDs. The rules
SHALL be written down for developers next to the check script.

#### Scenario: Reusable component inside a page
- **WHEN** the Deployment page shows the System Monitor component
- **THEN** the Deployment page's own elements carry `p-` IDs, the System Monitor's elements carry their `r-` IDs, and the Deployment page gives the System Monitor no ID of its own

### Requirement: Check script
`web/scripts/check-component-ids.ts` SHALL run as part of `bun run check` and SHALL fail on:
a `data-cid` value that is not a plain string, a malformed ID, a file holding both `p-` and
`r-` IDs, an `r-` number used twice anywhere, and a `p-` number used twice within one file
plus the `.svelte` files it imports that hold `p-` IDs (followed recursively, stopping at
the UI kit and at files with `r-` IDs). With `--next <file>` it SHALL print the next free
number for that file.

#### Scenario: Duplicate reusable number
- **WHEN** two reusable components both contain `data-cid="r-7"`
- **THEN** `bun run check` fails and names both files

#### Scenario: Mixed kinds
- **WHEN** one file contains `data-cid="p-1"` and `data-cid="r-2"`
- **THEN** the check fails and names the file

#### Scenario: Dynamic value
- **WHEN** a file contains `data-cid={id}`
- **THEN** the check fails and names the file and line

#### Scenario: Next free number
- **WHEN** a developer runs the script with `--next src/lib/components/home3/deployment-view.svelte` and the page's largest `p-` number is 14
- **THEN** it prints `p-15`

### Requirement: Show IDs
In a page tab, Show IDs SHALL draw a badge with the displayed ID at the top-left corner of
every visible element that has a `data-cid`. The badges SHALL sit in a layer of the Chat
page clipped to the frame, without changing the embedded page. An element SHALL count as
visible when it has a size and the topmost element at its centre is the element itself or
inside it. Badges SHALL follow scrolling, resizing and page changes. A repeated element
from one source line SHALL show its position (`p-1-14#3`). An ID used on the page from two
different source lines SHALL be drawn in the error colour with both locations in its
tooltip. Clicking Show IDs again SHALL hide the badges.

#### Scenario: Badges on the pilot page
- **WHEN** the Deployment page is open in a page tab and the user clicks Show IDs
- **THEN** each visible element with a `data-cid` shows its ID, and elements hidden behind a dialog or scrolled out of view show none

#### Scenario: Badges follow scrolling
- **WHEN** the user scrolls a list inside the embedded page with IDs shown
- **THEN** the badges move with their elements, and badges of elements scrolled out of view disappear

#### Scenario: Conflict
- **WHEN** two visible elements on one page have `data-cid="p-3"` and come from different source lines
- **THEN** both badges are drawn in the error colour and their tooltip lists both locations

### Requirement: Click to insert
Clicking a badge SHALL insert its text (with `#k` for a repeated element) into the message
box at the cursor, followed by a space, and SHALL focus the message box. Clicks anywhere
else SHALL reach the embedded page as usual.

#### Scenario: Insert an ID
- **WHEN** IDs are shown, the message box holds "make " with the cursor at the end, and the user clicks the badge `p-1-3`
- **THEN** the message box holds "make p-1-3 " and has focus

### Requirement: Pilot page
The Deployment page (`view=system-admin`, `child=sysadmin-system-deployment`) SHALL carry
`p-` IDs on its buttons, fields and main panels, and the System Monitor component SHALL
carry `r-` IDs, following the rules above.

#### Scenario: Pilot passes the check
- **WHEN** `bun run check` runs after the pilot IDs are added
- **THEN** the component ID check passes

### Requirement: Assign missing IDs
The page tab SHALL offer Assign IDs immediately before Show/Hide IDs. Clicking it SHALL
send the configured assignment prompt to that tab's coding assistant with the current
frame address and page context, preserve the composer draft, open the conversation and
enable Show IDs. It SHALL be disabled before the frame loads, during a running turn,
or when no assignment callback or selected prompt is available. The prompt SHALL live
in the project's prompts directory and be selected by VITE_ASSIGN_COMPONENT_IDS_PROMPT,
defaulting to prompt-assign-component-ids-v1.md. It SHALL instruct the assistant to save
missing IDs in source, preserve existing page and reusable IDs, follow the ID rules and
run the checks. Completion SHALL use the existing edit detection and reload behavior.

#### Scenario: Older page contains an instrumented reusable module
- **WHEN** the page has no p-N IDs but its Doc Processor monitor has r-N IDs and the user clicks Assign IDs
- **THEN** a request to add missing page IDs and preserve reusable IDs reaches that page tab's assistant, with its current address
- **AND** the unfinished composer draft is preserved and Show IDs is enabled

#### Scenario: Assignment after navigation
- **WHEN** the user navigates inside the frame and clicks Assign IDs
- **THEN** the assignment context identifies the current view and child rather than the initial tab address

#### Scenario: Repeated assignment
- **WHEN** Assign IDs is used on a page that already has appropriate IDs
- **THEN** the assistant is instructed to keep them unchanged and report that no edits are needed
