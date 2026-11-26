package apps

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
)

// An app whose port is held by somebody else's program is moved to a free port, and nobody has to edit anything.
//
// The program reads PORT (the supervisor sets it), so the only place the port lives is base_url in the
// declaration. That is what is rewritten. Without this the agent found out the hard way: it adopted the other
// program, called it, got replies for actions its own app does not have, and then edited the port into the
// program's code and the declaration by hand, an edit the program did not need.

var baseURLField = regexp.MustCompile(`("base_url"\s*:\s*")[^"]*(")`)

// moveOffTakenPort picks a free port for the app, writes it into the declaration, and returns the new base URL and
// a sentence for the agent about what happened.
func (s *ProcessAppService) moveOffTakenPort(ctx context.Context, app InnerApp, base, occupant string) (newBase, note string, err error) {
	source := strings.TrimSpace(app.Metadata["app.source"])
	if source == "" {
		return "", "", fmt.Errorf("%s is held by %s and %q has no %s to change; free the port or declare another one", base, occupant, app.Name, AppManifestFileName)
	}
	_, oldPort, err := loopbackAddress(base)
	if err != nil {
		return "", "", err
	}
	used := s.usedPorts(ctx)
	if p, err := strconv.Atoi(oldPort); err == nil {
		used[p] = true
	}
	port, err := choosePort(0, used)
	if err != nil {
		return "", "", fmt.Errorf("%s is held by %s and there is no free port to move %q to: %w", base, occupant, app.Name, err)
	}
	newBase, err = withPort(base, port)
	if err != nil {
		return "", "", err
	}
	if err := rewriteBaseURL(source, newBase); err != nil {
		return "", "", fmt.Errorf("%s is held by %s and the port of %q could not be changed: %w", base, occupant, app.Name, err)
	}
	note = fmt.Sprintf("port %s was held by %s, so %q now runs on port %d: base_url in %s was changed to %s. "+
		"Nothing else needs editing (the program listens on the PORT it is given, whatever its code says).",
		oldPort, occupant, app.Name, port, AppManifestFileName, newBase)
	return newBase, note, nil
}

// withPort returns base with its port replaced.
func withPort(base string, port int) (string, error) {
	u, err := url.Parse(strings.TrimSpace(base))
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("base_url %q is not a URL", base)
	}
	u.Host = net.JoinHostPort(u.Hostname(), strconv.Itoa(port))
	return strings.TrimRight(u.String(), "/"), nil
}

// rewriteBaseURL changes base_url in a declaration file and nothing else in it, so the file keeps its layout and
// whatever the agent put there. A file that does not have exactly one base_url is left as it is.
func rewriteBaseURL(path, newBase string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if n := len(baseURLField.FindAll(raw, -1)); n != 1 {
		return fmt.Errorf("%s has %d base_url fields; change it by hand", path, n)
	}
	out := baseURLField.ReplaceAll(raw, []byte("${1}"+newBase+"${2}"))
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, out, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
