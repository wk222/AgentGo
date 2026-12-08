package config

import (
	"os"
	"strings"
)

// Extension settings live in one generic namespace instead of one kernel flag
// per extension: AGENTGO_EXT_<ID>_<KEY>. This file is the single declaration
// point for that namespace; internal/extension reads through here.

func extensionEnvPart(s string) string {
	r := strings.NewReplacer("-", "_", ".", "_")
	return strings.ToUpper(r.Replace(s))
}

// ExtensionEnvName maps an extension id and key to its environment variable.
func ExtensionEnvName(id, key string) string {
	name := "AGENTGO_EXT_" + extensionEnvPart(id)
	if k := extensionEnvPart(key); k != "" {
		name += "_" + k
	}
	return name
}

// ExtensionEnv reads one namespaced extension setting.
func ExtensionEnv(id, key, def string) string {
	if v := strings.TrimSpace(os.Getenv(ExtensionEnvName(id, key))); v != "" {
		return v
	}
	return def
}

// ExtensionEnabled reports whether an extension may start:
// AGENTGO_EXT_<ID> set to 0/false/off/no disables it.
func ExtensionEnabled(id string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(ExtensionEnvName(id, "")))) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}
