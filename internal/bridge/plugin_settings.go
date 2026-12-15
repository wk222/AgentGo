package bridge

import (
	"log"
	"sync"

	"agentgo/internal/plugin"
)

// pluginSettingsCache holds the manifest as this process last read it. The manifest is read when a
// plugin is built, and rebuilding a plugin must not mean reading the file again: a reload would then
// depend on the file's current contents in a way the status view cannot explain.
//
// It is a package-level value rather than a field because plugin builders are plain functions
// (rekitPlugin(env) and the like) that do not have the AppService, and threading one through every
// builder to read one map would be more coupling than the setting is worth.
var pluginSettingsCache struct {
	mu       sync.RWMutex
	loaded   bool
	manifest plugin.Manifest
	// err is the manifest's read error, kept so a status view can say why the settings are not the
	// ones someone wrote.
	err error
}

// loadPluginManifest reads the manifest once per process. A second call returns the same value even
// after the file changes on disk: the running composition is the one this process started with.
func loadPluginManifest(dataDir string) (plugin.Manifest, error) {
	pluginSettingsCache.mu.RLock()
	if pluginSettingsCache.loaded {
		m, err := pluginSettingsCache.manifest, pluginSettingsCache.err
		pluginSettingsCache.mu.RUnlock()
		return m, err
	}
	pluginSettingsCache.mu.RUnlock()

	pluginSettingsCache.mu.Lock()
	defer pluginSettingsCache.mu.Unlock()
	if pluginSettingsCache.loaded {
		return pluginSettingsCache.manifest, pluginSettingsCache.err
	}
	m, err := plugin.LoadManifest(plugin.ManifestPath(dataDir))
	if err != nil {
		// Reported once, here, and kept for the status view. A plugin whose settings could not be read
		// runs on its defaults, which is the same behaviour as no settings at all.
		log.Printf("[plugin] settings unavailable: %v", err)
	}
	pluginSettingsCache.manifest = m
	pluginSettingsCache.err = err
	pluginSettingsCache.loaded = true
	return m, err
}

// resetPluginSettingsCache forgets the cached manifest. A test that writes a manifest between two
// plugin builds needs this; production never calls it.
func resetPluginSettingsCache() {
	pluginSettingsCache.mu.Lock()
	defer pluginSettingsCache.mu.Unlock()
	pluginSettingsCache.loaded = false
	pluginSettingsCache.manifest = plugin.Manifest{}
	pluginSettingsCache.err = nil
}

// pluginSettings returns one plugin's settings from the manifest. An absent entry, an unreadable
// manifest and a plugin with no settings are all the same case: an empty map, so every read takes its
// default.
func (s *AppService) pluginSettings(name string) map[string]any {
	if s == nil || s.rt == nil {
		return nil
	}
	m, _ := loadPluginManifest(s.rt.DataDir())
	return m.Settings(name)
}

// PluginSettingsKeys describes the settings this build's plugins understand, and which ones the
// manifest currently sets. It is a lookup table for the person editing plugins.json: a hand-written
// file with a misspelled key does nothing, and nothing says so without this.
//
// Only the plugins that actually read settings appear here. A plugin with none is not listed, because
// listing every plugin with an empty key set says nothing.
func (s *AppService) PluginSettingsKeys() map[string]any {
	known := map[string][]string{
		"rekit":          {"re_home", "allow_dynamic"},
		"browsercontrol": {"browser_path", "private_hosts", "headless"},
	}
	current := map[string]map[string]any{}
	if s != nil && s.rt != nil {
		if m, err := loadPluginManifest(s.rt.DataDir()); err == nil {
			for _, e := range m.Plugins {
				if len(e.Settings) > 0 {
					current[e.Name] = e.Settings
				}
			}
		}
	}
	return map[string]any{
		"known":   known,
		"current": current,
		"note":    "环境变量优先于这里的设置：它是更窄、更临时的覆盖。",
	}
}
