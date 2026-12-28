// Package omarchy embeds the Omarchy bar widget so that the quill binary can install it.
package omarchy

import "embed"

// WidgetID is the plugin ID, and the name of its directory in Files.
const WidgetID = "status.quill"

//go:embed status.quill
var Files embed.FS
