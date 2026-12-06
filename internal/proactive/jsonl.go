package proactive

import (
	"bytes"
	"os"
	"path/filepath"
)

// The two files this package keeps (observations and deliveries) are both
// append-only JSON lines. The helpers are lock-free: the owner of the file holds
// its own mutex across whatever sequence it needs, which is what lets
// Store.RecordOnce check-then-append without a window between the two.

// appendLine adds one record to a JSONL file. When maxBytes > 0 and the file
// has grown past it, the file is first rotated to path+".1" (replacing an older
// one), so a long-lived process keeps a bounded amount of history without any
// cleanup job. A rotation that fails (another process holds the file open on
// Windows) is not an error: the next append simply tries again.
func appendLine(path string, line []byte, maxBytes int64) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if maxBytes > 0 {
		if fi, err := os.Stat(path); err == nil && fi.Size() >= maxBytes {
			_ = os.Remove(path + ".1")
			_ = os.Rename(path, path+".1")
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	// One Write call per record: O_APPEND makes that atomic enough that two
	// processes sharing a data dir interleave whole lines, never halves.
	buf := make([]byte, 0, len(line)+1)
	buf = append(append(buf, line...), '\n')
	if _, err := f.Write(buf); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// readLines returns the non-empty lines of path+".1" and then path, oldest
// first. A missing file is not an error. A half-written last line (a process
// killed mid-write) comes back as a line and fails to decode at the caller,
// which skips it: damaged tails are the expected failure, not corruption.
func readLines(path string) ([][]byte, error) {
	var out [][]byte
	for _, p := range []string{path + ".1", path} {
		data, err := os.ReadFile(p)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		for _, line := range bytes.Split(data, []byte{'\n'}) {
			if line = bytes.TrimSpace(line); len(line) > 0 {
				out = append(out, line)
			}
		}
	}
	return out, nil
}
