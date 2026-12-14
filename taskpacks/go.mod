// The anchors are measurement data, not packages of this module: several of them
// are deliberately incomplete or buggy Go trees (a seed must fail to build or test).
// A nested module keeps `go build ./...` and `go test ./...` at the repo root from
// trying to compile them. This file sits outside every anchor directory, so it is
// not part of any canonical tree and cannot change a task id.
module agentgo/taskpacks

go 1.27.0