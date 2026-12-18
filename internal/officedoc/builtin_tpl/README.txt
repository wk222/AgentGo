Built-in PowerPoint templates (create_pptx / inspect_pptx: "builtin:<name>")
==========================================================================

Every *.pptx / *.potx in this folder is compiled into the AgentGo executable
(go:embed). The file name without its extension is the template name:
mobile.pptx is used as  template: "builtin:mobile".

Committed here: this README and mobile.pptx (the China Mobile deck: masters,
layouts, background art and logo only; no text, no names). Any other template
is NOT committed (see .gitignore) because it carries a company's logo and art.
A build without a template answers "none in this build" for builtin:<name>.

The default
-----------

create_pptx without "template" builds on builtin:mobile when this build has it
(defaultTemplate in pptx_default_template.go). "theme" or template:"none" asks
for plain slides; a named template wins over the default. When the build has no
mobile.pptx the deck is built from plain slides.

Making one from a company deck
------------------------------

    $env:BUILTIN_TPL_SRC    = 'D:\path\to\company-deck.pptx'
    $env:BUILTIN_TPL_NAME   = 'company'     # optional, default "company"
    $env:BUILTIN_TPL_SLIDES = '2'           # optional: keep only the layouts of the first N sample slides
    go test ./internal/officedoc -run TestMakeBuiltinTemplate -count=1 -v

This keeps the masters, layouts, themes and the logo/art they use, byte for
byte. It removes the deck's content: every slide is replaced by an empty one on
the same layout (so the default cover and content layouts still follow the
original), and notes, charts, photos, comment authors, revision history and
document properties are dropped.

BUILTIN_TPL_SLIDES also drops the layouts the kept sample slides do not use,
with the pictures only those layouts carried (mobile.pptx: 8.7 MB -> 0.9 MB,
from the first two slides of the source deck).

A cover whose title is a plain text box on the sample slide (no title
placeholder in its layout) is made into a real cover layout: the text frames
of sample slide 1 become the title and subtitle placeholders, with their
position and look.

Rebuild AgentGo afterwards (scripts/release-win7.ps1 does).
