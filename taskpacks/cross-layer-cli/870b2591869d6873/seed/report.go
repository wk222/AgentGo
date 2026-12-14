package main

import (
	"fmt"
	"sort"
	"strings"
)

// ServiceCount is how many entries one service has.
type ServiceCount struct {
	Service string
	Count   int
}

// Report is what logq prints about a log.
type Report struct {
	Total     int
	Malformed int
	Levels    map[string]int // only levels that occur
	Top       []ServiceCount // most entries first, ties by name
}

// Summarize counts entries by level and by service and keeps the top services.
func Summarize(entries []Entry, malformed, top int) Report {
	rep := Report{Total: len(entries), Malformed: malformed, Levels: map[string]int{}}
	perService := map[string]int{}
	for _, e := range entries {
		rep.Levels[e.Level]++
		perService[e.Service]++
	}
	for name, n := range perService {
		rep.Top = append(rep.Top, ServiceCount{name, n})
	}
	sort.Slice(rep.Top, func(i, j int) bool {
		if rep.Top[i].Count != rep.Top[j].Count {
			return rep.Top[i].Count > rep.Top[j].Count
		}
		return rep.Top[i].Service < rep.Top[j].Service
	})
	if top >= 0 && len(rep.Top) > top {
		rep.Top = rep.Top[:top]
	}
	return rep
}

// RenderText is the report as logq prints it by default.
func RenderText(rep Report) string {
	var b strings.Builder
	fmt.Fprintf(&b, "entries: %d (malformed: %d)\n", rep.Total, rep.Malformed)
	var parts []string
	for _, l := range Levels {
		if n := rep.Levels[l]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s=%d", l, n))
		}
	}
	fmt.Fprintf(&b, "levels: %s\n", strings.Join(parts, " "))
	b.WriteString("top services:\n")
	for _, sc := range rep.Top {
		fmt.Fprintf(&b, "  %s %d\n", sc.Service, sc.Count)
	}
	return b.String()
}
