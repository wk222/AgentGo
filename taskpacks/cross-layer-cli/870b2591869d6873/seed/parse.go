package main

import (
	"bufio"
	"io"
	"strings"
	"time"
)

// Levels in the order a report lists them.
var Levels = []string{"DEBUG", "INFO", "WARN", "ERROR"}

// Entry is one parsed log line: "<RFC3339 time> <LEVEL> <service> <message...>".
type Entry struct {
	Time    time.Time
	Level   string
	Service string
	Message string
}

func knownLevel(s string) bool {
	for _, l := range Levels {
		if l == s {
			return true
		}
	}
	return false
}

// ParseLine parses one line. ok is false for a line that is not a log entry: fewer than three fields, a time that
// is not RFC3339, or a level that is not one of Levels.
func ParseLine(line string) (e Entry, ok bool) {
	fields := strings.Fields(line)
	if len(fields) < 3 {
		return Entry{}, false
	}
	t, err := time.Parse(time.RFC3339, fields[0])
	if err != nil || !knownLevel(fields[1]) {
		return Entry{}, false
	}
	return Entry{Time: t, Level: fields[1], Service: fields[2], Message: strings.Join(fields[3:], " ")}, true
}

// ParseLog reads every line of r. Lines that are not entries are counted, not reported one by one.
func ParseLog(r io.Reader) (entries []Entry, malformed int) {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if e, ok := ParseLine(line); ok {
			entries = append(entries, e)
		} else {
			malformed++
		}
	}
	return entries, malformed
}
