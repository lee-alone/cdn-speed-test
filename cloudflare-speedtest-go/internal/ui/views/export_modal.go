package views

import (
	"fmt"
	"image/color"
	"time"

	"cloudflare-speedtest/internal/app"
	"cloudflare-speedtest/internal/ui/platform"
	"cloudflare-speedtest/internal/ui/theme"
	"cloudflare-speedtest/internal/ui/widgets"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// ExportModal provides an in-app dialog for exporting speedtest results via native SaveFileDialog.
type ExportModal struct {
	Visible bool

	backdropClick widget.Clickable
	formatIdx     int
	fmtBtns       [3]widget.Clickable

	sortIdx  int
	sortBtns [5]widget.Clickable

	ascending     widget.Bool
	qualifiedOnly widget.Bool

	confirmBtn widget.Clickable
	cancelBtn  widget.Clickable
}

var (
	exportFormats = []string{"csv", "json", "txt"}
	exportLabels  = []string{"CSV", "JSON", "TXT"}
	exportSorts   = []string{"stability", "latency", "loss", "speed", "datacenter"}
	exportSortLbl = []string{"稳定性", "延迟", "丢包率", "速度", "机房"}
)

// Open shows the export modal dialog.
func (m *ExportModal) Open(qualifiedDefault bool) {
	m.Visible = true
	m.qualifiedOnly.Value = qualifiedDefault
}

// Layout draws the modal backdrop and export options card when Visible is true.
func (m *ExportModal) Layout(gtx layout.Context, th *theme.AppTheme, host Host) layout.Dimensions {
	if !m.Visible {
		return layout.Dimensions{}
	}

	for i := range m.fmtBtns {
		if m.fmtBtns[i].Clicked(gtx) {
			m.formatIdx = i
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	for i := range m.sortBtns {
		if m.sortBtns[i].Clicked(gtx) {
			m.sortIdx = i
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if m.cancelBtn.Clicked(gtx) || m.backdropClick.Clicked(gtx) {
		m.Visible = false
		gtx.Execute(op.InvalidateCmd{})
		return layout.Dimensions{}
	}
	if m.confirmBtn.Clicked(gtx) {
		opts := app.ExportResultsOptions{
			Format:        exportFormats[m.formatIdx],
			SortBy:        exportSorts[m.sortIdx],
			Ascending:     m.ascending.Value,
			QualifiedOnly: m.qualifiedOnly.Value,
		}
		m.Visible = false
		go func() {
			defName := fmt.Sprintf("cloudflare-speedtest-%s.%s", time.Now().Format("20060102-150405"), opts.Format)
			path, err := platform.SaveFileDialog("导出测试结果", defName, opts.Format, []platform.FileFilter{
				{Label: "导出文件 (*." + opts.Format + ")", Pattern: "*." + opts.Format},
				{Label: "所有文件 (*.*)", Pattern: "*.*"},
			})
			if err != nil {
				host.ShowToast(err.Error(), true)
				return
			}
			if path == "" {
				return
			}
			if err := host.Service().ExportResultsToFile(path, opts); err != nil {
				host.ShowToast("导出失败: "+err.Error(), true)
				return
			}
			host.ShowToast("已导出到: "+path, false)
		}()
		return layout.Dimensions{}
	}

	return layout.Stack{Alignment: layout.Center}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			return m.backdropClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				paint.FillShape(gtx.Ops, color.NRGBA{R: 0, G: 0, B: 0, A: 145}, clip.Rect{Max: gtx.Constraints.Max}.Op())
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X-gtx.Dp(unit.Dp(40)), gtx.Dp(unit.Dp(480)))
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return widgets.Card(gtx, th, unit.Dp(18), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(15), "导出测试结果")
						lbl.Font = theme.BoldFont()
						lbl.Color = th.Colors.TextPrimary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(12), "文件格式")
						lbl.Color = th.Colors.TextSecondary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						opts := make([]widgets.SegmentedOption, len(exportLabels))
						for i := range exportLabels {
							opts[i] = widgets.SegmentedOption{Label: exportLabels[i], Btn: &m.fmtBtns[i]}
						}
						return widgets.SegmentedControl(gtx, th, m.formatIdx, opts, false)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(12), "排序方式")
						lbl.Color = th.Colors.TextSecondary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						opts := make([]widgets.SegmentedOption, len(exportSortLbl))
						for i := range exportSortLbl {
							opts[i] = widgets.SegmentedOption{Label: exportSortLbl[i], Btn: &m.sortBtns[i]}
						}
						return widgets.SegmentedControl(gtx, th, m.sortIdx, opts, false)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.CheckBox(gtx, th, &m.qualifiedOnly, "仅导出优选/已完成节点")
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(16)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.CheckBox(gtx, th, &m.ascending, "反向排列")
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(16)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Spacing: layout.SpaceStart}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.ActionButton(gtx, th, &m.cancelBtn, "取消", widgets.ButtonGhost, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.ActionButton(gtx, th, &m.confirmBtn, "选择保存位置...", widgets.ButtonPrimary, false)
							}),
						)
					}),
				)
			})
		}),
	)
}
