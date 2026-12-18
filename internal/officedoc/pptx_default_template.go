package officedoc

import "strings"

// defaultTemplate is the built-in template create_pptx builds on when the caller names neither a template nor a
// theme. A build without that template (the file is only in the executable if it was in builtin_tpl/) builds plain
// generated slides, as before. Tests clear it.
var defaultTemplate = "builtin:mobile"

// templateRef is the template a create_pptx call builds on: the one it names, the default one, or none. "none" and
// a theme both ask for plain generated slides.
func templateRef(in createPptxInput) string {
	ref := strings.TrimSpace(in.Template)
	switch {
	case strings.EqualFold(ref, "none"):
		return ""
	case ref != "":
		return ref
	case strings.TrimSpace(in.Theme) != "" || defaultTemplate == "":
		return ""
	}
	if _, _, err := readBuiltin(defaultTemplate); err != nil {
		return ""
	}
	return defaultTemplate
}
