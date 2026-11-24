// Package guide holds the agent's guide to terrace, which ships inside the
// binary so it always matches the version (spec 9.1): as `terrace guide`
// prints it, and as the Claude Code skill `terrace setup` writes.
package guide

import _ "embed"

// docs/guide.md is a copy of guide.md, for readers of the repo; a test
// holds the two the same.
//go:generate cp guide.md ../../docs/guide.md

//go:embed guide.md
var text string

// skillHead is the skill's front matter: its name, and when Claude Code
// reaches for it.
const skillHead = `---
name: terrace
description: How to plan, apply and destroy this repo's infrastructure through terrace, which runs Terragrunt and OpenTofu as shared runs the user approves. Use it for any plan, apply, destroy, import, move or state change here, and when a terrace run waits for approval.
---

`

// Text is the guide.
func Text() string { return text }

// Skill is the guide as a Claude Code skill's SKILL.md.
func Skill() []byte { return []byte(skillHead + text) }
