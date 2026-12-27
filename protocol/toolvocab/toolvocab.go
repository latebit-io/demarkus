// Package toolvocab names and classifies the mark_* tools.
package toolvocab

import "strings"

// Prefix starts every tool name.
const Prefix = "mark_"

// Class says what a tool does to a store.
type Class struct {
	Write   bool // changes a store
	Store   bool // changes a document store: the write gate's set
	Consult bool
}

// classes is every mark_* tool any surface serves.
var classes = map[string]Class{
	"mark_fetch": {Consult: true}, "mark_explore": {Consult: true}, "mark_lookup": {Consult: true},
	"mark_list": {}, "mark_versions": {}, "mark_worlds": {}, "mark_doctor": {}, "mark_presence": {},
	"mark_publish": {Write: true, Store: true}, "mark_append": {Write: true, Store: true}, "mark_archive": {Write: true, Store: true},
	"mark_curate": {Write: true, Store: true}, "mark_promote": {Write: true, Store: true},
	"mark_host": {}, "mark_host_setup": {Write: true},
}

// Known, StoreWrite and Consult are class table views.
var (
	Known      = set(func(Class) bool { return true })
	StoreWrite = set(func(c Class) bool { return c.Store })
	Consult    = set(func(c Class) bool { return c.Consult })
)

func set(keep func(Class) bool) map[string]bool {
	out := map[string]bool{}
	for name, class := range classes {
		if keep(class) {
			out[name] = true
		}
	}
	return out
}

// ClassOf is the class of a known tool.
func ClassOf(name string) (Class, bool) {
	class, ok := classes[name]
	return class, ok
}

// Suffix finds the known tool a harness-qualified name ends in and returns
// it with what precedes it. The longest name wins and must start the string
// or follow an underscore, so a server named "bookmark" hides no tool.
func Suffix(qualified string) (name, prefix string, ok bool) {
	for known := range classes {
		before, found := strings.CutSuffix(qualified, known)
		if !found || len(known) <= len(name) {
			continue
		}
		if before == "" || strings.HasSuffix(before, "_") {
			name, prefix, ok = known, before, true
		}
	}
	return name, prefix, ok
}
