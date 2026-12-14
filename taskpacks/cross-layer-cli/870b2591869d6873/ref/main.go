package main

import (
	"flag"
	"fmt"
	"io"
	"os"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// isSet reports whether the flag was given on the command line, as opposed to holding its default.
func isSet(fs *flag.FlagSet, name string) bool {
	set := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			set = true
		}
	})
	return set
}

// run is the whole program; it returns the exit code. Exit codes: 0 done, 1 could not read the input, 2 bad usage
// or configuration.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("logq", flag.ContinueOnError)
	fs.SetOutput(stderr)
	configPath := fs.String("config", "logq.json", "config file (optional unless named here)")
	top := fs.Int("top", 0, "how many services to list (default 3, or the config's top)")
	format := fs.String("format", "", "output format: text or json (default text, or the config's format)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	cfg, err := LoadConfig(*configPath, isSet(fs, "config"))
	if err != nil {
		fmt.Fprintf(stderr, "logq: %v\n", err)
		return 2
	}
	if isSet(fs, "top") {
		cfg.Top = *top
	}
	if isSet(fs, "format") {
		cfg.Format = *format
	}
	if err := ValidateFormat(cfg.Format); err != nil {
		fmt.Fprintf(stderr, "logq: %v\n", err)
		return 2
	}

	in := stdin
	if fs.NArg() > 0 {
		var readers []io.Reader
		for _, name := range fs.Args() {
			f, err := os.Open(name)
			if err != nil {
				fmt.Fprintf(stderr, "logq: %v\n", err)
				return 1
			}
			defer f.Close()
			readers = append(readers, f)
		}
		in = io.MultiReader(readers...)
	}

	entries, malformed := ParseLog(in)
	rep := Summarize(entries, malformed, cfg.Top)
	if cfg.Format == "json" {
		fmt.Fprint(stdout, RenderJSON(rep))
	} else {
		fmt.Fprint(stdout, RenderText(rep))
	}
	return 0
}
