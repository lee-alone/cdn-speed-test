package ui

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"cloudflare-speedtest/internal/app"
	"cloudflare-speedtest/internal/ui/platform"
	"cloudflare-speedtest/internal/ui/theme"
	"cloudflare-speedtest/internal/ui/views"
	"cloudflare-speedtest/internal/ui/widgets"

	gioapp "gioui.org/app"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// Shell hosts the Gio desktop window, navigation shell, and reactive state loop.
type Shell struct {
	svc    *app.Service
	win    *gioapp.Window
	theme  *theme.AppTheme
	tab    atomic.Int32
	navBtn [4]widget.Clickable

	backToWorkbenchBtn widget.Clickable
	stopBtn            widget.Clickable
	exportBtn          widget.Clickable
	clearBtn           widget.Clickable
	updateDataBtn      widget.Clickable
	themeToggle        widget.Clickable

	workbench      *views.WorkbenchView
	census         *views.CensusView
	manualVerify   *views.ManualVerifyView
	settings       *views.SettingsView
	exportModal    *views.ExportModal
	dcPickerModal  *views.DCPickerModal
	actions        *actionQueue
	snapshotWake   chan struct{}
	diskSyncQueued bool

	snapMu      sync.RWMutex
	snapshot    app.StateSnapshot
	wasTesting  bool
	updating    bool
	toastMu     sync.Mutex
	toastMsg    string
	toastErr    bool
	toastExpire time.Time
}

func newShell(svc *app.Service, win *gioapp.Window) (*Shell, func()) {
	cfg := svc.GetConfig()
	mode := cfg.UI.Theme
	if mode != "light" {
		mode = "dark"
	}

	sh := &Shell{
		svc:           svc,
		win:           win,
		theme:         theme.New(mode),
		workbench:     views.NewWorkbenchView(),
		census:        views.NewCensusView(),
		manualVerify:  views.NewManualVerifyView(),
		settings:      views.NewSettingsView(),
		exportModal:   &views.ExportModal{},
		dcPickerModal: views.NewDCPickerModal(),
		snapshot:      svc.GetSnapshot(),
	}
	sh.tab.Store(int32(views.TabWorkbench))
	sh.actions = newActionQueue(sh.Invalidate)
	sh.snapshotWake = make(chan struct{}, 1)
	stopSnapshots := make(chan struct{})
	snapshotsDone := make(chan struct{})
	go func() {
		defer close(snapshotsDone)
		for {
			select {
			case <-stopSnapshots:
				return
			case <-sh.snapshotWake:
				sh.refreshSnapshot()
				sh.Invalidate()
			}
			// Coalesce bursts of probe progress into at most 20 UI updates/sec.
			timer := time.NewTimer(50 * time.Millisecond)
			select {
			case <-stopSnapshots:
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	}()

	unsub := svc.Subscribe(func() {
		sh.requestSnapshot()
	})
	return sh, func() {
		unsub()
		sh.actions.close()
		close(stopSnapshots)
		<-snapshotsDone
	}
}

// Run launches the native Gio desktop window and blocks until the user closes it.
func Run(svc *app.Service) error {
	win := new(gioapp.Window)
	win.Option(
		gioapp.Title("Cloudflare IP 优选测速"),
		gioapp.Size(unit.Dp(1260), unit.Dp(820)),
		gioapp.MinSize(unit.Dp(960), unit.Dp(620)),
	)

	sh, unsub := newShell(svc, win)
	defer unsub()

	// Ensure initial missing files warning is surfaced politely if any.
	if len(sh.snapshot.MissingFiles) > 0 {
		sh.ShowToast("检测到缺失数据文件，可点击底部“更新数据”下载", true)
	}

	var ops op.Ops
	for {
		switch e := win.Event().(type) {
		case gioapp.DestroyEvent:
			if svc.IsTesting() {
				svc.StopTest()
			}
			return e.Err
		case gioapp.FrameEvent:
			gtx := gioapp.NewContext(&ops, e)
			sh.layout(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

func (sh *Shell) refreshSnapshot() {
	snap := sh.svc.GetSnapshot()
	sh.snapMu.Lock()
	sh.snapshot = snap
	sh.snapMu.Unlock()
}

func (sh *Shell) requestSnapshot() {
	select {
	case sh.snapshotWake <- struct{}{}:
	default:
	}
}

// Service implements views.Host.
func (sh *Shell) Service() *app.Service { return sh.svc }

// Snapshot implements views.Host.
func (sh *Shell) Snapshot() app.StateSnapshot {
	sh.snapMu.RLock()
	defer sh.snapMu.RUnlock()
	return sh.snapshot
}

// Invalidate implements views.Host.
func (sh *Shell) Invalidate() {
	if sh.win != nil {
		sh.win.Invalidate()
	}
}

// NavigateTo implements views.Host.
func (sh *Shell) NavigateTo(tab views.TabID) {
	sh.tab.Store(int32(tab))
	if !sh.diskSyncQueued {
		sh.diskSyncQueued = true
		sh.RunAsync(func() error {
			sh.svc.SyncDiskChanges()
			sh.requestSnapshot()
			return nil
		}, func(err error) {
			sh.diskSyncQueued = false
		})
	}
	if tab == views.TabCensus {
		sh.census.EnsureLoaded(sh)
	} else if tab == views.TabManualVerify {
		sh.manualVerify.EnsureLoaded(sh)
	} else if tab == views.TabSettings {
		if !sh.settings.Initialized() {
			sh.settings.LoadFromConfig(sh.svc.GetConfig())
		} else {
			sh.settings.SyncTheme(sh.theme.Mode)
		}
	}
	sh.Invalidate()
}

// FillManualVerify implements views.Host.
func (sh *Shell) FillManualVerify(ips []string) {
	sh.manualVerify.SetInputIPs(ips)
}

// OpenDCPicker implements views.Host.
func (sh *Shell) OpenDCPicker() {
	if sh.dcPickerModal != nil {
		sh.dcPickerModal.Open(sh)
	}
}

// SyncConfigViews implements views.Host.
func (sh *Shell) SyncConfigViews() {
	if sh.settings.Initialized() {
		sh.settings.SyncProfile(sh.svc.GetConfig())
	}
	sh.Invalidate()
}

// SetThemeMode implements views.Host.
func (sh *Shell) SetThemeMode(mode string) {
	if mode != "light" {
		mode = "dark"
	}
	sh.theme.SetMode(mode)
	sh.settings.SyncTheme(mode)
	sh.RunAsync(func() error { return sh.svc.SetTheme(mode) }, func(err error) {
		if err != nil {
			sh.ShowToast("保存主题设置失败: "+err.Error(), true)
		}
	})
	sh.Invalidate()
}

// CopyToClipboard implements views.Host.
func (sh *Shell) CopyToClipboard(gtx layout.Context, text, toastMsg string) {
	platform.CopyText(gtx, text)
	sh.ShowToast(toastMsg, false)
}

// ShowToast implements views.Host.
func (sh *Shell) ShowToast(msg string, isError bool) {
	sh.toastMu.Lock()
	sh.toastMsg = msg
	sh.toastErr = isError
	sh.toastExpire = time.Now().Add(3 * time.Second)
	sh.toastMu.Unlock()
	sh.Invalidate()

	go func() {
		time.Sleep(3100 * time.Millisecond)
		sh.Invalidate()
	}()
}

func (sh *Shell) handleGlobalActions(gtx layout.Context, snap app.StateSnapshot) {
	navTabs := []views.TabID{views.TabWorkbench, views.TabCensus, views.TabManualVerify, views.TabSettings}
	for i := range sh.navBtn {
		if sh.navBtn[i].Clicked(gtx) {
			sh.NavigateTo(navTabs[i])
		}
	}

	if sh.themeToggle.Clicked(gtx) {
		next := "light"
		if sh.theme.Mode == "light" {
			next = "dark"
		}
		sh.SetThemeMode(next)
		gtx.Execute(op.InvalidateCmd{})
	}

	if sh.backToWorkbenchBtn.Clicked(gtx) {
		sh.NavigateTo(views.TabWorkbench)
	}

	if sh.stopBtn.Clicked(gtx) && snap.Testing {
		sh.svc.StopTest()
		sh.ShowToast("正在停止测试...", false)
	}

	if sh.exportBtn.Clicked(gtx) {
		sh.exportModal.Open(sh.workbench.QualifiedOnly())
		gtx.Execute(op.InvalidateCmd{})
	}

	if sh.clearBtn.Clicked(gtx) && !snap.Testing {
		go func() {
			if err := sh.svc.ClearResults(); err != nil {
				sh.ShowToast(err.Error(), true)
			} else {
				sh.ShowToast("已清空测试结果", false)
			}
		}()
	}

	if sh.updateDataBtn.Clicked(gtx) && !snap.Testing && !sh.updating {
		sh.updating = true
		go func() {
			defer func() {
				sh.PostUI(func() {
					sh.updating = false
					sh.requestSnapshot()
				})
			}()
			res, err := sh.svc.UpdateData()
			if err != nil {
				sh.ShowToast(err.Error(), true)
				return
			}
			sh.ShowToast(res.Message, !res.Success)
		}()
	}
}

func (sh *Shell) layout(gtx layout.Context) {
	sh.actions.apply()
	snap := sh.Snapshot()
	if sh.wasTesting && !snap.Testing && snap.FilterMode == "selected" {
		sh.workbench.SetQualifiedOnly(true)
	}
	sh.wasTesting = snap.Testing
	modalOpen := sh.exportModal.Visible || (sh.dcPickerModal != nil && sh.dcPickerModal.Visible)
	if !modalOpen {
		sh.handleGlobalActions(gtx, snap)
	}

	paint.FillShape(gtx.Ops, sh.theme.Colors.WindowBg, clip.Rect{Max: gtx.Constraints.Max}.Op())

	layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			bgGtx := gtx
			if modalOpen {
				bgGtx = gtx.Disabled()
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(bgGtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return sh.layoutSidebar(gtx, snap)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.VLine(gtx, sh.theme.Colors.Border, 0)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return sh.layoutTopCommandBar(gtx, snap)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.HLine(gtx, sh.theme.Colors.Border)
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return sh.layoutActiveView(gtx)
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.HLine(gtx, sh.theme.Colors.Border)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return sh.layoutBottomStatusBar(gtx, snap)
						}),
					)
				}),
			)
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return sh.exportModal.Layout(gtx, sh.theme, sh)
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if sh.dcPickerModal == nil {
				return layout.Dimensions{}
			}
			return sh.dcPickerModal.Layout(gtx, sh.theme, sh)
		}),
	)
}

func (sh *Shell) layoutSidebar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	w := gtx.Dp(unit.Dp(182))
	gtx.Constraints.Min.X = w
	gtx.Constraints.Max.X = w
	gtx.Constraints.Min.Y = gtx.Constraints.Max.Y

	paint.FillShape(gtx.Ops, sh.theme.Colors.SidebarBg, clip.Rect{Max: image.Point{X: w, Y: gtx.Constraints.Max.Y}}.Op())

	navLabels := []string{"优选测速", "机房资源库", "已知 IP 验证", "参数设置"}
	readyFiles := len(snap.FileStatuses) - len(snap.MissingFiles)
	fileStatusText := fmt.Sprintf("数据文件 %d/%d 就绪", readyFiles, len(snap.FileStatuses))
	fileFg := sh.theme.Colors.Success
	fileBg := sh.theme.Colors.SuccessSoft
	if len(snap.MissingFiles) > 0 {
		fileStatusText = fmt.Sprintf("缺失 %d 个数据文件", len(snap.MissingFiles))
		fileFg = sh.theme.Colors.Warning
		fileBg = sh.theme.Colors.WarningSoft
	}

	return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(sh.theme.Material, unit.Sp(14.5), "CF SpeedTest")
						lbl.Font = font.Font{Weight: font.Bold}
						lbl.Color = sh.theme.Colors.TextPrimary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(2)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(sh.theme.Material, unit.Sp(11), "原生 Go 桌面工作台")
						lbl.Color = sh.theme.Colors.TextMuted
						return lbl.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				children := make([]layout.FlexChild, 0, len(navLabels))
				for i, label := range navLabels {
					idx := i
					active := int(sh.tab.Load()) == idx
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return sh.layoutNavItem(gtx, &sh.navBtn[idx], label, active)
						})
					}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Point{Y: gtx.Constraints.Max.Y}}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.Badge(gtx, sh.theme, fileStatusText, fileFg, fileBg)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := "切换浅色主题"
				if sh.theme.Mode == "light" {
					lbl = "切换深色主题"
				}
				return widgets.ActionButton(gtx, sh.theme, &sh.themeToggle, lbl, widgets.ButtonGhost, false)
			}),
		)
	})
}

func (sh *Shell) layoutNavItem(gtx layout.Context, btn *widget.Clickable, label string, active bool) layout.Dimensions {
	bg := color.NRGBA{}
	fg := sh.theme.Colors.TextSecondary
	var border color.NRGBA
	if active {
		bg = sh.theme.Colors.AccentSoft
		fg = sh.theme.Colors.AccentText
		border = sh.theme.Colors.Accent
	} else if btn.Hovered() {
		bg = sh.theme.Colors.SurfaceHover
		fg = sh.theme.Colors.TextPrimary
	}

	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return widgets.Box(gtx, bg, border, unit.Dp(5), func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(sh.theme.Material, unit.Sp(13), label)
				lbl.Color = fg
				if active {
					lbl.Font = theme.BoldFont()
				}
				return lbl.Layout(gtx)
			})
		})
	})
}

func (sh *Shell) layoutTopCommandBar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	cfg := sh.svc.GetConfig()
	dcLabel := "全部机房"
	if snap.FilterMode == "selected" {
		if len(snap.SelectedDCs) <= 3 {
			dcLabel = "指定: " + strings.Join(snap.SelectedDCs, ",")
		} else {
			dcLabel = fmt.Sprintf("指定 %d 机房", len(snap.SelectedDCs))
		}
	}
	tlsLabel := "HTTP"
	if cfg.Test.UseTLS {
		tlsLabel = "TLS"
	}
	profileSummary := fmt.Sprintf("%s · %s · %s · %s · %d IP · %d 并发",
		strings.ToUpper(cfg.Test.IPType),
		strings.ToUpper(cfg.Test.PingMethod),
		tlsLabel,
		dcLabel,
		cfg.Test.InitialPingCount,
		cfg.Test.ConcurrentWorkers,
	)

	statusText := "就绪 — 请在下方按 1→2→3 顺序配置并启动测速"
	statusColor := sh.theme.Colors.Success
	if snap.Testing {
		statusColor = sh.theme.Colors.Info
		statusText = snap.PhaseMessage
		if statusText == "" {
			statusText = "正在运行测试..."
		}
	} else if snap.PhaseMessage != "" {
		statusText = snap.PhaseMessage
		if snap.Phase == "stopped" {
			statusColor = sh.theme.Colors.Warning
		}
	}

	onWorkbench := views.TabID(sh.tab.Load()) == views.TabWorkbench

	return widgets.Box(gtx, sh.theme.Colors.Surface, color.NRGBA{}, unit.Dp(0), func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(9), Bottom: unit.Dp(9), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									dot := gtx.Dp(unit.Dp(8))
									paint.FillShape(gtx.Ops, statusColor, clip.UniformRRect(image.Rectangle{Max: image.Point{X: dot, Y: dot}}, dot/2).Op(gtx.Ops))
									return layout.Dimensions{Size: image.Point{X: dot, Y: dot}}
								}),
								layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									lbl := material.Label(sh.theme.Material, unit.Sp(13), statusText)
									lbl.Font = theme.BoldFont()
									lbl.Color = sh.theme.Colors.TextPrimary
									lbl.MaxLines = 1
									return lbl.Layout(gtx)
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							lbl := material.Label(sh.theme.Material, unit.Sp(11.5), profileSummary)
							lbl.Font = theme.MonoFont()
							lbl.Color = sh.theme.Colors.TextSecondary
							lbl.MaxLines = 1
							return lbl.Layout(gtx)
						}),
					)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					children := make([]layout.FlexChild, 0, 6)
					if !onWorkbench {
						children = append(children,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.ActionButton(gtx, sh.theme, &sh.backToWorkbenchBtn, "返回优选测速", widgets.ButtonSoft, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						)
					}
					if snap.Testing {
						children = append(children,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.ActionButton(gtx, sh.theme, &sh.stopBtn, "停止测试", widgets.ButtonDanger, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						)
					}
					children = append(children,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.ActionButton(gtx, sh.theme, &sh.exportBtn, "导出结果", widgets.ButtonGhost, false)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.ActionButton(gtx, sh.theme, &sh.clearBtn, "清空结果", widgets.ButtonGhost, snap.Testing)
						}),
					)
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
				}),
			)
		})
	})
}

func (sh *Shell) layoutActiveView(gtx layout.Context) layout.Dimensions {
	switch views.TabID(sh.tab.Load()) {
	case views.TabCensus:
		return sh.census.Layout(gtx, sh.theme, sh)
	case views.TabManualVerify:
		return sh.manualVerify.Layout(gtx, sh.theme, sh)
	case views.TabSettings:
		return sh.settings.Layout(gtx, sh.theme, sh)
	default:
		return sh.workbench.Layout(gtx, sh.theme, sh)
	}
}

func (sh *Shell) layoutBottomStatusBar(gtx layout.Context, snap app.StateSnapshot) layout.Dimensions {
	sh.toastMu.Lock()
	toastMsg := ""
	toastErr := sh.toastErr
	if sh.toastMsg != "" && time.Now().Before(sh.toastExpire) {
		toastMsg = sh.toastMsg
	}
	sh.toastMu.Unlock()

	leftMsg := "当前无活动探测节点"
	if snap.CurrentIP != "" {
		leftMsg = "当前节点: " + snap.CurrentIP
		if snap.CurrentSpeed != "" {
			leftMsg += " · " + snap.CurrentSpeed + " Mbps"
		}
	} else if exe, err := os.Executable(); err == nil {
		leftMsg = "工作目录: " + exe
	}

	return widgets.Box(gtx, sh.theme.Colors.SidebarBg, color.NRGBA{}, unit.Dp(0), func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(14), Right: unit.Dp(14)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if toastMsg != "" {
						c := sh.theme.Colors.Success
						if toastErr {
							c = sh.theme.Colors.Danger
						}
						lbl := material.Label(sh.theme.Material, unit.Sp(11.5), toastMsg)
						lbl.Font = theme.BoldFont()
						lbl.Color = c
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}
					lbl := material.Label(sh.theme.Material, unit.Sp(11.5), leftMsg)
					lbl.Font = theme.MonoFont()
					lbl.Color = sh.theme.Colors.TextMuted
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					label := "更新数据"
					if sh.updating {
						label = "更新中..."
					}
					return widgets.CompactButton(gtx, sh.theme, &sh.updateDataBtn, label, widgets.ButtonGhost, sh.updating || snap.Testing)
				}),
			)
		})
	})
}
