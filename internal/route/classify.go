package route

import (
	"regexp"
	"strings"
)

// Task is the type of a turn. It names what the turn asks for, and the outcome
// log scores a brain for each type apart.
type Task string

const (
	TaskBuild Task = "build" // run a build, the tests, or a check
	TaskEdit  Task = "edit"  // change files
	TaskChat  Task = "chat"  // answer, explain, discuss
)

// Classify guesses a request's task type from its words. tmk's `classify_task`
// (tmk/brains.py) did the same to tell vision, build, ui, and command apart.
// omabrain keeps the idea (a cheap keyword guess that keeps unlike turns apart
// in the log) and changes the types to the three the quality signal can grade:
// vision is a need of the input, not a task, and ui and command are edits.
//
// The rules, in order:
//  1. A request that opens with a question or reading word (what, why, how,
//     explain, show, review, ...) is chat, after a polite opening such as "can
//     you", unless a later sentence starts with an order (orderVerbs): "Review
//     the notes. Fix these on the same branch" asks for a fix, whatever its
//     first word.
//  2. A request that names a build, a test run, a compile, a lint, or a check
//     is build. "build me a tool" creates something, so it is not.
//  3. A request with a verb that changes files (add, fix, change, write, ...) is edit.
//  4. Anything else is chat.
//
// A wrong guess only costs a less exact score, so the rules stay few.
func Classify(text string) Task {
	t := strings.ToLower(strings.TrimSpace(text))
	t = polite.ReplaceAllString(t, "")
	if chatLead.MatchString(t) && !laterOrder(t) {
		return TaskChat
	}
	if buildWords.MatchString(buildMake.ReplaceAllString(t, " ")) {
		return TaskBuild
	}
	if editWords.MatchString(t) {
		return TaskEdit
	}
	return TaskChat
}

var (
	polite = regexp.MustCompile(`^(?:(?:please|hey|ok|okay|now|then|and)[ ,]+|(?:can|could|would|will) you(?: please)?[ ,]+|i(?: would|'d) like you to[ ,]+|i want you to[ ,]+)+`)

	chatLead = regexp.MustCompile(`^(?:what|why|how|where|when|which|who|whose|is|are|was|were|does|do|did|should|explain|describe|show|list|tell|summari[sz]e|review|compare|find out|look at|read)\b`)

	// changeVerbs are the verbs that change or make files. editWords is made
	// of them, and orderVerbs adds the ones that run work. This is the one
	// list of verbs: add a verb here.
	changeVerbs = `add|change|edit|fix|update|rename|replace|remove|delete|refactor|write|create|implement|modify|move|insert|rewrite|patch|make|build|set|use|convert|extract|split|merge|clean|simplify|port|migrate|commit`
	orderVerbs  = changeVerbs + `|rebuild|run|compile|test|lint|install|revert|apply`

	// orderStart finds a sentence after the first that opens with an order:
	// after . ! ? : ; a line break or "then", past a list number and a polite word.
	orderStart = regexp.MustCompile(`(?:[.!?:;]\s+|\n\s*|\bthen\s+)(?:(?:\d+[.)]|[-*])\s+)?(?:(?:please|now|also|and)[ ,]+)*(?:` + orderVerbs + `)\b`)

	// "build me a tool" and "build a new feature" create; they do not run a build.
	buildMake = regexp.MustCompile(`\bbuild(?:ing)? (?:me |us )?(?:a|an|the|some|new)\b`)

	buildWords = regexp.MustCompile(`\b(?:builds?|rebuild|compile|compiles|compiling|tests?|testing|lint|linter|ci|pytest|` +
		`go (?:build|test|vet)|make (?:test|check|all)|npm (?:test|run build)|cargo (?:build|test|check)|check\.sh)\b`)

	editWords = regexp.MustCompile(`\b(?:` + changeVerbs + `)\b`)
)

// laterOrder reports whether a sentence of t after its first opens with an
// order: one that follows a question or a reading word.
func laterOrder(t string) bool { return orderStart.MatchString(t) }
