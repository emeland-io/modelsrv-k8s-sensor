package apiresources

import (
	"fmt"
	"io"
	"text/tabwriter"

	"gopkg.in/yaml.v3"
)

// Format selects the output of Write.
type Format string

const (
	FormatTable Format = "table"
	FormatYAML  Format = "yaml"
)

// ParseFormat parses "table" or "yaml".
func ParseFormat(raw string) (Format, error) {
	switch f := Format(raw); f {
	case FormatTable, FormatYAML:
		return f, nil
	}
	return "", fmt.Errorf("invalid output format %q: expected table or yaml", raw)
}

// Write prints every table entry, sorted by key.
func Write(w io.Writer, t *Table, f Format) error {
	switch f {
	case FormatTable:
		return writeTable(w, t)
	case FormatYAML:
		return writeYAML(w, t)
	}
	return fmt.Errorf("unsupported output format %q", f)
}

func writeTable(w io.Writer, t *Table) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	// Write errors are sticky in tabwriter and returned by Flush.
	_, _ = fmt.Fprintln(tw, "GROUP\tVERSION\tRESOURCE\tLABEL\tSOURCE")
	for _, e := range t.Entries() {
		group := e.Key.Group
		if group == "" {
			group = "core"
		}
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", group, e.Key.Version, e.Key.Resource, e.Label, e.Source)
	}
	return tw.Flush()
}

type yamlEntry struct {
	Key       string `yaml:"key"`
	Group     string `yaml:"group"`
	Version   string `yaml:"version"`
	Resource  string `yaml:"resource"`
	Label     Label  `yaml:"label"`
	Source    Source `yaml:"source"`
	Overrides []Step `yaml:"overrides"`
}

func writeYAML(w io.Writer, t *Table) error {
	entries := t.Entries()
	out := make([]yamlEntry, 0, len(entries))
	for _, e := range entries {
		out = append(out, yamlEntry{
			Key:       e.Key.String(),
			Group:     e.Key.Group,
			Version:   e.Key.Version,
			Resource:  e.Key.Resource,
			Label:     e.Label,
			Source:    e.Source,
			Overrides: e.Chain,
		})
	}
	enc := yaml.NewEncoder(w)
	enc.SetIndent(2)
	if err := enc.Encode(out); err != nil {
		return err
	}
	return enc.Close()
}
