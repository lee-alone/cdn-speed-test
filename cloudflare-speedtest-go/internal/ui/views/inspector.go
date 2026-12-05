package views

import (
	"fmt"
	"image/color"

	"cloudflare-speedtest/internal/ui/theme"
	"cloudflare-speedtest/internal/ui/widgets"
	"cloudflare-speedtest/pkg/models"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// InspectorPanel displays detailed probe and speed telemetry for a selected node.
type InspectorPanel struct {
	closeBtn     widget.Clickable
	copyBtn      widget.Clickable
	speedTestBtn widget.Clickable
	list         widget.List
}

// NewInspectorPanel creates an initialized node inspector drawer.
func NewInspectorPanel() *InspectorPanel {
	return &InspectorPanel{
		list: widget.List{List: layout.List{Axis: layout.Vertical}},
	}
}

// Layout renders the node inspector panel for result; returns true if close was requested.
func (p *InspectorPanel) Layout(gtx layout.Context, th *theme.AppTheme, host Host, result *models.SpeedTestResult, testing bool) (layout.Dimensions, bool) {
	if p.closeBtn.Clicked(gtx) {
		gtx.Execute(op.InvalidateCmd{})
		return layout.Dimensions{}, true
	}
	if result == nil {
		return layout.Dimensions{}, false
	}
	if p.copyBtn.Clicked(gtx) {
		host.CopyToClipboard(gtx, result.IP, "已复制 IP: "+result.IP)
	}
	if p.speedTestBtn.Clicked(gtx) && !testing {
		ip := result.IP
		go func() {
			if _, err := host.Service().StartDownloadTest([]string{ip}); err != nil {
				host.ShowToast(err.Error(), true)
			} else {
				host.ShowToast("已开始对 "+ip+" 下载测速", false)
			}
		}()
	}

	dims := widgets.Card(gtx, th, unit.Dp(12), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(13.5), "节点详情")
						lbl.Font = theme.BoldFont()
						lbl.Color = th.Colors.TextPrimary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CompactButton(gtx, th, &p.closeBtn, "关闭", widgets.ButtonGhost, false)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.HLine(gtx, th.Colors.Border)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return material.List(th.Material, &p.list).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
					return p.layoutDetails(gtx, th, result, testing)
				})
			}),
		)
	})
	return dims, false
}

func (p *InspectorPanel) layoutDetails(gtx layout.Context, th *theme.AppTheme, r *models.SpeedTestResult, testing bool) layout.Dimensions {
	statusFg, statusBg := StatusColors(th, r.Status)
	rankText := "未入围"
	if r.Rank > 0 {
		rankText = fmt.Sprintf("#%d", r.Rank)
	}
	dcText := r.DataCenter
	if dcText == "" {
		dcText = "-"
	}
	methodText := "ICMP"
	if r.PingMethod != "" {
		methodText = r.PingMethod
	}
	avgLat := "-"
	if r.AvgLatencyMs > 0 {
		avgLat = fmt.Sprintf("%.2f ms", r.AvgLatencyMs)
	} else if r.Latency != "" && r.Latency != "-" {
		avgLat = r.Latency
	}
	minMax := "-"
	if r.PingSuccess > 0 {
		minMax = fmt.Sprintf("%.1f / %.1f ms", r.MinLatencyMs, r.MaxLatencyMs)
	}
	jitter := "-"
	if r.PingSuccess > 0 {
		jitter = fmt.Sprintf("%.2f ms", r.JitterMs)
	}
	loss := "-"
	if r.PingSent > 0 {
		loss = fmt.Sprintf("%.1f%% (%d/%d)", r.LossRate, r.PingSuccess, r.PingSent)
	}
	stability := "-"
	if r.StabilityScore > 0 {
		stability = fmt.Sprintf("%.1f", r.StabilityScore)
	}
	speed := "未测速"
	if r.Speed != "" && r.Speed != "-" {
		if r.Speed == "timeout" {
			speed = "超时"
		} else {
			speed = r.Speed + " Mbps"
		}
	}
	peak := "-"
	if r.PeakSpeed > 0 {
		peak = fmt.Sprintf("%.2f Mbps", r.PeakSpeed)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(th.Material, unit.Sp(15), r.IP)
			lbl.Font = font.Font{Typeface: "monospace", Weight: font.SemiBold}
			lbl.Color = th.Colors.AccentText
			return lbl.Layout(gtx)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.Badge(gtx, th, r.Status, statusFg, statusBg)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.Badge(gtx, th, "排名 "+rankText, th.Colors.TextSecondary, th.Colors.SurfaceElevated)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.ActionButton(gtx, th, &p.copyBtn, "复制 IP", widgets.ButtonGhost, false)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.ActionButton(gtx, th, &p.speedTestBtn, "单点下载测速", widgets.ButtonSoft, testing)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(14)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.HLine(gtx, th.Colors.Border)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(kvRow(th, "数据中心", dcText, false)),
		layout.Rigid(kvRow(th, "Ping 方式", methodText, true)),
		layout.Rigid(kvRow(th, "平均延迟", avgLat, true)),
		layout.Rigid(kvRow(th, "最小 / 最大", minMax, true)),
		layout.Rigid(kvRow(th, "网络抖动", jitter, true)),
		layout.Rigid(kvRow(th, "丢包 (成功/总)", loss, true)),
		layout.Rigid(kvRow(th, "稳定性评分", stability, true)),
		layout.Rigid(kvRow(th, "平均下载速度", speed, true)),
		layout.Rigid(kvRow(th, "峰值下载速度", peak, true)),
	)
}

func kvRow(th *theme.AppTheme, k, v string, mono bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(0.45, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th.Material, unit.Sp(12), k)
					lbl.Color = th.Colors.TextSecondary
					return lbl.Layout(gtx)
				}),
				layout.Flexed(0.55, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th.Material, unit.Sp(12.5), v)
					lbl.Color = th.Colors.TextPrimary
					if mono {
						lbl.Font = theme.MonoFont()
					}
					return lbl.Layout(gtx)
				}),
			)
		})
	}
}

// StatusColors returns foreground/background colors for a result status label.
func StatusColors(th *theme.AppTheme, status string) (color.NRGBA, color.NRGBA) {
	switch {
	case status == "已完成" || status == "Ping完成":
		return th.Colors.Success, th.Colors.SuccessSoft
	case status == "测试中" || status == "测速中" || len(status) >= 6 && status[:6] == "长Ping":
		return th.Colors.Info, th.Colors.InfoSoft
	case status == "低速" || status == "区域不符" || status == "机房未知":
		return th.Colors.Warning, th.Colors.WarningSoft
	case status == "无效" || status == "测速失败" || status == "机房查询失败":
		return th.Colors.Danger, th.Colors.DangerSoft
	default:
		return th.Colors.TextSecondary, th.Colors.SurfaceElevated
	}
}
