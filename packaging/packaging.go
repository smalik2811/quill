// Package packaging embeds the system integration files so that `quill install`
// and distribution packages use the same copies.
package packaging

import _ "embed"

var (
	//go:embed 99-quill.rules
	UdevRules []byte
	//go:embed quill.sysusers
	Sysusers []byte
	//go:embed quill.modules-load
	ModulesLoad []byte
	//go:embed quill.service
	Service []byte
	//go:embed quill-session.service
	SessionService []byte
)
