// Package crayonkat holds what the program takes from the top folder.
package crayonkat

import _ "embed"

// Changelog is CHANGELOG.md. The settings show it, so it works offline too.
//
//go:embed CHANGELOG.md
var Changelog string

// Notices are the licenses of the code and files of others in CrayonKat. A test
// in cmd/makenotices fails when a new dependency is missing.
//
//go:generate go run ./cmd/makenotices
//go:embed THIRD_PARTY_NOTICES.txt
var Notices string
