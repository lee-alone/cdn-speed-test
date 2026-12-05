package views

import (
	"fmt"
	"image/color"
	"strings"

	"cloudflare-speedtest/internal/app"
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

type resultRowWidgets struct {
	selectCB  widget.Bool
	rowClick  widget.Clickable
	copyClick widget.Clickable
}

// WorkbenchView implements the primary linear speedtest flow, KPI strip, node table, and inspector.
type WorkbenchView struct {
	flowBar *TestFlowBar

	sortIdx       int
	sortBtns      [6]widget.Clickable
	orderIdx      int
	orderBtns     [2]widget.Clickable
	qualifiedOnly widget.Bool
	filterEd      widget.Editor

	selectAllBtn widget.Clickable
	clearSelBtn  widget.Clickable
	dlSelBtn     widget.Clickable

	tableList widget.List
	rows      map[string]*resultRowWidgets
	selected  map[string]bool

	inspectedIP  string
	inspector    *InspectorPanel
	resultsCache resultsCache
}

var (
	workbenchSortFields = []string{"stability", "latency", "loss", "jitter", "speed", "datacenter"}
	workbenchSortLabels = []string{"综合稳定性", "延迟", "丢包", "抖动", "下载速度", "机房"}
)

// NewWorkbenchView creates the primary speedtest workbench view.
func NewWorkbenchView() *WorkbenchView {
	v := &WorkbenchView{
		flowBar:   NewTestFlowBar(),
		tableList: widget.List{List: layout.List{Axis: layout.Vertical}},
		rows:      make(map[string]*resultRowWidgets),
		selected:  make(map[string]bool),
		inspector: NewInspectorPanel(),
	}
	v.filterEd.SingleLine = true
	return v
}

// SelectedIPs returns the currently checked IPs for download testing.
func (v *WorkbenchView) SelectedIPs() []string {
	out := make([]string, 0, len(v.selected))
	for ip, ok := range v.selected {
		if ok {
			out = append(out, ip)
		}
	}
	return out
}

// QualifiedOnly reports whether the qualified-only filter toggle is active.
func (v *WorkbenchView) QualifiedOnly() bool {
	return v.qualifiedOnly.Value
}

// SetQualifiedOnly toggles the qualified-only filter programmatically.
func (v *WorkbenchView) SetQualifiedOnly(val bool) {
	v.qualifiedOnly.Value = val
}

// Layout renders the KPI telemetry strip, filter toolbar, results table, and optional right inspector.
func (v *WorkbenchView) Layout(gtx layout.Context, th *theme.AppTheme, host Host) layout.Dimensions {
	snap := host.Snapshot()
	svc := host.Service()

	for i := range v.sortBtns {
		if v.sortBtns[i].Clicked(gtx) {
			v.sortIdx = i
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	for i := range v.orderBtns {
		if v.orderBtns[i].Clicked(gtx) {
			v.orderIdx = i
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if v.qualifiedOnly.Update(gtx) {
		gtx.Execute(op.InvalidateCmd{})
	}
	for {
		if _, ok := v.filterEd.Update(gtx); !ok {
			break
		}
	}

	query := strings.ToLower(strings.TrimSpace(v.filterEd.Text()))
	results := v.resultsCache.get(resultSortKey{svc.ResultsVersion(), workbenchSortFields[v.sortIdx], v.orderIdx == 1, v.qualifiedOnly.Value}, query, svc.GetResults)

	if v.selectAllBtn.Clicked(gtx) {
		for _, r := range results {
			if isPingEligible(r) {
				v.selected[r.IP] = true
			}
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	if v.clearSelBtn.Clicked(gtx) {
		clear(v.selected)
		gtx.Execute(op.InvalidateCmd{})
	}
	if v.dlSelBtn.Clicked(gtx) && !snap.Testing {
		targets := v.SelectedIPs()
		go func() {
			n, err := svc.StartDownloadTest(targets)
			if err != nil {
				host.ShowToast(err.Error(), true)
			} else {
				host.ShowToast(fmt.Sprintf("已开始对 %d 个节点进行下载测速", n), false)
			}
		}()
	}

	var inspected *models.SpeedTestResult
	if v.inspectedIP != "" {
		for _, r := range results {
			if r.IP == v.inspectedIP {
				inspected = r
				break
			}
		}
		if inspected == nil {
			v.inspectedIP = ""
		}
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return v.flowBar.Layout(gtx, th, host, snap, v.SelectedIPs(), func() {
				if snap.FilterMode != "selected" {
					v.SetQualifiedOnly(false)
				}
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return v.layoutKPIStrip(gtx, th, snap, len(results))
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return v.layoutToolbar(gtx, th, snap)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if inspected == nil {
				return v.layoutTableCard(gtx, th, host, results)
			}
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return v.layoutTableCard(gtx, th, host, results)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					w := min(gtx.Dp(unit.Dp(320)), gtx.Constraints.Max.X/3)
					gtx.Constraints.Min.X = w
					gtx.Constraints.Max.X = w
					dims, closed := v.inspector.Layout(gtx, th, host, inspected, snap.Testing)
					if closed {
						v.inspectedIP = ""
					}
					return dims
				}),
			)
		}),
	)
}

func (v *WorkbenchView) layoutKPIStrip(gtx layout.Context, th *theme.AppTheme, snap app.StateSnapshot, visibleCount int) layout.Dimensions {
	progressText := "0/0"
	var progressRatio float32
	if snap.PhaseTotal > 0 {
		progressText = fmt.Sprintf("%d/%d", snap.PhaseCurrent, snap.PhaseTotal)
		progressRatio = float32(snap.PhaseCurrent) / float32(snap.PhaseTotal)
	} else if snap.Stats.Total > 0 {
		progressText = fmt.Sprintf("%d/%d", snap.Stats.Completed, snap.Stats.Total)
		progressRatio = float32(snap.Stats.Completed) / float32(snap.Stats.Total)
	}

	bestLat := "- ms"
	if snap.BestLatencyMs > 0 {
		bestLat = fmt.Sprintf("%.2f ms", snap.BestLatencyMs)
	}
	avgSpeed := "- Mbps"
	if snap.AvgSpeedMbps > 0 {
		avgSpeed = fmt.Sprintf("%.2f Mbps", snap.AvgSpeedMbps)
	}
	peakSpeed := "- Mbps"
	if snap.PeakSpeedMbps > 0 {
		peakSpeed = fmt.Sprintf("%.2f Mbps", snap.PeakSpeedMbps)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					sub := fmt.Sprintf("当前列表 %d 个 · 已选 %d 个", visibleCount, len(v.selected))
					return widgets.MetricTile(gtx, th, "阶段进度", progressText, sub, th.Colors.Info)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return widgets.MetricTile(gtx, th, "最优平均延迟", bestLat, "稳定候选最低值", th.Colors.AccentText)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return widgets.MetricTile(gtx, th, "平均下载速度", avgSpeed, "已完成下载测速均值", th.Colors.Success)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return widgets.MetricTile(gtx, th, "峰值下载速度", peakSpeed, "单节点瞬时最高", th.Colors.Warning)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			barColor := th.Colors.Accent
			if snap.Phase == "completed" || snap.Phase == "ping_completed" {
				barColor = th.Colors.Success
			} else if snap.Phase == "stopped" {
				barColor = th.Colors.Warning
			}
			return widgets.ProgressStrip(gtx, th, progressRatio, barColor)
		}),
	)
}

func (v *WorkbenchView) layoutToolbar(gtx layout.Context, th *theme.AppTheme, snap app.StateSnapshot) layout.Dimensions {
	return widgets.Card(gtx, th, unit.Dp(10), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				opts := make([]widgets.SegmentedOption, len(workbenchSortLabels))
				for i := range workbenchSortLabels {
					opts[i] = widgets.SegmentedOption{Label: workbenchSortLabels[i], Btn: &v.sortBtns[i]}
				}
				return widgets.SegmentedControl(gtx, th, v.sortIdx, opts, false)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.SegmentedControl(gtx, th, v.orderIdx, []widgets.SegmentedOption{
					{Label: "最佳优先", Btn: &v.orderBtns[0]},
					{Label: "反向", Btn: &v.orderBtns[1]},
				}, false)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.CheckBox(gtx, th, &v.qualifiedOnly, "仅看优选")
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(140)))
				return widgets.TextInput(gtx, th, &v.filterEd, "过滤 IP / 机房 / 状态...", true)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.CompactButton(gtx, th, &v.selectAllBtn, "全选", widgets.ButtonGhost, false)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.CompactButton(gtx, th, &v.clearSelBtn, "清空选择", widgets.ButtonGhost, len(v.selected) == 0)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				label := "测速所选"
				if len(v.selected) > 0 {
					label = fmt.Sprintf("测速所选 (%d)", len(v.selected))
				}
				return widgets.CompactButton(gtx, th, &v.dlSelBtn, label, widgets.ButtonSoft, snap.Testing || (!snap.PingCompleted && len(v.selected) == 0))
			}),
		)
	})
}

func (v *WorkbenchView) layoutTableCard(gtx layout.Context, th *theme.AppTheme, host Host, results []*models.SpeedTestResult) layout.Dimensions {
	return widgets.Card(gtx, th, unit.Dp(0), func(gtx layout.Context) layout.Dimensions {
		if len(results) == 0 {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(24)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th.Material, unit.Sp(13.5), "暂无节点数据 — 请按上方流程 ① 选择协议 → ② 选择数据中心 → ③ 点击“① Ping 优选”")
					lbl.Color = th.Colors.TextMuted
					return lbl.Layout(gtx)
				})
			})
		}

		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return v.layoutTableHeader(gtx, th)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.HLine(gtx, th.Colors.Border)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return material.List(th.Material, &v.tableList).Layout(gtx, len(results), func(gtx layout.Context, idx int) layout.Dimensions {
					return v.layoutTableRow(gtx, th, host, results[idx], idx)
				})
			}),
		)
	})
}

func (v *WorkbenchView) layoutTableHeader(gtx layout.Context, th *theme.AppTheme) layout.Dimensions {
	return widgets.Box(gtx, th.Colors.SurfaceElevated, color.NRGBA{}, unit.Dp(0), func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				colFixed(gtx, 32, headerLbl(th, "选")),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						colFixed(gtx, 52, headerLbl(th, "排名")),
						colFlex(0.27, headerLbl(th, "IP 地址")),
						colFlex(0.18, headerLbl(th, "机房")),
						colFlex(0.15, headerLbl(th, "平均延迟")),
						colFlex(0.11, headerLbl(th, "丢包")),
						colFlex(0.15, headerLbl(th, "下载速度")),
						colFlex(0.14, headerLbl(th, "状态")),
					)
				}),
				colFixed(gtx, 64, headerLbl(th, "操作")),
			)
		})
	})
}

func (v *WorkbenchView) layoutTableRow(gtx layout.Context, th *theme.AppTheme, host Host, r *models.SpeedTestResult, idx int) layout.Dimensions {
	rw, ok := v.rows[r.IP]
	if !ok {
		rw = &resultRowWidgets{}
		v.rows[r.IP] = rw
	}
	rw.selectCB.Value = v.selected[r.IP]

	if rw.selectCB.Update(gtx) {
		if rw.selectCB.Value {
			v.selected[r.IP] = true
		} else {
			delete(v.selected, r.IP)
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	if rw.copyClick.Clicked(gtx) {
		host.CopyToClipboard(gtx, r.IP, "已复制 IP: "+r.IP)
	}
	if rw.rowClick.Clicked(gtx) {
		if v.inspectedIP == r.IP {
			v.inspectedIP = ""
		} else {
			v.inspectedIP = r.IP
		}
		gtx.Execute(op.InvalidateCmd{})
	}

	bg := color.NRGBA{}
	if v.inspectedIP == r.IP {
		bg = th.Colors.SelectedRow
	} else if rw.rowClick.Hovered() {
		bg = th.Colors.SurfaceHover
	} else if idx%2 == 1 {
		bg = th.Colors.RowStripe
	}

	rankStr := "—"
	if r.Rank > 0 {
		rankStr = fmt.Sprintf("#%d", r.Rank)
	}
	dcStr := r.DataCenter
	if dcStr == "" {
		dcStr = "-"
	}
	latStr := "超时"
	if r.AvgLatencyMs > 0 {
		latStr = fmt.Sprintf("%.1f ms", r.AvgLatencyMs)
	} else if r.Latency != "" && r.Latency != "-" && r.Latency != "timeout" {
		latStr = r.Latency
	} else if r.Status == "待测试" {
		latStr = "-"
	}
	lossStr := "-"
	if r.PingSent > 0 {
		lossStr = fmt.Sprintf("%.0f%%", r.LossRate)
	}
	speedStr := "-"
	speedColor := th.Colors.TextSecondary
	if r.Speed != "" && r.Speed != "-" {
		if r.Speed == "timeout" {
			speedStr = "超时"
			speedColor = th.Colors.Danger
		} else {
			speedStr = r.Speed + " Mbps"
			speedColor = th.Colors.Success
		}
	}
	statusFg, statusBg := StatusColors(th, r.Status)
	eligible := isPingEligible(r)

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.Box(gtx, bg, color.NRGBA{}, unit.Dp(0), func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						colFixed(gtx, 32, func(gtx layout.Context) layout.Dimensions {
							if !eligible {
								return layout.Dimensions{}
							}
							return widgets.CheckBox(gtx, th, &rw.selectCB, "")
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return rw.rowClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									colFixed(gtx, 52, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(th.Material, unit.Sp(12), rankStr)
										lbl.Font = theme.MonoFont()
										lbl.Color = th.Colors.TextSecondary
										if r.Rank > 0 {
											lbl.Color = th.Colors.AccentText
											lbl.Font.Weight = font.SemiBold
										}
										return lbl.Layout(gtx)
									}),
									colFlex(0.27, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(th.Material, unit.Sp(12.5), r.IP)
										lbl.Font = theme.MonoFont()
										lbl.Color = th.Colors.TextPrimary
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									colFlex(0.18, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(th.Material, unit.Sp(12), dcStr)
										lbl.Color = th.Colors.TextSecondary
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									colFlex(0.15, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(th.Material, unit.Sp(12), latStr)
										lbl.Font = theme.MonoFont()
										lbl.Color = th.Colors.TextPrimary
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									colFlex(0.11, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(th.Material, unit.Sp(12), lossStr)
										lbl.Font = theme.MonoFont()
										lbl.Color = th.Colors.TextSecondary
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									colFlex(0.15, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(th.Material, unit.Sp(12), speedStr)
										lbl.Font = theme.MonoFont()
										lbl.Color = speedColor
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									colFlex(0.14, func(gtx layout.Context) layout.Dimensions {
										return widgets.Badge(gtx, th, r.Status, statusFg, statusBg)
									}),
								)
							})
						}),
						colFixed(gtx, 64, func(gtx layout.Context) layout.Dimensions {
							return widgets.CompactButton(gtx, th, &rw.copyClick, "复制", widgets.ButtonGhost, false)
						}),
					)
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.HLine(gtx, th.Colors.Border)
		}),
	)
}

func isPingEligible(r *models.SpeedTestResult) bool {
	return r.Phase == "ping_done" || r.Status == "Ping完成" || r.Status == "已完成" || r.Status == "低速"
}

func headerLbl(th *theme.AppTheme, text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(th.Material, unit.Sp(11.5), text)
		lbl.Font = theme.BoldFont()
		lbl.Color = th.Colors.TextSecondary
		lbl.MaxLines = 1
		return lbl.Layout(gtx)
	}
}

func colFixed(gtx layout.Context, dp int, w layout.Widget) layout.FlexChild {
	px := gtx.Dp(unit.Dp(dp))
	return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = px
		gtx.Constraints.Max.X = px
		return w(gtx)
	})
}

func colFlex(weight float32, w layout.Widget) layout.FlexChild {
	return layout.Flexed(weight, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, w)
	})
}
