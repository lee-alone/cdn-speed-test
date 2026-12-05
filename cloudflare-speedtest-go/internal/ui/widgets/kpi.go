package widgets

import (
	"image"
	"image/color"

	"cloudflare-speedtest/internal/ui/theme"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// MetricTile renders a compact KPI telemetry card with label, monospace value, and optional subtitle.
func MetricTile(gtx layout.Context, th *theme.AppTheme, label, value, sub string, accent color.NRGBA) layout.Dimensions {
	return Box(gtx, th.Colors.Surface, th.Colors.Border, unit.Dp(6), func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(9), Bottom: unit.Dp(9), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th.Material, unit.Sp(11.5), label)
					lbl.Color = th.Colors.TextSecondary
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th.Material, unit.Sp(18), value)
					lbl.Font = font.Font{Typeface: "monospace", Weight: font.SemiBold}
					lbl.Color = accent
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if sub == "" {
						return layout.Dimensions{}
					}
					return layout.Inset{Top: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(11), sub)
						lbl.Color = th.Colors.TextMuted
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					})
				}),
			)
		})
	})
}

// ProgressStrip draws a sleek 4dp progress bar across the available width.
func ProgressStrip(gtx layout.Context, th *theme.AppTheme, progress float32, barColor color.NRGBA) layout.Dimensions {
	if progress < 0 {
		progress = 0
	}
	if progress > 1 {
		progress = 1
	}
	w := gtx.Constraints.Max.X
	h := max(2, gtx.Dp(unit.Dp(4)))
	radius := h / 2

	track := image.Point{X: w, Y: h}
	paint.FillShape(gtx.Ops, th.Colors.Border, clip.UniformRRect(image.Rectangle{Max: track}, radius).Op(gtx.Ops))

	fillW := int(float32(w) * progress)
	if fillW > 0 {
		paint.FillShape(gtx.Ops, barColor, clip.UniformRRect(image.Rectangle{Max: image.Point{X: fillW, Y: h}}, radius).Op(gtx.Ops))
	}
	return layout.Dimensions{Size: track}
}
