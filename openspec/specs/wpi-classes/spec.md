# wpi-classes Specification

## Purpose
Element and action classes and their instances in WPI: a small, stable set of classes whose
IDs name the code that implements them, class rows that give instance attributes defaults or
require them, instances written inside the pages that use them and merged with their class,
and text attributes given in several languages.
## Requirements
### Requirement: Classes are named after their code
Element classes SHALL be stored as `kind = 'element'` rows and action classes as
`kind = 'action'` rows. An action class's `descriptor_id` SHALL be the name under which the
interpreter registers the code that implements it; the action classes SHALL be `load`,
`save`, `open-page`, `close-page`, `save-page`, `query` and `load-file`. An element class's
`descriptor_id` SHALL identify the class only; the class SHALL name the code that draws it,
its code module, in `code_module_id` (capability `wpi-code-modules`), and several element
classes MAY share one code module. An `active` action class row whose ID has no code, an
`active` element class row whose `code_module_id` has no code or is not an active element
module in `kb.code_modules`, and an instance naming a class that has no `active` row SHALL
be validation errors. An element class whose code
module has no code MAY be stored as a `draft` through the create endpoint (capability
`wpi-element-class-authoring`); a draft is never used by the interpreter.

#### Scenario: Class without code
- **WHEN** an admin PUTs an element class row `slider` with `"code_module_id": "slider"`
- **THEN** the response is 400 saying code module `slider` has no code in this interpreter

#### Scenario: Instance of an unknown class
- **WHEN** a page lists `{"element": "slider"}` and `slider` has no active row
- **THEN** writing the page fails with an error at `/elements/<i>/element`

#### Scenario: Draft class without code
- **WHEN** an admin creates element class `slider` through `POST /api/v1/wpi/classes/element`
- **THEN** it is stored as a `draft`, and the interpreter does not use it

### Requirement: Class rows give defaults or require a value
A class row SHALL hold the class attributes `descriptor_id` and `schema_version` (required),
`description` and `implement_notes` (optional; `implement_notes` is the prompt for
implementing the class) and, in an element class row, `code_module_id`. Every other
attribute in the row SHALL be an instance attribute. In an action class row (format `0.2`)
it SHALL be defined by the class's code, its value SHALL be the default, or `null` meaning
every instance must set it, and an instance attribute the row leaves out SHALL be optional
with no default. In an element class row (format `0.4`) its name SHALL match
`^[A-Za-z_][A-Za-z0-9_]*$` and SHALL NOT be `element`. Its value SHALL be an object with only
these optional parts:

- `help_tip`: text for authors;
- `default_value`: the default, or `null` meaning every instance must set it;
- `instance_modifiable`: `false` makes the attribute fixed (capability `wpi-code-modules`).

An attribute without `default_value`, or left out of the row, SHALL be optional with no
default. An element class row MAY name attributes its code module does not define; they are
warnings, not errors (capability `wpi-code-modules`). Each attribute the class's code or
code module requires SHALL be given a default or `null`. Attributes that hold action
instances (`on_click`, `on_row_click`, `source`, `items`, and `input` of `open-page`) SHALL
NOT have a default.

#### Scenario: Default used
- **WHEN** the `input` class row has `"binding_mode": {"default_value": "read-write"}` and an instance does not set `binding_mode`
- **THEN** the instance is editable

#### Scenario: Required attribute missing on an instance
- **WHEN** the `input` class row has `"data_binding": {"default_value": null}` and an instance on page `p` does not set `data_binding`
- **THEN** the app bundle is rejected with an error naming page `p` and the instance's path

#### Scenario: Optional attribute without default
- **WHEN** the `list` class row has `"on_row_click": {"help_tip": "…"}` and an instance does not set it
- **THEN** the list is valid and its rows are not clickable

#### Scenario: Code-required attribute without a default
- **WHEN** an admin PUTs an `input` class row whose `data_binding` has a help tip but no `default_value`
- **THEN** the response is 400 saying the row must give `data_binding` a `default_value` or `null`

#### Scenario: Default for an action-holding attribute
- **WHEN** an admin PUTs a `button` class row with `"on_click": {"default_value": {"action": "close-page"}}`
- **THEN** the response is 400

#### Scenario: Element class row in an old format
- **WHEN** an admin PUTs an element class row with `"schema_version": "0.3"` or with `"label": null`
- **THEN** the response is 400: element class rows are format `0.4` and each attribute is an object

### Requirement: Instances live in pages and are merged with their class
An element instance SHALL be written in a panel's `elem_list` as
`{"element": "<class>", "class": <whole class row>, ...}`; an action instance SHALL be written
where it is used as `{"action": "<class>", "class": <whole class row>, ...}`. `element` or
`action` SHALL equal the copy's `descriptor_id`, and the copy SHALL be a valid class row of its
kind. The places that hold action instances are:

- a button's or menu item's `on_click`;
- a list's `on_row_click` or `source`;
- a page's `input` or `save_action`;
- an `open-page`'s `input`.

An instance SHALL NOT set class attributes. An action instance SHALL set only instance
attributes its class's code defines, plus `args`. An element instance SHALL set only instance
attributes its class copy names, plus `width`, `height`, `min_width` and `max_width`, and none
that its copy fixes. Every attribute whose default in the copy is `null` SHALL be set. The
interpreter SHALL use the merged instance: the copy's non-null defaults overlaid with the
instance's own attributes, then the copy's fixed values. For an element, a page-wide
`binding_mode` fills in before the merge when the copy names `binding_mode` and does not fix
it (capability `wpi-pages`). The stored class SHALL NOT be read for an instance: a change to
the class SHALL reach only instances written afterwards.

Each position SHALL accept only these classes:

- triggers: `save`, `open-page`, `close-page`, `save-page`;
- `source`: `load` or `query`;
- `input`: static data (an object without `action`), `load`, `query` or `load-file`;
- `save_action`: `save`.

#### Scenario: Two instances of one class
- **WHEN** a panel lists two `input` instances with their class copies, one with `"label": "User name"` and one with `"label": "Phone"`
- **THEN** both are drawn by the `input` code module, each with its own label and binding and the copy's default sizes

#### Scenario: Class changed after the page was written
- **WHEN** the `input` class's default `width` changes from `elastic` to `240px` after a page was written
- **THEN** that page's `input` instances keep the width of their copy

#### Scenario: Instance sets a class attribute
- **WHEN** an instance sets `"description": "x"`
- **THEN** writing the page fails with an error at that attribute

#### Scenario: Instance sets an attribute its class does not name
- **WHEN** a `button` instance's copy does not name `input_type` and the instance sets `"input_type": "email"`
- **THEN** writing the page fails with an error at `/panels/<pane>/elem_list/<i>/input_type`

#### Scenario: Name differs from the copy
- **WHEN** an instance has `"element": "button"` and a copy whose `descriptor_id` is `input`
- **THEN** writing the page fails with an error at that instance's `element`

#### Scenario: Wrong class in a position
- **WHEN** a list's `source` is `{"action": "save", ...}`
- **THEN** writing the page fails with an error naming the allowed classes `load, query`

#### Scenario: Static data at a trigger
- **WHEN** a button's `on_click` is `{"page": "customers"}`, an object without `action`
- **THEN** writing the page fails with a missing `action` error; only `input` positions take static data

### Requirement: Text in several languages
The text attributes SHALL accept a non-empty string, shown in every language, or an object
mapping language codes to non-empty strings that includes `en`. They are `label` (an
instance attribute of `input`, `select` and `button`), `description` (a class attribute, and
a page attribute), `implement_notes` (a class attribute), `help_tip` (in an element class
row's attribute) and `page_name` (a page attribute). The interpreter SHALL show the text for
the current locale, falling back to `en`.

#### Scenario: Chinese locale
- **WHEN** an instance has `"label": {"en": "Phone", "zh-cn": "电话"}` and the locale is `zh-cn`
- **THEN** the label shows "电话"

#### Scenario: Missing language falls back to English
- **WHEN** an instance has `"label": {"en": "Phone"}` and the locale is `zh-cn`
- **THEN** the label shows "Phone"

#### Scenario: Page name without English
- **WHEN** a page sets `"page_name": {"zh-cn": "客户"}`
- **THEN** writing the page fails with an error at `/page_name`

#### Scenario: Help tip without English
- **WHEN** an element class row sets `"label": {"help_tip": {"zh-cn": "标题"}, "default_value": null}`
- **THEN** writing the class fails with an error at `/label/help_tip`

### Requirement: The server copies classes into new instances
When a page is written, the server SHALL copy the latest active class row of the right kind
into every element instance, action instance, page layouter copy and element layouter copy
that has no `class`, before validating the page. Copies already present SHALL be left
unchanged. A class with no active row SHALL be an error at the instance's path. The write
response SHALL return the stored page.

#### Scenario: Hand-written page
- **WHEN** an admin PUTs a page whose instances and layouter copies have no `class`
- **THEN** the stored page holds a copy of each active class, and the response returns it

#### Scenario: Existing copy kept
- **WHEN** an admin PUTs a page whose `input` instance holds an older copy of the `input` class
- **THEN** the stored instance keeps that older copy

#### Scenario: Draft class
- **WHEN** a page names element class `slider`, which has only a draft row
- **THEN** writing the page fails with an error at that instance's `element`

### Requirement: Class attribute names
`class` SHALL NOT be the name of an attribute in a class row, since instances and layouter
copies use it for their class copy.

#### Scenario: Attribute named class
- **WHEN** an element class row names an attribute `class`
- **THEN** writing the class fails with an error at `/class`

