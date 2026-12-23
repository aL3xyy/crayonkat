// Package crayonkat holds what the program takes from the top folder.
package crayonkat

import _ "embed"

// Changelog is CHANGELOG.md. The settings show it, so it works offline too.
//
//go:embed CHANGELOG.md
var Changelog string
