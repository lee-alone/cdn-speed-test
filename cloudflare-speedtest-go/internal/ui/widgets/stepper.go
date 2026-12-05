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
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// StepState controls visual emphasis of a linear workflow step header.
type StepState int

const (
	StepPending StepState = iota
	StepActive
	StepDone
)

// StepHeader renders a numbered circular step badge paired with a step title.
func StepHeader(gtx layout.Context, th *theme.AppTheme, num, title string, state StepState) layout.Dimensions {
	badgeBg := th.Colors.SurfaceElevated
	badgeFg := th.Colors.TextSecondary
	titleFg := th.Colors.TextPrimary
	switch state {
	case StepActive:
		badgeBg = th.Colors.Accent
		badgeFg = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	case StepDone:
		badgeBg = th.Colors.SuccessSoft
		badgeFg = th.Colors.Success
	}

	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			size := gtx.Dp(unit.Dp(18))
			return layout.Stack{Alignment: layout.Center}.Layout(gtx,
				layout.Expanded(func(gtx layout.Context) layout.Dimensions {
					rect := image.Rectangle{Max: image.Point{X: size, Y: size}}
					paint.FillShape(gtx.Ops, badgeBg, clip.UniformRRect(rect, size/2).Op(gtx.Ops))
					return layout.Dimensions{Size: image.Point{X: size, Y: size}}
				}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th.Material, unit.Sp(10.5), num)
					lbl.Font = font.Font{Typeface: "monospace", Weight: font.Bold}
					lbl.Color = badgeFg
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(th.Material, unit.Sp(12), title)
			lbl.Font = theme.BoldFont()
			lbl.Color = titleFg
			lbl.MaxLines = 1
			return lbl.Layout(gtx)
		}),
	)
}

// FilterChip renders a compact toggleable pill button for region filters or quick presets.
func FilterChip(gtx layout.Context, th *theme.AppTheme, btn *widget.Clickable, label string, active, disabled bool) layout.Dimensions {
	if disabled {
		gtx = gtx.Disabled()
	}
	bg := th.Colors.WindowBg
	fg := th.Colors.TextSecondary
	border := th.Colors.Border
	if active {
		bg = th.Colors.AccentSoft
		fg = th.Colors.AccentText
		border = th.Colors.Accent
	} else if btn.Hovered() && !disabled {
		bg = th.Colors.SurfaceHover
		fg = th.Colors.TextPrimary
		border = th.Colors.BorderStrong
	}
	if disabled {
		bg.A = uint8(float32(bg.A) * 0.5)
		fg.A = uint8(float32(fg.A) * 0.5)
	}

	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return Box(gtx, bg, border, unit.Dp(12), func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th.Material, unit.Sp(11.5), label)
				lbl.Color = fg
				if active {
					lbl.Font = theme.BoldFont()
				}
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
		})
	})
}

// StepArrow renders a subtle directional connector between linear workflow steps.
func StepArrow(gtx layout.Context, th *theme.AppTheme) layout.Dimensions {
	return layout.Inset{Left: unit.Dp(6), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(th.Material, unit.Sp(13), "→")
		lbl.Color = th.Colors.TextMuted
		return lbl.Layout(gtx)
	})
}
