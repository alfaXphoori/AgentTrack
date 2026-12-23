module github.com/alfaXphoori/AgentTrack

go 1.26.0

toolchain go1.26.12

require (
	github.com/creack/pty v1.1.24
	github.com/gdamore/tcell/v2 v2.13.10
	github.com/gofrs/flock v0.13.2
	github.com/pkoukk/tiktoken-go v0.1.8
	github.com/rivo/tview v0.42.0
	golang.org/x/term v0.48.0
)

require (
	github.com/dlclark/regexp2 v1.12.0 // indirect
	github.com/gdamore/encoding v1.0.1 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/lucasb-eyer/go-colorful v1.4.1 // indirect
	github.com/rivo/uniseg v0.4.7 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.44.0 // indirect
)

// Versions published before the version numbering was reset; v0.15.0 and
// later supersede them.
retract (
	[v0.13.0, v0.14.4]
	[v0.1.0, v0.1.1]
)
