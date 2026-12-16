# video-management Specification

## Purpose
TBD - created by archiving change add-document-nav-page-with-videos. Update Purpose after archive.
## Requirements
### Requirement: Video metadata store
The system SHALL persist video metadata in a `kb.videos` table created via a goose migration, with at least: a primary key id, original filename, stored file path, byte size, content type, uploader identity, and creation timestamp.

#### Scenario: Table created on startup/migration
- **WHEN** migrations run
- **THEN** the `kb.videos` table exists with the columns above (reserved keywords protected)

### Requirement: Video upload
The Training page SHALL let an authenticated user upload a video file. On upload the system SHALL store the file bytes on the filesystem under the configured video storage directory and insert a corresponding `kb.videos` metadata row.

#### Scenario: Successful upload
- **WHEN** an authenticated user uploads a valid video file via the Training page
- **THEN** the bytes are written under the configured video directory, a `kb.videos` row is created capturing filename/size/content_type/uploader/created_at, and the new video appears in the list

#### Scenario: Rejected non-video / oversized upload
- **WHEN** an upload has a disallowed content type or exceeds the configured size limit
- **THEN** the server rejects it with a clear error and no metadata row or stored file is left behind

#### Scenario: Storage directory not configured
- **WHEN** the video storage directory env/config is unset
- **THEN** upload requests fail with a clear server error (fail closed), matching the existing `STAGING_DIR`-style handling

### Requirement: Video listing
The Training page SHALL display a list of stored videos with their metadata (filename, size, upload date, uploader).

#### Scenario: List reflects store
- **WHEN** the user opens the Training page
- **THEN** all videos currently in `kb.videos` are listed with their metadata, newest first

### Requirement: Video view (stream)
The system SHALL allow an authenticated user to view/play a stored video inline via a streaming endpoint that serves the file with its stored content type and supports HTTP range requests.

#### Scenario: Inline playback
- **WHEN** the user chooses to view a listed video
- **THEN** the video plays inline, served with the correct content type and range support for seeking

### Requirement: Video download
The system SHALL allow an authenticated user to download a stored video as a file attachment with its original filename.

#### Scenario: Download attachment
- **WHEN** the user chooses to download a listed video
- **THEN** the browser receives the file as an attachment named with the video's original filename

### Requirement: Video delete
The system SHALL allow an authenticated user to delete a stored video, removing both its `kb.videos` metadata row and its file bytes from the storage directory.

#### Scenario: Successful delete
- **WHEN** the user deletes a listed video and confirms
- **THEN** the metadata row is removed, the file is deleted from the storage directory, and the video no longer appears in the list

#### Scenario: Delete of missing file
- **WHEN** the metadata row exists but the underlying file is already gone
- **THEN** the delete still removes the metadata row and reports success (does not crash)

### Requirement: Authenticated access
All video endpoints (upload, list, view/stream, download, delete) SHALL require authentication, consistent with the auth-gated Resources page.

#### Scenario: Unauthenticated request rejected
- **WHEN** an unauthenticated request hits any `/api/v1/videos/...` endpoint
- **THEN** it is rejected with an unauthorized response and no video data is exposed or modified

### Requirement: Upload captures classification metadata

The video upload flow SHALL accept seven optional classification fields and persist them on `kb.videos`: `keywords`, `category`, `subcategory`, `container`, `status`, `notes`, and `video_type`. Omitted fields SHALL be stored as NULL and MUST NOT block the upload. List and detail responses SHALL expose all seven fields, falling back to safe defaults (empty string for text fields, `draft` for `status`) for legacy rows.

#### Scenario: Upload with all classification fields

- **WHEN** an operator uploads a video with `keywords`, `category`, `subcategory`, `container`, `status`, `notes`, and `video_type` supplied
- **THEN** the video is stored with those values and the response echoes each of them

#### Scenario: Upload omitting the classification fields

- **WHEN** an operator uploads a video providing only the file, name, and description
- **THEN** the upload succeeds and the new fields are stored as NULL, with responses returning empty strings for the text fields and `draft` for `status`

### Requirement: Status is constrained to a fixed set

The `status` field SHALL be one of `draft`, `published`, or `archived`, defaulting to `draft` when omitted. The server SHALL reject any other value with a `400` error and SHALL NOT persist the video.

#### Scenario: Status defaults to draft

- **WHEN** an operator uploads a video without specifying `status`
- **THEN** the stored and returned `status` is `draft`

#### Scenario: Invalid status is rejected

- **WHEN** an upload supplies a `status` outside `{draft, published, archived}`
- **THEN** the server responds with a validation error and no video row is created

### Requirement: Video type is auto-detected with an editable fallback

The upload dialog SHALL pre-fill `video_type` from the chosen file's extension (e.g. `mp4`) and allow the operator to override it. When the client sends no `video_type`, the server SHALL derive it from the stored filename's extension (lowercased, without the leading dot).

#### Scenario: Type inferred from the chosen file

- **WHEN** the operator selects `training.mp4` in the upload dialog
- **THEN** the `video_type` input is pre-filled with `mp4` before submission

#### Scenario: Server backfills a missing type

- **WHEN** an upload arrives with an empty `video_type` for a file named `clip.webm`
- **THEN** the stored `video_type` is `webm`

### Requirement: Category and subcategory suggest existing values

The upload dialog SHALL render `category` and `subcategory` as editable comboboxes whose suggestions are the distinct, non-empty values already present among the loaded videos, while still allowing the operator to enter a new value.

#### Scenario: Existing values are offered as suggestions

- **WHEN** the operator opens the upload dialog and other videos already use the category `Training`
- **THEN** `Training` appears as a selectable suggestion in the `category` combobox

#### Scenario: A new value can be entered freely

- **WHEN** the operator types a category not used by any existing video
- **THEN** the typed value is accepted and stored without error

### Requirement: Manager location under System Admin
The video manager (upload/edit/delete) SHALL be reachable from the workspace nav tree under SYSTEM ADMIN → Resources → Videos, and SHALL NOT be hosted on the Resources page's Training entry.

#### Scenario: Manager under System Admin
- **WHEN** an authenticated user opens SYSTEM ADMIN → Resources → Videos (on `/home3` or `/development`)
- **THEN** the video manager renders with its upload and delete controls

#### Scenario: Training is no longer the manager
- **WHEN** the user opens Resources → Videos → Training
- **THEN** they see the read-only viewer, not the manager

### Requirement: Enriched video metadata on upload
Uploading a video SHALL capture `name`, `description`, `source` (one of `Recording`, `Web`), an optional `url`, and a cover `image_id`, in addition to the uploaded file. When `source = Web`, the dialog SHALL require a `url`. These fields SHALL be persisted on `kb.videos`.

#### Scenario: Upload with metadata
- **WHEN** the user submits the upload dialog with a file, name, description, source, and a selected cover image
- **THEN** the video is stored with those fields and the chosen `image_id`

#### Scenario: Web source requires url
- **WHEN** `source = Web` and no `url` is provided
- **THEN** the upload is rejected with a clear validation error

### Requirement: Cover image selection in the dialog
The upload dialog SHALL let the user set the cover image either by picking one from the image library (Pick an Image) or by generating one (Auto-Generate), where each Auto-Generate click selects a newly generated image.

#### Scenario: Pick from library
- **WHEN** the user clicks Pick an Image and chooses one
- **THEN** that image becomes the selected cover (its id is submitted as `image_id`)

#### Scenario: Select with a double-click
- **WHEN** the user double-clicks an image in the library picker
- **THEN** that image becomes the selected cover and the upload dialog remains open

#### Scenario: Auto-generate a cover
- **WHEN** the user clicks Auto-Generate
- **THEN** a new image is generated, saved to the library, and selected as the cover; clicking again replaces the selection with another new image

### Requirement: List/detail expose new fields
Video list and detail responses SHALL expose `name`, `description`, `source`, `url`, and a cover-image URL (resolved from `image_id`) so the viewer and manager can render them.

#### Scenario: Responses include cover + metadata
- **WHEN** the viewer or manager loads videos
- **THEN** each item includes its name, description, source, url, size, upload time, and a usable cover-image URL (or empty when none)

