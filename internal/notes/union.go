package notes

import "strings"

// Union adds to base the tags and non-blank body lines that extra has and
// base lacks, reporting whether anything was added. base keeps its title and
// settings. shortcut: compares whole trimmed lines, so a reworded fact is
// kept in both wordings; upgrade to fact-level matching if that annoys.
func Union(base, extra Note) (Note, bool) {
	have := map[string]bool{}
	for _, l := range strings.Split(base.Body, "\n") {
		have[strings.TrimSpace(l)] = true
	}
	var add []string
	for _, l := range strings.Split(extra.Body, "\n") {
		if t := strings.TrimSpace(l); t != "" && !have[t] {
			have[t] = true
			add = append(add, l)
		}
	}
	tags := map[string]bool{}
	for _, t := range base.Tags {
		tags[t] = true
	}
	changed := len(add) > 0
	for _, t := range extra.Tags {
		if !tags[t] {
			base.Tags = append(base.Tags, t)
			changed = true
		}
	}
	if len(add) > 0 {
		base.Body = strings.TrimRight(base.Body, "\n") + "\n" + strings.Join(add, "\n") + "\n"
	}
	return base, changed
}
