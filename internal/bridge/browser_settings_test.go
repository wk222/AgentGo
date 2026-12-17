package bridge

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agentgo/internal/hostgrant"
)

func TestNormalizeBrowserHosts(t *testing.T) {
	ok := map[string]string{
		"":                              "",
		"oa.corp":                       "oa.corp",
		"OA.Corp.":                      "oa.corp",
		"10.1.2.3, 10.1.2.4":            "10.1.2.3,10.1.2.4",
		"http://oa.corp:8080/login?x=1": "oa.corp",
		"oa.corp:8443/path":             "oa.corp",
		"a.corp；b.corp，c.corp\nd.corp  a.corp": "a.corp,b.corp,c.corp,d.corp",
		"https://[fd00::1]:9000/":              "fd00::1",
		"fd00::2":                              "fd00::2",
		"gongdan_sys":                          "gongdan_sys",
	}
	for in, want := range ok {
		got, err := normalizeBrowserHosts(in)
		if err != nil || got != want {
			t.Errorf("normalize(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"*.corp", "oa.*", "bad host!", "http://", "a/b c$d"} {
		if got, err := normalizeBrowserHosts(in); err == nil {
			t.Errorf("normalize(%q) = %q, want an error", in, got)
		}
	}
}

func TestCleanBrowserPath(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "browser.exe")
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got, err := cleanBrowserPath(`  "` + exe + `"  `); err != nil || got != exe {
		t.Errorf("quoted path = %q, %v", got, err)
	}
	if got, err := cleanBrowserPath(""); err != nil || got != "" {
		t.Errorf("empty path = %q, %v", got, err)
	}
	if _, err := cleanBrowserPath(filepath.Join(dir, "missing.exe")); err == nil {
		t.Error("a missing file was accepted")
	}
	if _, err := cleanBrowserPath(dir); err == nil || !strings.Contains(err.Error(), "文件夹") {
		t.Errorf("a folder was accepted: %v", err)
	}
}

func TestBrowserSettingsSurviveARestartButLauncherPathWins(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "qax.exe")
	if err := os.WriteFile(exe, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := saveBrowserSettings(dir, BrowserSettings{Path: exe, PrivateHosts: "oa.corp,10.0.0.5"}); err != nil {
		t.Fatal(err)
	}
	defer hostgrant.Default.Replace(nil)
	defer hostgrant.Default.OnChange(nil)

	// A fresh process: nothing set, so the saved values are used.
	t.Setenv("AGENTGO_BROWSER_PATH", "")
	if err := loadBrowserSettings(dir); err != nil {
		t.Fatal(err)
	}
	if got := currentBrowserSettings(); got.Path != exe || got.PrivateHosts != "10.0.0.5,oa.corp" {
		t.Fatalf("loaded %+v", got)
	}

	// A launcher that set the path itself is not overridden by the saved file.
	t.Setenv("AGENTGO_BROWSER_PATH", "/launcher/chrome")
	if err := loadBrowserSettings(dir); err != nil {
		t.Fatal(err)
	}
	if got := currentBrowserSettings(); got.Path != "/launcher/chrome" {
		t.Fatalf("launcher path was overridden: %+v", got)
	}
}

// Approving the first visit to a host adds it to the list and saves it, keeping the saved browser path: the person
// is never asked about that host again, also after a restart.
func TestAnApprovedHostIsSavedAndKeepsTheSavedPath(t *testing.T) {
	dir := t.TempDir()
	if err := saveBrowserSettings(dir, BrowserSettings{Path: "C:/qax.exe"}); err != nil {
		t.Fatal(err)
	}
	defer hostgrant.Default.Replace(nil)
	defer hostgrant.Default.OnChange(nil)
	t.Setenv("AGENTGO_BROWSER_PATH", "")
	if err := loadBrowserSettings(dir); err != nil {
		t.Fatal(err)
	}

	hostgrant.Default.Grant("OA.corp")

	saved, err := readBrowserSettings(dir)
	if err != nil || saved.PrivateHosts != "oa.corp" || saved.Path != "C:/qax.exe" {
		t.Fatalf("saved %+v, %v", saved, err)
	}
	hostgrant.Default.Replace(nil)
	if err := loadBrowserSettings(dir); err != nil {
		t.Fatal(err)
	}
	if !hostgrant.Default.Allowed("oa.corp") {
		t.Fatal("an approved host was asked about again after a restart")
	}
}

func TestSetBrowserSettingsRefusesBadInputWithoutSaving(t *testing.T) {
	s := &AppService{rt: (&Runtime{dataDir: t.TempDir()}).bindProactive()}
	r := s.SetBrowserSettings("", "*.corp")
	if r["success"] != false || r["field"] != "private_hosts" {
		t.Fatalf("wildcard accepted: %v", r)
	}
	r = s.SetBrowserSettings(filepath.Join(t.TempDir(), "nope.exe"), "oa.corp")
	if r["success"] != false || r["field"] != "path" {
		t.Fatalf("missing browser accepted: %v", r)
	}
	if _, err := os.Stat(filepath.Join(s.rt.dataDir, browserSettingsFile)); err == nil {
		t.Fatal("a rejected save still wrote the file")
	}
}

// Where the page is shown is saved with the other browser choices, survives saving the path and hosts, and is read
// back after a restart; the default is the task page's tab.
func TestWhereThePageIsShownIsSavedAndKeptWhenOtherSettingsChange(t *testing.T) {
	dir := t.TempDir()
	s := &AppService{rt: (&Runtime{dataDir: dir}).bindProactive()}
	defer hostgrant.Default.Replace(nil)
	defer hostgrant.Default.OnChange(nil)
	defer setBrowserWindow("")
	setBrowserWindow("")
	if browserWindow() != browserInPanel {
		t.Fatal("the default must be the panel")
	}
	if r := s.SetBrowserWindow("tab"); r["success"] != false {
		t.Fatalf("an unknown place was accepted: %v", r)
	}
	if r := s.SetBrowserWindow(browserInWindow); r["success"] != true || r["window"] != browserInWindow {
		t.Fatalf("%v", r)
	}
	if r := s.SetBrowserSettings("", "oa.corp"); r["success"] != true || r["window"] != browserInWindow {
		t.Fatalf("saving the hosts lost the window choice: %v", r)
	}
	saved, err := readBrowserSettings(dir)
	if err != nil || saved.Window != browserInWindow || saved.PrivateHosts != "oa.corp" {
		t.Fatalf("%+v %v", saved, err)
	}
	setBrowserWindow("")
	if err := loadBrowserSettings(dir); err != nil {
		t.Fatal(err)
	}
	if browserWindow() != browserInWindow {
		t.Fatal("the choice was not read back")
	}
}
