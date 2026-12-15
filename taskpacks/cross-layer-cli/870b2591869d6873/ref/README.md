# logq

`logq` summarizes a log: how many entries, how many per level, and which services log the most.

    logq [-config logq.json] [-top N] [-format text|json] [file ...]

With no file it reads standard input.

## Input

One entry per line: `<RFC3339 time> <LEVEL> <service> <message...>`, for example

    2026-03-01T10:00:00Z INFO api request ok

`LEVEL` is one of `DEBUG`, `INFO`, `WARN`, `ERROR`. A line that is not an entry (too few fields, a time that is not
RFC3339, an unknown level) is counted as malformed and otherwise ignored.

## Output

    entries: 9 (malformed: 2)
    levels: DEBUG=1 INFO=4 WARN=1 ERROR=3
    top services:
      api 4
      db 3
      auth 2

Only levels that occur are listed. Services are ordered by entry count, then by name.

With `-format json` the same report is one line of JSON:

    {"total":9,"malformed":2,"levels":{"DEBUG":1,"INFO":4,"WARN":1,"ERROR":3},"top_services":[{"service":"api","count":4},{"service":"db","count":3},{"service":"auth","count":2}]}

## Options

| Flag | Meaning |
|---|---|
| `-top N` | how many services to list (default 3) |
| `-format text\|json` | output format (default `text`); any other value is an error (exit code 2) |
| `-config path` | the config file (default `logq.json` in the current directory; it is optional unless you name it) |

## Config file

`logq.json` can set the same options. A flag beats the config file, and the config file beats the default.

    {"top": 5, "format": "json"}

An unknown key, an unknown `format` or invalid JSON is an error (exit code 2).

## Exit codes

`0` done, `1` an input file could not be read, `2` bad usage or configuration.
