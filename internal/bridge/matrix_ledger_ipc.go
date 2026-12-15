package bridge

// MatrixKernelLedger renders the App Matrix kernel ledger for the CLI.
//
// It is on AppService rather than Runtime because that is the surface the CLI
// backend already holds, and because the kernel is built on first use: asking
// for the ledger before any capability event has arrived must answer "nothing
// has run yet", not fail.
func (s *AppService) MatrixKernelLedger(format string, limit int) (string, error) {
	if s == nil || s.rt == nil {
		return "", nil
	}
	return s.rt.MatrixLedger(format, limit)
}
