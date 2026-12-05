package views

import (
	"cloudflare-speedtest/internal/app"

	"gioui.org/layout"
)

// TabID identifies the active workspace view in the navigation rail.
type TabID int

const (
	TabWorkbench TabID = iota
	TabCensus
	TabManualVerify
	TabSettings
)

// Host provides decoupled UI shell services to individual workspace views.
type Host interface {
	Service() *app.Service
	Snapshot() app.StateSnapshot
	ShowToast(msg string, isError bool)
	CopyToClipboard(gtx layout.Context, text, toastMsg string)
	NavigateTo(tab TabID)
	FillManualVerify(ips []string)
	SetThemeMode(mode string)
	OpenDCPicker()
	SyncConfigViews()
	RunAsync(work func() error, done func(error))
	// PostUI schedules widget and navigation updates from independent workers.
	PostUI(func())
	Invalidate()
}
