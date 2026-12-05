package views

import (
	"fmt"
	"image"
	"image/color"
	"strings"
	"sync"

	"cloudflare-speedtest/internal/app"
	"cloudflare-speedtest/internal/ui/theme"
	"cloudflare-speedtest/internal/ui/widgets"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type dcPickerRowWidgets struct {
	check    widget.Bool
	rowClick widget.Clickable
	quickBtn widget.Clickable
}

// DCPickerModal provides a focused modal dialog for choosing target datacenters
// with region filters, cached-data filter, search, and one-click single-DC selection.
type DCPickerModal struct {
	Visible bool

	mu            sync.Mutex
	options       []app.DataCenterOption
	draftSelected map[string]bool
	loaded        bool
	lastDataVer   uint64
	lastIPType    string
	lastUseTLS    bool
	loader        asyncLoad[dataScope]

	backdropClick widget.Clickable
	closeBtn      widget.Clickable
	searchEd      widget.Editor
	regionIdx     int
	regionBtns    [6]widget.Clickable
	cachedOnly    widget.Bool
	selAllVisBtn  widget.Clickable
	clearDraftBtn widget.Clickable
	useAllModeBtn widget.Clickable
	confirmBtn    widget.Clickable

	list widget.List
	rows map[string]*dcPickerRowWidgets
}

var dcRegionLabels = []string{"全部地区", "亚太", "北美", "欧洲", "大洋洲", "其他"}

// NewDCPickerModal creates an initialized datacenter picker modal.
func NewDCPickerModal() *DCPickerModal {
	m := &DCPickerModal{
		draftSelected: make(map[string]bool),
		list:          widget.List{List: layout.List{Axis: layout.Vertical}},
		rows:          make(map[string]*dcPickerRowWidgets),
	}
	m.searchEd.SingleLine = true
	return m
}

// Open shows the datacenter picker modal and syncs its draft selection from current Service state.
func (m *DCPickerModal) Open(host Host) {
	snap := host.Snapshot()
	m.mu.Lock()
	clear(m.draftSelected)
	for _, code := range snap.SelectedDCs {
		m.draftSelected[code] = true
	}
	m.Visible = true
	m.mu.Unlock()
	m.ensureLoaded(host)
	host.Invalidate()
}

func (m *DCPickerModal) ensureLoaded(host Host) {
	svc := host.Service()
	ver := svc.DataVersion()
	cfg := svc.GetConfig()

	m.mu.Lock()
	upToDate := m.loaded && m.lastDataVer == ver && m.lastIPType == cfg.Test.IPType && m.lastUseTLS == cfg.Test.UseTLS
	m.mu.Unlock()
	if upToDate && !m.loader.running {
		return
	}
	m.refresh(host)
}

func (m *DCPickerModal) refresh(host Host) {
	scope := currentScope(host)
	m.loader.request(scope, host.PostUI, func() bool { return currentScope(host) == scope }, func() func() {
		opts, _, _, err := host.Service().GetDataCentersForScope(scope.ipType, &scope.useTLS)
		return func() {
			m.mu.Lock()
			m.options = opts
			m.lastDataVer = scope.version
			m.lastIPType = scope.ipType
			m.lastUseTLS = scope.useTLS
			m.loaded = true
			m.mu.Unlock()
			if err != nil {
				host.ShowToast(err.Error(), true)
			}
		}
	})
}

// Layout draws the datacenter picker modal when Visible is true.
func (m *DCPickerModal) Layout(gtx layout.Context, th *theme.AppTheme, host Host) layout.Dimensions {
	if !m.Visible {
		return layout.Dimensions{}
	}
	m.ensureLoaded(host)

	snap := host.Snapshot()
	cfg := host.Service().GetConfig()

	if m.closeBtn.Clicked(gtx) || m.backdropClick.Clicked(gtx) {
		m.Visible = false
		gtx.Execute(op.InvalidateCmd{})
		return layout.Dimensions{}
	}
	for i := range m.regionBtns {
		if m.regionBtns[i].Clicked(gtx) {
			m.regionIdx = i
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if m.cachedOnly.Update(gtx) {
		gtx.Execute(op.InvalidateCmd{})
	}
	for {
		if _, ok := m.searchEd.Update(gtx); !ok {
			break
		}
	}

	m.mu.Lock()
	opts := append([]app.DataCenterOption(nil), m.options...)
	loading := m.loader.running && !m.loaded
	draftCount := m.draftCountLocked()
	m.mu.Unlock()

	query := strings.ToLower(strings.TrimSpace(m.searchEd.Text()))
	visible := make([]app.DataCenterOption, 0, len(opts))
	for _, o := range opts {
		if !matchRegionIdx(o.Region, m.regionIdx) {
			continue
		}
		if m.cachedOnly.Value && o.CensusCount == 0 && o.ManualCount == 0 {
			continue
		}
		if query != "" &&
			!strings.Contains(strings.ToLower(o.Code), query) &&
			!strings.Contains(strings.ToLower(o.FriendlyName), query) &&
			!strings.Contains(strings.ToLower(o.Region), query) {
			continue
		}
		visible = append(visible, o)
	}

	if m.selAllVisBtn.Clicked(gtx) && len(visible) > 0 {
		m.mu.Lock()
		for _, o := range visible {
			m.draftSelected[o.Code] = true
		}
		draftCount = m.draftCountLocked()
		m.mu.Unlock()
		gtx.Execute(op.InvalidateCmd{})
	}
	if m.clearDraftBtn.Clicked(gtx) {
		m.mu.Lock()
		clear(m.draftSelected)
		draftCount = 0
		m.mu.Unlock()
		gtx.Execute(op.InvalidateCmd{})
	}
	if m.useAllModeBtn.Clicked(gtx) && !snap.Testing {
		if err := host.Service().SetDataCenterFilter("all", nil); err != nil {
			host.ShowToast(err.Error(), true)
		} else {
			m.Visible = false
			host.ShowToast("已切换为：全部数据中心", false)
		}
		return layout.Dimensions{}
	}
	if m.confirmBtn.Clicked(gtx) && !snap.Testing && draftCount > 0 {
		selected := m.collectDraftSelected()
		if err := host.Service().SetDataCenterFilter("selected", selected); err != nil {
			host.ShowToast(err.Error(), true)
		} else {
			m.Visible = false
			host.ShowToast(fmt.Sprintf("已选定 %d 个目标机房", len(selected)), false)
		}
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
			maxW := min(gtx.Constraints.Max.X-gtx.Dp(unit.Dp(48)), gtx.Dp(unit.Dp(760)))
			maxH := min(gtx.Constraints.Max.Y-gtx.Dp(unit.Dp(48)), gtx.Dp(unit.Dp(620)))
			gtx.Constraints.Max.X = maxW
			gtx.Constraints.Min.X = maxW
			gtx.Constraints.Max.Y = maxH
			gtx.Constraints.Min.Y = min(maxH, gtx.Dp(unit.Dp(460)))

			return widgets.Card(gtx, th, unit.Dp(16), func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.layoutHeader(gtx, th, cfg.Test.IPType, cfg.Test.UseTLS, draftCount)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.layoutFilters(gtx, th, len(visible))
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.HLine(gtx, th.Colors.Border)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if loading {
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(th.Material, unit.Sp(13), "正在加载机房列表...")
								lbl.Color = th.Colors.TextMuted
								return lbl.Layout(gtx)
							})
						}
						if len(visible) == 0 {
							return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(th.Material, unit.Sp(13), "当前筛选条件下无匹配机房")
								lbl.Color = th.Colors.TextMuted
								return lbl.Layout(gtx)
							})
						}
						return material.List(th.Material, &m.list).Layout(gtx, len(visible), func(gtx layout.Context, idx int) layout.Dimensions {
							return m.layoutRow(gtx, th, host, visible[idx], snap.Testing)
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.HLine(gtx, th.Colors.Border)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return m.layoutFooter(gtx, th, draftCount, snap.Testing)
					}),
				)
			})
		}),
	)
}

func (m *DCPickerModal) layoutHeader(gtx layout.Context, th *theme.AppTheme, ipType string, useTLS bool, draftCount int) layout.Dimensions {
	tlsStr := "HTTP"
	if useTLS {
		tlsStr = "TLS"
	}
	scopeText := fmt.Sprintf("%s · %s · 已选 %d 个机房（点击“仅选此”可单选直达）", strings.ToUpper(ipType), tlsStr, draftCount)

	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th.Material, unit.Sp(15), "选择目标数据中心")
					lbl.Font = theme.BoldFont()
					lbl.Color = th.Colors.TextPrimary
					return lbl.Layout(gtx)
				}),
				layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th.Material, unit.Sp(11.5), scopeText)
					lbl.Color = th.Colors.TextSecondary
					return lbl.Layout(gtx)
				}),
			)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.CompactButton(gtx, th, &m.closeBtn, "关闭", widgets.ButtonGhost, false)
		}),
	)
}

func (m *DCPickerModal) layoutFilters(gtx layout.Context, th *theme.AppTheme, visibleCount int) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return widgets.TextInput(gtx, th, &m.searchEd, "搜索机房代码或城市（如 HKG, NRT, SIN, Tokyo）...", false)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.CheckBox(gtx, th, &m.cachedOnly, "仅看已有缓存")
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.CompactButton(gtx, th, &m.selAllVisBtn, fmt.Sprintf("全选可见 (%d)", visibleCount), widgets.ButtonGhost, visibleCount == 0)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return widgets.CompactButton(gtx, th, &m.clearDraftBtn, "清空", widgets.ButtonGhost, false)
				}),
			)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			children := make([]layout.FlexChild, 0, len(dcRegionLabels))
			for i, label := range dcRegionLabels {
				idx := i
				lbl := label
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return widgets.FilterChip(gtx, th, &m.regionBtns[idx], lbl, m.regionIdx == idx, false)
					})
				}))
			}
			return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx, children...)
		}),
	)
}

func (m *DCPickerModal) layoutRow(gtx layout.Context, th *theme.AppTheme, host Host, opt app.DataCenterOption, testing bool) layout.Dimensions {
	rw, ok := m.rows[opt.Code]
	if !ok {
		rw = &dcPickerRowWidgets{}
		m.rows[opt.Code] = rw
	}

	m.mu.Lock()
	checked := m.draftSelected[opt.Code]
	m.mu.Unlock()
	rw.check.Value = checked

	if rw.check.Update(gtx) {
		m.mu.Lock()
		if rw.check.Value {
			m.draftSelected[opt.Code] = true
		} else {
			delete(m.draftSelected, opt.Code)
		}
		m.mu.Unlock()
		gtx.Execute(op.InvalidateCmd{})
	}
	if rw.rowClick.Clicked(gtx) {
		m.mu.Lock()
		if m.draftSelected[opt.Code] {
			delete(m.draftSelected, opt.Code)
		} else {
			m.draftSelected[opt.Code] = true
		}
		m.mu.Unlock()
		gtx.Execute(op.InvalidateCmd{})
	}
	if rw.quickBtn.Clicked(gtx) && !testing {
		if err := host.Service().SetDataCenterFilter("selected", []string{opt.Code}); err != nil {
			host.ShowToast(err.Error(), true)
		} else {
			m.Visible = false
			host.ShowToast("已选定目标机房: "+opt.FriendlyName, false)
		}
		return layout.Dimensions{}
	}

	bg := color.NRGBA{}
	if checked {
		bg = th.Colors.SelectedRow
	} else if rw.rowClick.Hovered() {
		bg = th.Colors.SurfaceHover
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.Box(gtx, bg, color.NRGBA{}, unit.Dp(4), func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: unit.Dp(5), Bottom: unit.Dp(5), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.CheckBox(gtx, th, &rw.check, "")
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return rw.rowClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(4), Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											gtx.Constraints.Min.X = gtx.Dp(unit.Dp(46))
											lbl := material.Label(th.Material, unit.Sp(12.5), opt.Code)
											lbl.Font = font.Font{Typeface: "monospace", Weight: font.Bold}
											lbl.Color = th.Colors.AccentText
											return lbl.Layout(gtx)
										}),
										layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
										layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											lbl := material.Label(th.Material, unit.Sp(12.5), opt.FriendlyName)
											lbl.Color = th.Colors.TextPrimary
											lbl.MaxLines = 1
											return lbl.Layout(gtx)
										}),
										layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											if opt.Region == "" {
												return layout.Dimensions{}
											}
											return widgets.Badge(gtx, th, shortRegionLabel(opt.Region), th.Colors.TextSecondary, th.Colors.SurfaceElevated)
										}),
										layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											if opt.CensusCount == 0 && opt.ManualCount == 0 {
												return layout.Dimensions{}
											}
											text := fmt.Sprintf("段 %d", opt.CensusCount)
											if opt.ManualCount > 0 {
												text += fmt.Sprintf(" · 参 %d", opt.ManualCount)
											}
											if opt.MinLatencyMs > 0 {
												text += fmt.Sprintf(" · %.0fms", opt.MinLatencyMs)
											}
											return widgets.Badge(gtx, th, text, th.Colors.Success, th.Colors.SuccessSoft)
										}),
									)
								})
							})
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.CompactButton(gtx, th, &rw.quickBtn, "仅选此", widgets.ButtonSoft, testing)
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

func (m *DCPickerModal) layoutFooter(gtx layout.Context, th *theme.AppTheme, draftCount int, testing bool) layout.Dimensions {
	confirmLabel := "确认选择"
	if draftCount > 0 {
		confirmLabel = fmt.Sprintf("确认选择 (%d)", draftCount)
	}
	return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.ActionButton(gtx, th, &m.useAllModeBtn, "使用全部机房", widgets.ButtonGhost, testing)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X}}
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.ActionButton(gtx, th, &m.closeBtn, "取消", widgets.ButtonGhost, false)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.ActionButton(gtx, th, &m.confirmBtn, confirmLabel, widgets.ButtonPrimary, testing || draftCount == 0)
		}),
	)
}

func (m *DCPickerModal) draftCountLocked() int {
	n := 0
	for _, ok := range m.draftSelected {
		if ok {
			n++
		}
	}
	return n
}

func (m *DCPickerModal) collectDraftSelected() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.draftSelected))
	for _, o := range m.options {
		if m.draftSelected[o.Code] {
			out = append(out, o.Code)
		}
	}
	if len(out) == 0 {
		for code, ok := range m.draftSelected {
			if ok {
				out = append(out, code)
			}
		}
	}
	return out
}

func matchRegionIdx(region string, idx int) bool {
	if idx == 0 {
		return true
	}
	r := strings.ToLower(strings.TrimSpace(region))
	switch idx {
	case 1:
		return strings.Contains(r, "asia")
	case 2:
		return strings.Contains(r, "north america")
	case 3:
		return strings.Contains(r, "europe")
	case 4:
		return strings.Contains(r, "oceania")
	default:
		return !strings.Contains(r, "asia") &&
			!strings.Contains(r, "north america") &&
			!strings.Contains(r, "europe") &&
			!strings.Contains(r, "oceania")
	}
}

func shortRegionLabel(region string) string {
	r := strings.ToLower(strings.TrimSpace(region))
	switch {
	case strings.Contains(r, "asia"):
		return "亚太"
	case strings.Contains(r, "north america"):
		return "北美"
	case strings.Contains(r, "south america"):
		return "南美"
	case strings.Contains(r, "europe"):
		return "欧洲"
	case strings.Contains(r, "oceania"):
		return "大洋洲"
	case strings.Contains(r, "middle east"):
		return "中东"
	case strings.Contains(r, "africa"):
		return "非洲"
	default:
		return region
	}
}
