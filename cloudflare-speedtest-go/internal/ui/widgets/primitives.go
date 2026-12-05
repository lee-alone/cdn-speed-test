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

// ButtonVariant controls visual styling of ActionButton.
type ButtonVariant int

const (
	ButtonPrimary ButtonVariant = iota
	ButtonSuccess
	ButtonDanger
	ButtonSoft
	ButtonGhost
)

// Box paints a rounded surface with an optional 1px hairline border around child.
func Box(gtx layout.Context, bg, border color.NRGBA, radiusDp unit.Dp, content layout.Widget) layout.Dimensions {
	radius := gtx.Dp(radiusDp)
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			rect := image.Rectangle{Max: gtx.Constraints.Min}
			rr := clip.UniformRRect(rect, radius)
			paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			if border.A == 0 {
				return content(gtx)
			}
			return widget.Border{
				Color:        border,
				CornerRadius: radiusDp,
				Width:        unit.Dp(1),
			}.Layout(gtx, content)
		}),
	)
}

// Card draws an elevated workstation card container with subtle padding and border.
func Card(gtx layout.Context, th *theme.AppTheme, pad unit.Dp, content layout.Widget) layout.Dimensions {
	return Box(gtx, th.Colors.Surface, th.Colors.Border, unit.Dp(6), func(gtx layout.Context) layout.Dimensions {
		return layout.UniformInset(pad).Layout(gtx, content)
	})
}

// HLine draws a horizontal 1dp divider line.
func HLine(gtx layout.Context, c color.NRGBA) layout.Dimensions {
	h := max(1, gtx.Dp(unit.Dp(1)))
	size := image.Point{X: gtx.Constraints.Max.X, Y: h}
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: size}.Op())
	return layout.Dimensions{Size: size}
}

// VLine draws a vertical 1dp divider line.
func VLine(gtx layout.Context, c color.NRGBA, heightDp unit.Dp) layout.Dimensions {
	w := max(1, gtx.Dp(unit.Dp(1)))
	h := gtx.Dp(heightDp)
	if h == 0 {
		h = gtx.Constraints.Max.Y
	}
	size := image.Point{X: w, Y: h}
	paint.FillShape(gtx.Ops, c, clip.Rect{Max: size}.Op())
	return layout.Dimensions{Size: size}
}

// ActionButton renders a crisp, flat workstation button with hover and disabled states.
func ActionButton(gtx layout.Context, th *theme.AppTheme, btn *widget.Clickable, label string, variant ButtonVariant, disabled bool) layout.Dimensions {
	if disabled {
		gtx = gtx.Disabled()
	}

	var bg, fg, border color.NRGBA
	switch variant {
	case ButtonPrimary:
		bg = th.Colors.Accent
		fg = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	case ButtonSuccess:
		bg = th.Colors.Success
		fg = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	case ButtonDanger:
		bg = th.Colors.Danger
		fg = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
	case ButtonSoft:
		bg = th.Colors.AccentSoft
		fg = th.Colors.AccentText
		border = th.Colors.Border
	default: // ButtonGhost
		bg = th.Colors.SurfaceElevated
		fg = th.Colors.TextPrimary
		border = th.Colors.Border
	}

	if disabled {
		bg.A = uint8(float32(bg.A) * 0.45)
		fg.A = uint8(float32(fg.A) * 0.45)
		border.A = uint8(float32(border.A) * 0.45)
	} else if btn.Hovered() {
		if variant == ButtonGhost || variant == ButtonSoft {
			bg = th.Colors.SurfaceHover
			border = th.Colors.BorderStrong
		} else {
			bg = darkenOrBrighten(bg, th.Colors.IsDark)
		}
	}

	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return Box(gtx, bg, border, unit.Dp(5), func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th.Material, unit.Sp(12.5), label)
				lbl.Color = fg
				lbl.Font.Weight = font.Medium
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
		})
	})
}

// CompactButton renders a smaller inline button suitable for table rows and toolbars.
func CompactButton(gtx layout.Context, th *theme.AppTheme, btn *widget.Clickable, label string, variant ButtonVariant, disabled bool) layout.Dimensions {
	if disabled {
		gtx = gtx.Disabled()
	}
	bg := th.Colors.SurfaceElevated
	fg := th.Colors.TextPrimary
	border := th.Colors.Border
	switch variant {
	case ButtonPrimary:
		bg = th.Colors.Accent
		fg = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
		border = color.NRGBA{}
	case ButtonSoft:
		bg = th.Colors.AccentSoft
		fg = th.Colors.AccentText
	case ButtonDanger:
		bg = th.Colors.DangerSoft
		fg = th.Colors.Danger
	}
	if !disabled && btn.Hovered() {
		if variant == ButtonPrimary {
			bg = darkenOrBrighten(bg, th.Colors.IsDark)
		} else {
			bg = th.Colors.SurfaceHover
		}
	}
	if disabled {
		bg.A = uint8(float32(bg.A) * 0.45)
		fg.A = uint8(float32(fg.A) * 0.45)
	}

	return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return Box(gtx, bg, border, unit.Dp(4), func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th.Material, unit.Sp(11.5), label)
				lbl.Color = fg
				lbl.Font.Weight = font.Medium
				lbl.MaxLines = 1
				return lbl.Layout(gtx)
			})
		})
	})
}

// Badge renders a compact status or tag pill.
func Badge(gtx layout.Context, th *theme.AppTheme, text string, fg, bg color.NRGBA) layout.Dimensions {
	return Box(gtx, bg, color.NRGBA{}, unit.Dp(4), func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2), Left: unit.Dp(7), Right: unit.Dp(7)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			lbl := material.Label(th.Material, unit.Sp(11), text)
			lbl.Color = fg
			lbl.Font.Weight = font.Medium
			lbl.MaxLines = 1
			return lbl.Layout(gtx)
		})
	})
}

// SegmentedOption describes one button in a segmented pill control.
type SegmentedOption struct {
	Label string
	Btn   *widget.Clickable
}

// SegmentedControl renders a crisp segmented selector for mutually exclusive options.
func SegmentedControl(gtx layout.Context, th *theme.AppTheme, activeIdx int, options []SegmentedOption, disabled bool) layout.Dimensions {
	if disabled {
		gtx = gtx.Disabled()
	}
	return Box(gtx, th.Colors.WindowBg, th.Colors.Border, unit.Dp(5), func(gtx layout.Context) layout.Dimensions {
		return layout.UniformInset(unit.Dp(2)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			children := make([]layout.FlexChild, 0, len(options))
			for i, opt := range options {
				active := i == activeIdx
				btn := opt.Btn
				label := opt.Label
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					bg := color.NRGBA{}
					fg := th.Colors.TextSecondary
					if active {
						bg = th.Colors.Accent
						fg = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
					} else if btn.Hovered() && !disabled {
						bg = th.Colors.SurfaceHover
						fg = th.Colors.TextPrimary
					}
					if disabled {
						fg.A = uint8(float32(fg.A) * 0.5)
					}
					return btn.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return Box(gtx, bg, color.NRGBA{}, unit.Dp(4), func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(th.Material, unit.Sp(12), label)
								lbl.Color = fg
								lbl.Font.Weight = font.Medium
								lbl.MaxLines = 1
								return lbl.Layout(gtx)
							})
						})
					})
				}))
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
		})
	})
}

// TextInput renders an editable text box with a hairline border and subtle elevated fill.
func TextInput(gtx layout.Context, th *theme.AppTheme, ed *widget.Editor, hint string, mono bool) layout.Dimensions {
	border := th.Colors.Border
	if gtx.Focused(ed) {
		border = th.Colors.Accent
	}
	return Box(gtx, th.Colors.WindowBg, border, unit.Dp(5), func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			style := material.Editor(th.Material, ed, hint)
			style.TextSize = unit.Sp(12.5)
			style.Color = th.Colors.TextPrimary
			style.HintColor = th.Colors.TextMuted
			if mono {
				style.Font = theme.MonoFont()
			}
			return style.Layout(gtx)
		})
	})
}

// CheckBox renders a compact Material checkbox styled with theme colors.
func CheckBox(gtx layout.Context, th *theme.AppTheme, cb *widget.Bool, label string) layout.Dimensions {
	style := material.CheckBox(th.Material, cb, label)
	style.Size = unit.Dp(16)
	style.TextSize = unit.Sp(12.5)
	style.Color = th.Colors.TextPrimary
	style.IconColor = th.Colors.Accent
	return style.Layout(gtx)
}

func darkenOrBrighten(c color.NRGBA, isDark bool) color.NRGBA {
	shift := func(v uint8, delta int) uint8 {
		n := int(v) + delta
		if n < 0 {
			return 0
		}
		if n > 255 {
			return 255
		}
		return uint8(n)
	}
	d := -16
	if isDark {
		d = 18
	}
	return color.NRGBA{R: shift(c.R, d), G: shift(c.G, d), B: shift(c.B, d), A: c.A}
}
