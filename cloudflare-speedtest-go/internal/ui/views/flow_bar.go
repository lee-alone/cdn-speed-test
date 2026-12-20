package views

import (
	"fmt"
	"strings"

	"cloudflare-speedtest/internal/app"
	"cloudflare-speedtest/internal/ui/theme"
	"cloudflare-speedtest/internal/ui/widgets"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
)

// TestFlowBar renders the linear 3-step test setup and execution strip:
// 1) Protocol & Probe (IPv4/IPv6, ICMP/TCP, TLS) -> 2) Target Datacenter -> 3) Execute Ping / Download.
type TestFlowBar struct {
	profile        profileSwitch
	ipTypeBtns     [2]widget.Clickable
	pingMethodBtns [2]widget.Clickable
	useTLSCheck    widget.Bool

	dcModeBtns [2]widget.Clickable
	pickDCBtn  widget.Clickable

	startPingBtn  widget.Clickable
	startSpeedBtn widget.Clickable
	startAutoBtn  widget.Clickable
	stopBtn       widget.Clickable
}

// NewTestFlowBar creates an initialized linear test flow bar.
func NewTestFlowBar() *TestFlowBar {
	return &TestFlowBar{}
}

// Layout renders the 3-step linear workflow card and handles user interactions.
func (b *TestFlowBar) Layout(
	gtx layout.Context,
	th *theme.AppTheme,
	host Host,
	snap app.StateSnapshot,
	selectedIPs []string,
	onStartPing func(),
) layout.Dimensions {
	svc := host.Service()
	cfg := svc.GetConfig()

	ipTypeIdx := 1
	if cfg.Test.IPType == "ipv4" {
		ipTypeIdx = 0
	}
	pingIdx := 0
	if cfg.Test.PingMethod == "tcp" {
		pingIdx = 1
	}
	b.useTLSCheck.Value = cfg.Test.UseTLS

	dcModeIdx := 0
	if snap.FilterMode == "selected" {
		dcModeIdx = 1
	}

	// Step 1 interactions
	for i, nextType := range []string{"ipv4", "ipv6"} {
		if b.ipTypeBtns[i].Clicked(gtx) && !snap.Testing && !b.profile.pending && cfg.Test.IPType != nextType {
			b.profile.apply(host, nextType, cfg.Test.PingMethod, cfg.Test.UseTLS, func() {
				host.ShowToast("已切换协议栈: "+strings.ToUpper(nextType), false)
			})
		}
	}
	for i, nextMethod := range []string{"icmp", "tcp"} {
		if b.pingMethodBtns[i].Clicked(gtx) && !snap.Testing && !b.profile.pending && cfg.Test.PingMethod != nextMethod {
			b.profile.apply(host, cfg.Test.IPType, nextMethod, cfg.Test.UseTLS, func() {
				host.ShowToast("已切换探测方式: "+strings.ToUpper(nextMethod), false)
			})
		}
	}
	if b.useTLSCheck.Update(gtx) {
		if snap.Testing || b.profile.pending {
			b.useTLSCheck.Value = cfg.Test.UseTLS
		} else if b.useTLSCheck.Value != cfg.Test.UseTLS {
			nextTLS := b.useTLSCheck.Value
			b.profile.apply(host, cfg.Test.IPType, cfg.Test.PingMethod, nextTLS, func() {
				modeLabel := "HTTP (80)"
				if nextTLS {
					modeLabel = "TLS (443)"
				}
				host.ShowToast("已切换端口模式: "+modeLabel, false)
			})
		}
	}

	// Step 2 interactions
	if b.dcModeBtns[0].Clicked(gtx) && !snap.Testing && snap.FilterMode != "all" {
		if err := svc.SetDataCenterFilter("all", nil); err != nil {
			host.ShowToast(err.Error(), true)
		} else {
			host.ShowToast("已切换为：全部数据中心", false)
		}
	}
	if b.dcModeBtns[1].Clicked(gtx) && !snap.Testing {
		if len(snap.SelectedDCs) > 0 {
			if snap.FilterMode != "selected" {
				if err := svc.SetDataCenterFilter("selected", snap.SelectedDCs); err != nil {
					host.ShowToast(err.Error(), true)
				} else {
					host.ShowToast(fmt.Sprintf("已切换为指定机房 (%d)", len(snap.SelectedDCs)), false)
				}
			} else {
				host.OpenDCPicker()
			}
		} else {
			host.OpenDCPicker()
		}
	}
	if b.pickDCBtn.Clicked(gtx) && !snap.Testing {
		host.OpenDCPicker()
	}

	// Step 3 interactions
	if b.startPingBtn.Clicked(gtx) && !snap.Testing && !b.profile.pending {
		if onStartPing != nil {
			onStartPing()
		}
		go func() {
			if err := svc.StartPingTest(); err != nil {
				host.ShowToast(err.Error(), true)
			} else {
				host.ShowToast("Ping 优选已启动", false)
			}
		}()
	}
	if b.startSpeedBtn.Clicked(gtx) && !snap.Testing && !b.profile.pending {
		targets := append([]string(nil), selectedIPs...)
		go func() {
			n, err := svc.StartDownloadTest(targets)
			if err != nil {
				host.ShowToast(err.Error(), true)
			} else {
				host.ShowToast(fmt.Sprintf("已开始对 %d 个节点进行下载测速", n), false)
			}
		}()
	}
	if b.startAutoBtn.Clicked(gtx) && !snap.Testing && !b.profile.pending {
		if onStartPing != nil {
			onStartPing()
		}
		go func() {
			if err := svc.StartAutoSpeedTest(); err != nil {
				host.ShowToast(err.Error(), true)
			} else {
				host.ShowToast("循环优选测速已启动", false)
			}
		}()
	}
	if b.stopBtn.Clicked(gtx) && snap.Testing {
		svc.StopTest()
		host.ShowToast("正在停止测试...", false)
		gtx.Execute(op.InvalidateCmd{})
	}

	missingFile := missingIPFileForType(snap.MissingFiles, cfg.Test.IPType)

	return widgets.Card(gtx, th, unit.Dp(10), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(0.32, func(gtx layout.Context) layout.Dimensions {
				return b.layoutStepProtocol(gtx, th, ipTypeIdx, pingIdx, snap.Testing || b.profile.pending, missingFile)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.StepArrow(gtx, th)
			}),
			layout.Flexed(0.28, func(gtx layout.Context) layout.Dimensions {
				return b.layoutStepDatacenter(gtx, th, snap, dcModeIdx)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.StepArrow(gtx, th)
			}),
			layout.Flexed(0.40, func(gtx layout.Context) layout.Dimensions {
				if b.profile.pending {
					gtx = gtx.Disabled()
				}
				return b.layoutStepExecute(gtx, th, snap, len(selectedIPs))
			}),
		)
	})
}

func (b *TestFlowBar) layoutStepProtocol(
	gtx layout.Context,
	th *theme.AppTheme,
	ipTypeIdx, pingIdx int,
	testing bool,
	missingFile string,
) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.StepHeader(gtx, th, "1", "选择协议与探测", widgets.StepDone)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if missingFile == "" {
						return layout.Dimensions{}
					}
					return widgets.Badge(gtx, th, "缺 "+missingFile, th.Colors.Warning, th.Colors.WarningSoft)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(7)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.SegmentedControl(gtx, th, ipTypeIdx, []widgets.SegmentedOption{
						{Label: "IPv4", Btn: &b.ipTypeBtns[0]},
						{Label: "IPv6", Btn: &b.ipTypeBtns[1]},
					}, testing)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.SegmentedControl(gtx, th, pingIdx, []widgets.SegmentedOption{
						{Label: "ICMP", Btn: &b.pingMethodBtns[0]},
						{Label: "TCP", Btn: &b.pingMethodBtns[1]},
					}, testing)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					cbGtx := gtx
					if testing {
						cbGtx = gtx.Disabled()
					}
					return widgets.CheckBox(cbGtx, th, &b.useTLSCheck, "TLS")
				}),
			)
		}),
	)
}

func (b *TestFlowBar) layoutStepDatacenter(
	gtx layout.Context,
	th *theme.AppTheme,
	snap app.StateSnapshot,
	dcModeIdx int,
) layout.Dimensions {
	summary := "全网节点自动优选"
	summaryFg := th.Colors.TextMuted
	summaryBg := th.Colors.SurfaceElevated
	if snap.FilterMode == "selected" {
		summary = formatSelectedDCs(snap.SelectedDCs)
		summaryFg = th.Colors.AccentText
		summaryBg = th.Colors.AccentSoft
	} else if len(snap.SelectedDCs) > 0 {
		summary = fmt.Sprintf("全网优选（已存 %d 个中心）", len(snap.SelectedDCs))
	}

	pickLabel := "选择中心..."
	if snap.FilterMode == "selected" && len(snap.SelectedDCs) > 0 {
		pickLabel = "修改中心..."
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.StepHeader(gtx, th, "2", "选择数据中心", widgets.StepDone)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.Badge(gtx, th, summary, summaryFg, summaryBg)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(7)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.SegmentedControl(gtx, th, dcModeIdx, []widgets.SegmentedOption{
						{Label: "全部机房", Btn: &b.dcModeBtns[0]},
						{Label: "指定机房", Btn: &b.dcModeBtns[1]},
					}, snap.Testing)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					variant := widgets.ButtonSoft
					if snap.FilterMode != "selected" {
						variant = widgets.ButtonGhost
					}
					return widgets.CompactButton(gtx, th, &b.pickDCBtn, pickLabel, variant, snap.Testing)
				}),
			)
		}),
	)
}

func (b *TestFlowBar) layoutStepExecute(
	gtx layout.Context,
	th *theme.AppTheme,
	snap app.StateSnapshot,
	selectedIPCount int,
) layout.Dimensions {
	state := widgets.StepActive
	if snap.Phase == "completed" || snap.Phase == "ping_completed" {
		state = widgets.StepDone
	}

	canSpeed := !snap.Testing && (snap.PingCompleted || selectedIPCount > 0)
	speedLabel := "② 下载测速"
	if selectedIPCount > 0 {
		speedLabel = fmt.Sprintf("② 下载测速 (%d)", selectedIPCount)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.StepHeader(gtx, th, "3", "执行优选测速", state)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(7)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if snap.Testing {
				return widgets.ActionButton(gtx, th, &b.stopBtn, "停止当前测试", widgets.ButtonDanger, false)
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.ActionButton(gtx, th, &b.startPingBtn, "① Ping 优选", widgets.ButtonSoft, false)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.ActionButton(gtx, th, &b.startSpeedBtn, speedLabel, widgets.ButtonSuccess, !canSpeed)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.ActionButton(gtx, th, &b.startAutoBtn, "③ 循环优选", widgets.ButtonPrimary, false)
				}),
			)
		}),
	)
}

func formatSelectedDCs(codes []string) string {
	if len(codes) == 0 {
		return "未指定中心"
	}
	if len(codes) <= 3 {
		return strings.Join(codes, " · ")
	}
	return fmt.Sprintf("%s · %s 等 %d 个", codes[0], codes[1], len(codes))
}

func missingIPFileForType(missing []string, ipType string) string {
	target := "ips-v6.txt"
	if ipType == "ipv4" {
		target = "ips-v4.txt"
	}
	for _, f := range missing {
		if f == target {
			return target
		}
	}
	return ""
}
