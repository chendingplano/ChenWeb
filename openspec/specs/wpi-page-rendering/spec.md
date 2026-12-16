# wpi-page-rendering Specification

## Purpose
Drawing WPI pages in the browser: element instances drawn by the code of their class, lists
that query their own records, the flow layouter and sizes, data binding to the input doc,
dirty tracking, the unsaved-changes prompt and save errors shown next to their fields.
## Requirements
### Requirement: Element types
The interpreter SHALL draw instances of these element classes: `text` (static text or a
bound value), `input` (with `input_type` `text`, `number` or `email`), `select` (options
from the instance), `button`, `list` (`rows` presentation, read-only), `menu` (a tree of
items and folders), `chat-composer` (message box and tool bar for an AI assistant),
`chat-panel` (the Chat and Dialog tabs of the page's chat) and the active value-editor
classes (one value editor bound to a field, capability `wpi-value-editor-elements`). Each
instance SHALL be drawn by the frontend code registered under its class copy's
`code_module_id`. An instance whose code module has no registered code SHALL be replaced by
an error box naming the page and the module.

#### Scenario: Instance overrides a default
- **WHEN** a page lists `{"element": "input", "label": "Email", "data_binding": "$input_doc.email", "binding_mode": "read-only"}` and the `input` class defaults `binding_mode` to `read-write`
- **THEN** the input is drawn and the user cannot edit it

#### Scenario: Menu folder
- **WHEN** a menu item has `children`
- **THEN** it is drawn as a folder that expands and collapses to show its child items

#### Scenario: Chat elements
- **WHEN** a page lists a `chat-composer` and a `chat-panel`
- **THEN** both are drawn and share the chat of the page instance

#### Scenario: Value-editor element
- **WHEN** a page lists an instance of `color-picker`
- **THEN** it is drawn by code module `value-editor` as a colour picker

### Requirement: Lists query their own records
A `list` element SHALL run its `source` instance (`load` or `query`) when first drawn, show one row per
returned record with the configured columns, and on a row click run `on_row_click` with
`$record` set to that row's record. It SHALL show a loading state while querying, an empty
state when there are no records, and an error box when the query fails.

#### Scenario: Rows drawn
- **WHEN** the list's `source` returns three customers
- **THEN** the list shows three rows with user name, email and phone columns

#### Scenario: Row click passes the record
- **WHEN** the user clicks the row of customer 7 and `on_row_click` passes `{"id": "$record.id"}`
- **THEN** the triggered action receives argument `id` 7

### Requirement: List pagination and integer pixel sizes
A list SHALL accept optional `pagination` of `"yes"` or `"no"`, defaulting to `"yes"`.
Enabled pagination SHALL show at most 20 returned records per page with localized
previous/next controls and page and record counts. Boundary controls SHALL be disabled.
Pagination SHALL operate on the source result without making additional requests and
SHALL reset to page 1 after a successful source reload. Disabled pagination SHALL show
all returned records and no pagination controls.

List `width` and `height` SHALL additionally accept non-negative integer pixel values,
while preserving existing size strings. A fixed-height list SHALL scroll its records
and keep pagination controls visible. Paging a clickable list SHALL preserve the
clicked row's record as `$record`.

#### Scenario: Navigate a list
- **WHEN** the source returns 45 records and pagination is omitted
- **THEN** page 1 shows records 1–20, page 2 shows 21–40, and page 3 shows 41–45
- **AND** moving between pages does not rerun the source

#### Scenario: Disable pagination
- **WHEN** the source returns 45 records and `pagination` is `"no"`
- **THEN** all 45 records are shown without pagination controls

### Requirement: Flow layouter and sizes
The `flow-layouter` SHALL place a panel's elements left to right and wrap to a new row when
the next element does not fit. A fixed width SHALL be used as given; `elastic` widths SHALL
share the remaining row width within each element's `min_width` and `max_width`; `auto`
SHALL size the element to its content. Widths SHALL follow pane resizes and SHALL be measured
inside the pane's left and right margins.

#### Scenario: Elastic fills remaining space
- **WHEN** a row holds a 160px element and an elastic element with `max_width` 400px in a 500px pane without margins
- **THEN** the elastic element takes the rest of the row: 500px minus 160px and the gap between the two elements

#### Scenario: Wrapping
- **WHEN** the next element's minimum width does not fit in what is left of the row
- **THEN** it starts a new row

### Requirement: Page box
The interpreter SHALL draw a page's box with `width`, `height`, `min_width` and `min_height`
(each `50px` by default), `max_width` and `max_height`, measured inside its page area: the
app's page area, or the pane the page was opened in (capability `wpi-panes`). Without `width`
the page SHALL be as wide as its page area; without `height` it SHALL be as tall as its page
area when its root pane is split into columns or into rows with an `elastic` row, and
otherwise as tall as its content. In the app's page area, when the page is smaller than the
area, `hori_align` (default `center`) and `vert_align` (default `top`) SHALL place it, and
when it is bigger, `hori_scrollbar` and `vert_scrollbar` (`auto` by default, or `hide`) SHALL
decide whether it scrolls or is clipped; in a pane, that pane's attributes SHALL do this
instead. `bkgd_color` and `frgd_color` set to `auto` SHALL inherit the application theme, so
the page follows light and dark mode.

#### Scenario: Centred form in the app's page area
- **WHEN** a page sets `"max_width": "640px"` and is the initial page of an app 1200px wide
- **THEN** the page is 640px wide, centred in the page area

#### Scenario: Form in a pane
- **WHEN** the same page is opened in a pane 1000px wide with `"hori_align": "left"`
- **THEN** the page is 640px wide at the left of the pane

### Requirement: Flow spacing and alignment
A panel's `elem_layouter` for `flow-layouter` SHALL take its parameters from its own `config`,
or else from its class copy's `config`. The parameters SHALL be only `column_gap` and
`row_gap` (nonnegative decimal lengths in `px` or `rem`, default `0.75rem`),
`horizontal_alignment` (`start`, `center`, `end`, `space-between`, default `start`),
`vertical_alignment` (`top`, `center`, `bottom`, `stretch`, default `top`), and
`rows_alignment` (`top`, `center`, `bottom`, `space-between`, default `top`). Unknown keys,
non-object config and unsupported values SHALL be rejected at their descriptor paths. A
parameter missing from both SHALL take its default.

Horizontal alignment SHALL distribute leftover space independently in each row after
elastic growth and width limits. Row breaks and source order SHALL be preserved.
Vertical alignment SHALL position unequal-height items within each row; stretch SHALL
fill auto-height wrappers and their rendered element roots while retaining explicit
heights. A panel has no height of its own, so rows alignment has no extra height to
distribute; the pane's `vert_align` places the panel. Space-between SHALL retain configured
minimum gaps; a single item or row SHALL start at the start/top edge. Fixed oversized items
SHALL retain normal overflow.

#### Scenario: Exact fit and resized pane
- **WHEN** seven 240px elements have 16px gaps in a 1008px panel
- **THEN** four elements fit in the first row and three in the second
- **WHEN** the usable width becomes 1007px
- **THEN** only three elements fit in the first row, preserving source order

#### Scenario: Centered last row
- **WHEN** three 240px elements form the last row in 1008px with 16px gaps and horizontal center
- **THEN** the row has 128px of space on each side

#### Scenario: Panel config replaces the copy's
- **WHEN** a panel's `elem_layouter` has its own `config` with `"column_gap": "1rem"` and the other parameters
- **THEN** the panel uses 1rem column gaps, whatever its class copy's `config` says

### Requirement: Data binding
An element with `data_binding` `$input_doc.<path>` SHALL show the value at that path. An input whose binding is absent, null, or empty SHALL retain its value locally without writing to the page input document. A button whose action is absent or null SHALL do nothing when clicked. With
`binding_mode` `read-write` the user SHALL be able to edit it and each edit SHALL be written
to that path, creating missing attributes; with `read-only` it SHALL NOT be editable.
Changes to the input doc made by actions SHALL update every element bound to the changed
path.

#### Scenario: Empty doc grows through bindings
- **WHEN** the *New customer* form opens with input `{}` and the user types a user name
- **THEN** the input doc becomes `{"user_name": "<typed value>"}`

#### Scenario: Nested path
- **WHEN** an element binds `$input_doc.address.city` read-write on an empty doc and the user types "Paris"
- **THEN** the input doc becomes `{"address": {"city": "Paris"}}`

### Requirement: Input doc lifecycle and dirty tracking
Each panel SHALL keep a clean copy of its input doc taken when it was opened or last
loaded or saved. The panel SHALL be dirty exactly when its input doc differs from that copy.
After a successful save the saved doc SHALL become the new clean copy and the returned key
SHALL be written into the doc.

#### Scenario: Edit and undo is not dirty
- **WHEN** the user changes a field and then changes it back
- **THEN** the panel is not dirty

#### Scenario: Insert then save again
- **WHEN** a new customer is saved and then edited and saved again
- **THEN** the second save updates the row created by the first

### Requirement: Save errors next to fields
When a save returns `field_errors`, each error SHALL be shown next to the element bound to
that attribute, as a translated message for its error code. Errors for an attribute SHALL
clear when the user edits that element.

#### Scenario: Required email
- **WHEN** a save returns `{"field_errors": {"email": ["required"]}}`
- **THEN** the input bound to `$input_doc.email` shows the "required" message in the current language

### Requirement: Unsaved-changes prompt
Closing a dirty panel SHALL ask the user to save, discard, or keep editing. "Save" SHALL
run the page's `save_action` and close the panel only if the save succeeds; "discard"
SHALL close it without saving; "keep editing" SHALL leave it open.

#### Scenario: Save from the prompt fails validation
- **WHEN** the user chooses "save" and the save returns field errors
- **THEN** the panel stays open and shows the errors

#### Scenario: Close a clean panel
- **WHEN** the user clicks a `close_page` button on a panel that is not dirty
- **THEN** the panel closes without a prompt

### Requirement: Interpreter text is translated
The interpreter SHALL take its own UI text from Paraglide messages in English and Chinese,
including prompts, errors, loading/empty states, text help controls and text Properties.
Supported localized descriptor fields SHALL select current locale then English. This
includes text-module static content, caption and tooltip as specified by `wpi-text-element`.
Plain strings SHALL be shown as written; bound objects SHALL retain String conversion
rather than being interpreted as language maps. Other module-specific text retains its
existing contract.

#### Scenario: Chinese locale
- **WHEN** the locale is `zh-cn` and a text element has English/Chinese static content, caption and tooltip
- **THEN** its content and supporting text use Chinese and its help control has a Chinese accessible name

#### Scenario: Plain strings remain literal
- **WHEN** a text element's source is a plain string or a bound object
- **THEN** the string is not translated and the bound object is not interpreted as a language map

### Requirement: Save page action
A `save-page` action instance SHALL save the triggering panel's input doc with its page's
`save_action`, exactly as choosing *Save* in the unsaved-changes prompt does, including
writing back the new key and showing field errors next to their elements.

#### Scenario: Save button
- **WHEN** the user edits the *New customer* form and clicks a button whose `on_click` is `{"action": "save-page"}`
- **THEN** the page's `save_action` inserts the customer and the new `id` is written into the input doc

### Requirement: Page light and dark colors
Page `bkgd_color` and `frgd_color` light/dark pairs SHALL render as CSS `light-dark()` colors following the active color scheme.

#### Scenario: Page background follows theme
- **WHEN** a page sets `bkgd_color` to `{ "light": "#fff", "dark": "#000" }`
- **THEN** its background uses the light or dark value according to the active color scheme

