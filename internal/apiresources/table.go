package apiresources

import (
	"fmt"
	"sort"
	"strings"
)

// Source records where a table entry's label came from.
type Source string

const (
	// SourceStatic is the built-in table.
	SourceStatic Source = "static"
	// SourceCLI is a --set-api-resource flag.
	SourceCLI Source = "cli"
	// SourceEnv is the API_RESOURCE_OVERRIDES environment variable.
	SourceEnv Source = "env"
	// SourceDefault is returned by Lookup when no entry matches.
	SourceDefault Source = "default"
)

// Step is one assignment of a label to an entry.
type Step struct {
	Source Source `yaml:"source"`
	Label  Label  `yaml:"label"`
}

// Entry is one row of the table.
type Entry struct {
	Key    Key
	Label  Label
	Source Source
	// Chain lists every assignment to this entry, oldest first.
	Chain []Step
}

// StaticEntry is one built-in row, written as a key string.
type StaticEntry struct {
	Key   string
	Label Label
}

// Table maps API resource keys (possibly with wildcards) to labels.
type Table struct {
	entries     map[Key]*Entry
	staticKnown map[Key]bool
}

// NewTable builds a table from static entries. It panics on an invalid or
// duplicate key, as these are programming errors in the built-in table.
func NewTable(static []StaticEntry) *Table {
	t := &Table{entries: map[Key]*Entry{}, staticKnown: map[Key]bool{}}
	for _, s := range static {
		k, err := ParseKey(s.Key)
		if err != nil {
			panic(fmt.Sprintf("static API resource table: %v", err))
		}
		if _, dup := t.entries[k]; dup {
			panic(fmt.Sprintf("static API resource table: duplicate key %q", k))
		}
		t.entries[k] = &Entry{
			Key:    k,
			Label:  s.Label,
			Source: SourceStatic,
			Chain:  []Step{{Source: SourceStatic, Label: s.Label}},
		}
		if s.Label == Known {
			t.staticKnown[k] = true
		}
	}
	return t
}

// NewDefaultTable builds a table from DefaultEntries.
func NewDefaultTable() *Table {
	return NewTable(DefaultEntries)
}

// Set applies one "<key>=<label>" override. Only keys that are statically
// known may be labeled known.
func (t *Table) Set(raw string, source Source) error {
	rawKey, rawLabel, ok := strings.Cut(raw, "=")
	if !ok {
		return fmt.Errorf("invalid override %q: expected <key>=<label>", raw)
	}
	k, err := ParseKey(strings.TrimSpace(rawKey))
	if err != nil {
		return fmt.Errorf("override %q: %w", raw, err)
	}
	l, err := ParseLabel(strings.TrimSpace(rawLabel))
	if err != nil {
		return fmt.Errorf("override %q: %w", raw, err)
	}
	if l == Known && !t.staticKnown[k] {
		return fmt.Errorf("override %q: only resources the sensor maps can be labeled known", raw)
	}
	e, exists := t.entries[k]
	if !exists {
		e = &Entry{Key: k}
		t.entries[k] = e
	}
	e.Label = l
	e.Source = source
	e.Chain = append(e.Chain, Step{Source: source, Label: l})
	return nil
}

// SetAll applies overrides in order and stops at the first error.
func (t *Table) SetAll(raws []string, source Source) error {
	for _, raw := range raws {
		if err := t.Set(raw, source); err != nil {
			return err
		}
	}
	return nil
}

// ParseOverrideList splits a comma-separated override list, trimming
// whitespace and dropping empty segments.
func ParseOverrideList(raw string) []string {
	var out []string
	for _, s := range strings.Split(raw, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// Lookup classifies a concrete (wildcard-free) key using the most specific
// matching entry. Without a match it returns (Reported, SourceDefault).
func (t *Table) Lookup(k Key) (Label, Source) {
	var best *Entry
	for _, e := range t.entries {
		if !e.Key.matches(k) {
			continue
		}
		if best == nil || e.Key.rank() < best.Key.rank() {
			best = e
		}
	}
	if best == nil {
		return Reported, SourceDefault
	}
	return best.Label, best.Source
}

// Entries returns copies of all entries sorted by key string.
func (t *Table) Entries() []Entry {
	out := make([]Entry, 0, len(t.entries))
	for _, e := range t.entries {
		c := *e
		c.Chain = append([]Step(nil), e.Chain...)
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key.String() < out[j].Key.String() })
	return out
}
