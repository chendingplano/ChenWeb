// Package projectmigrations exposes the provider schema to idempotent table
// initialization. Goose and database.CreateTables use the same SQL source.
package projectmigrations

import _ "embed"

//go:embed 20261128000001_harness_provider_admin.sql
var HarnessProviderSchema string
