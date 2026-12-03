// Package guide holds the guides an agent reads, which ship inside the
// binary so they always match the version (spec 9.1): the agent's guide,
// as `terrace agent` prints it and as the Claude Code skill `terrace
// claude` writes; and the setup guide, as `terrace setup` prints it, with
// terrace.hcl's reference within it.
package guide

import (
	_ "embed"
	"regexp"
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
// its headings a level down, so it sits as one section of the guide; and
// each link to a page in docs/ made whole, so it leads somewhere from a
// terminal.
func withReference(guide, reference string) string {
	before, after, found := strings.Cut(guide, referenceLink)
	if !found {
		return guide
	}
	line, rest, _ := strings.Cut(after, "\n")
	return linked(before + referenceLink + line + "\n\n" + demoted(reference) + rest)
}

// docsPage is a link to another page in docs/, by its file name.
var docsPage = regexp.MustCompile(`\]\(([\w.-]+\.md)`)

// linked is markdown with each link to another page in docs/ made a link
// to that page on GitHub, its anchor kept.
func linked(markdown string) string {
	return eachProseLine(markdown, func(line string) string {
		return docsPage.ReplaceAllString(line, "](https://github.com/leeovery/terrace/blob/main/docs/$1")
	})
}

// demoted is markdown with each heading a level down.
func demoted(markdown string) string {
	return eachProseLine(markdown, func(line string) string {
		if strings.HasPrefix(line, "#") {
			return "#" + line
		}
		return line
	})
}

// fence is a code fence: its character, and how many of it open it.
type fence struct {
	char byte
	size int
}

// eachProseLine is markdown with change made to each line outside fenced
// code, whose lines may start with a comment's #. It reads only the forms
// a test holds setup.md and config.md to: a fence is three or more
// backticks or tildes at the start of a line, closed by a run of the same
// character, at least as long, with nothing after it.
func eachProseLine(markdown string, change func(string) string) string {
	lines := strings.SplitAfter(markdown, "\n")
	var open fence
	for i, line := range lines {
		f, info, isFence := fenceOn(line)
		switch {
		case open.size == 0 && isFence:
			open = f
		case open.size == 0:
			lines[i] = change(line)
		case isFence && f.char == open.char && f.size >= open.size && info == "":
			open = fence{}
		}
	}
	return strings.Join(lines, "")
}

// fenceOn is the fence line holds, and what follows it on the line, its
// info string; isFence is false where line holds none.
func fenceOn(line string) (f fence, info string, isFence bool) {
	if line == "" || line[0] != '`' && line[0] != '~' {
		return fence{}, "", false
	}
	f = fence{char: line[0], size: len(line) - len(strings.TrimLeft(line, line[:1]))}
	info = strings.TrimSpace(line[f.size:])
	if f.size < 3 || f.char == '`' && strings.Contains(info, "`") {
		return fence{}, "", false
	}
	return f, info, true
}
