// Package guide holds the guides an agent reads, which ship inside the
// binary so they always match the version (spec 9.1): the agent's guide,
// as `terrace agent` prints it and as the Claude Code skill `terrace
// claude` writes; and the setup guide, as `terrace setup` prints it, with
// terrace.hcl's reference within it.
package guide

import (
	_ "embed"
	"strings"
)

// docs/guide.md, docs/setup.md and docs/config.md are copies of the files
// here, for readers of the repo; tests hold each the same.
//go:generate cp guide.md ../../docs/guide.md
//go:generate cp setup.md ../../docs/setup.md
//go:generate cp config.md ../../docs/config.md

//go:embed guide.md
var agentText string

//go:embed setup.md
var setupText string

//go:embed config.md
var configText string

// referenceLink is the setup guide's link to terrace.hcl's reference.
// The guide `terrace setup` prints holds the reference itself after the
// line the link is on, where docs/setup.md's reader follows the link.
const referenceLink = "[terrace.hcl](config.md)"

// skillHead is the skill's front matter: its name, and when Claude Code
// reaches for it.
const skillHead = `---
name: terrace
description: How to plan, apply and destroy this repo's infrastructure through terrace, which runs Terragrunt and OpenTofu as shared runs the user approves. Use it for any plan, apply, destroy, import, move or state change here, and when a terrace run waits for approval.
---

`

var setupGuide = withReference(setupText, configText)

// Agent is the agent's guide.
func Agent() string { return agentText }

// Skill is the agent's guide as a Claude Code skill's SKILL.md.
func Skill() []byte { return []byte(skillHead + agentText) }

// Setup is the setup guide, terrace.hcl's reference within it.
func Setup() string { return setupGuide }

// withReference is guide with reference after the line that links to it,
// its headings a level down, so it sits as one section of the guide.
func withReference(guide, reference string) string {
	before, after, found := strings.Cut(guide, referenceLink)
	if !found {
		return guide
	}
	line, rest, _ := strings.Cut(after, "\n")
	return before + referenceLink + line + "\n\n" + demoted(reference) + rest
}

// demoted is markdown with each heading a level down, leaving fenced code,
// whose lines may start with a comment's #, as it is.
func demoted(markdown string) string {
	lines := strings.SplitAfter(markdown, "\n")
	fenced := false
	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "```"):
			fenced = !fenced
		case !fenced && strings.HasPrefix(line, "#"):
			lines[i] = "#" + line
		}
	}
	return strings.Join(lines, "")
}
