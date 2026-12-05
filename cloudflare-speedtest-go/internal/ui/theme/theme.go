package theme

import (
	"image/color"

	"gioui.org/font"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

// Colors defines semantic colors for a professional workstation desktop UI.
type Colors struct {
	IsDark bool

	WindowBg        color.NRGBA
	SidebarBg       color.NRGBA
	Surface         color.NRGBA
	SurfaceElevated color.NRGBA
	SurfaceHover    color.NRGBA
	SelectedRow     color.NRGBA
	RowStripe       color.NRGBA

	Border       color.NRGBA
	BorderStrong color.NRGBA

	TextPrimary   color.NRGBA
	TextSecondary color.NRGBA
	TextMuted     color.NRGBA

	Accent      color.NRGBA
	AccentSoft  color.NRGBA
	AccentText  color.NRGBA
	Success     color.NRGBA
	SuccessSoft color.NRGBA
	Warning     color.NRGBA
	WarningSoft color.NRGBA
	Danger      color.NRGBA
	DangerSoft  color.NRGBA
	Info        color.NRGBA
	InfoSoft    color.NRGBA
}

// AppTheme wraps Gio's material.Theme with workstation semantic colors and typography helpers.
type AppTheme struct {
	Material *material.Theme
	Colors   Colors
	Mode     string // "dark" or "light"
}

// New creates a new AppTheme initialized with system CJK fonts and the requested theme mode.
func New(mode string) *AppTheme {
	th := material.NewTheme()
	th.Shaper = text.NewShaper(text.WithCollection(LoadFontCollection()))
	th.TextSize = unit.Sp(13)

	at := &AppTheme{
		Material: th,
	}
	at.SetMode(mode)
	return at
}

// SetMode switches between "dark" and "light" palettes.
func (t *AppTheme) SetMode(mode string) {
	if mode != "light" {
		mode = "dark"
	}
	t.Mode = mode
	if mode == "light" {
		t.Colors = lightColors()
	} else {
		t.Colors = darkColors()
	}
	t.Material.Palette = material.Palette{
		Bg:         t.Colors.Surface,
		Fg:         t.Colors.TextPrimary,
		ContrastBg: t.Colors.Accent,
		ContrastFg: color.NRGBA{R: 255, G: 255, B: 255, A: 255},
	}
}

// MonoFont returns a monospace font descriptor for IPs and numeric telemetry.
func MonoFont() font.Font {
	return font.Font{Typeface: "monospace"}
}

// BoldFont returns a semi-bold/bold font descriptor for headings and emphasis.
func BoldFont() font.Font {
	return font.Font{Weight: font.SemiBold}
}

func darkColors() Colors {
	return Colors{
		IsDark:          true,
		WindowBg:        rgb(0x11, 0x15, 0x1C),
		SidebarBg:       rgb(0x16, 0x1B, 0x24),
		Surface:         rgb(0x1B, 0x22, 0x2D),
		SurfaceElevated: rgb(0x22, 0x2B, 0x38),
		SurfaceHover:    rgb(0x27, 0x31, 0x40),
		SelectedRow:     rgba(0x3B, 0x82, 0xF6, 0x28),
		RowStripe:       rgba(0xFF, 0xFF, 0xFF, 0x05),
		Border:          rgb(0x2A, 0x34, 0x44),
		BorderStrong:    rgb(0x3B, 0x48, 0x5E),
		TextPrimary:     rgb(0xEA, 0xEF, 0xF5),
		TextSecondary:   rgb(0x9C, 0xA8, 0xBA),
		TextMuted:       rgb(0x6C, 0x78, 0x8B),
		Accent:          rgb(0x3B, 0x82, 0xF6),
		AccentSoft:      rgba(0x3B, 0x82, 0xF6, 0x2E),
		AccentText:      rgb(0x93, 0xC5, 0xFD),
		Success:         rgb(0x22, 0xC5, 0x5E),
		SuccessSoft:     rgba(0x22, 0xC5, 0x5E, 0x28),
		Warning:         rgb(0xF5, 0x9E, 0x0B),
		WarningSoft:     rgba(0xF5, 0x9E, 0x0B, 0x28),
		Danger:          rgb(0xEF, 0x44, 0x44),
		DangerSoft:      rgba(0xEF, 0x44, 0x44, 0x28),
		Info:            rgb(0x38, 0xBD, 0xF8),
		InfoSoft:        rgba(0x38, 0xBD, 0xF8, 0x26),
	}
}

func lightColors() Colors {
	return Colors{
		IsDark:          false,
		WindowBg:        rgb(0xF3, 0xF5, 0xF8),
		SidebarBg:       rgb(0xEB, 0xEF, 0xF5),
		Surface:         rgb(0xFF, 0xFF, 0xFF),
		SurfaceElevated: rgb(0xF8, 0xFA, 0xFC),
		SurfaceHover:    rgb(0xF1, 0xF5, 0xF9),
		SelectedRow:     rgba(0x25, 0x63, 0xEB, 0x1A),
		RowStripe:       rgba(0x0F, 0x17, 0x2A, 0x04),
		Border:          rgb(0xDC, 0xE2, 0xEC),
		BorderStrong:    rgb(0xBD, 0xC7, 0xD6),
		TextPrimary:     rgb(0x11, 0x18, 0x27),
		TextSecondary:   rgb(0x4B, 0x55, 0x63),
		TextMuted:       rgb(0x6B, 0x72, 0x80),
		Accent:          rgb(0x25, 0x63, 0xEB),
		AccentSoft:      rgba(0x25, 0x63, 0xEB, 0x18),
		AccentText:      rgb(0x1D, 0x4E, 0xD8),
		Success:         rgb(0x16, 0xA3, 0x4A),
		SuccessSoft:     rgba(0x16, 0xA3, 0x4A, 0x1A),
		Warning:         rgb(0xD9, 0x77, 0x06),
		WarningSoft:     rgba(0xD9, 0x77, 0x06, 0x1A),
		Danger:          rgb(0xDC, 0x26, 0x26),
		DangerSoft:      rgba(0xDC, 0x26, 0x26, 0x1A),
		Info:            rgb(0x02, 0x84, 0xC7),
		InfoSoft:        rgba(0x02, 0x84, 0xC7, 0x1A),
	}
}

func rgb(r, g, b uint8) color.NRGBA {
	return color.NRGBA{R: r, G: g, B: b, A: 255}
}

func rgba(r, g, b, a uint8) color.NRGBA {
	return color.NRGBA{R: r, G: g, B: b, A: a}
}
