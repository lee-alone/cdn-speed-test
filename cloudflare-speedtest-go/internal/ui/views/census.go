package views

import (
	"fmt"
	"image/color"
	"strings"
	"sync"

	"cloudflare-speedtest/internal/app"
	"cloudflare-speedtest/internal/ui/theme"
	"cloudflare-speedtest/internal/ui/widgets"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type dcRowWidgets struct {
	check    widget.Bool
	rowClick widget.Clickable
}

// CensusView implements the Master-Detail datacenter census, targeted deep scan, and export workspace.
type CensusView struct {
	profile          profileSwitch
	mu               sync.Mutex
	summary          *app.CensusSummary
	options          []app.DataCenterOption
	filterMode       string
	selectedCode     string
	exportData       *app.ColoExportData
	deepEstimateText string
	loaded           bool
	refreshSeq       uint64
	loader           asyncLoad[censusLoadKey]
	exportLoader     asyncLoad[exportLoadKey]
	estimateLoader   asyncLoad[estimateLoadKey]
	lastDataVer      uint64
	lastIPType       string
	lastUseTLS       bool

	modeBtns          [2]widget.Clickable
	ipTypeBtns        [2]widget.Clickable
	censusAllBtn      widget.Clickable
	censusMissBtn     widget.Clickable
	censusDeepBtn     widget.Clickable
	censusClrBtn      widget.Clickable
	refreshBtn        widget.Clickable
	selectAllBtn      widget.Clickable
	clearSelBtn       widget.Clickable
	deepRoundIdx      int
	deepRoundBtns     [2]widget.Clickable
	includeAdjacentCB widget.Bool
	skipVerifiedCB    widget.Bool

	copyIPsBtn    widget.Clickable
	saveTxtBtn    widget.Clickable
	saveJsonBtn   widget.Clickable
	fillVerBtn    widget.Clickable
	useForTestBtn widget.Clickable
	deepThisBtn   widget.Clickable

	searchEd   widget.Editor
	dcList     widget.List
	exportList widget.List
	dcRows     map[string]*dcRowWidgets
}

type censusLoadKey struct {
	scope     dataScope
	selection uint64
}
type exportLoadKey struct {
	scope dataScope
	code  string
}
type estimateLoadKey struct {
	scope          dataScope
	targets        string
	samples        int
	adjacent, skip bool
}

// NewCensusView creates the datacenter & prefix census view.
func NewCensusView() *CensusView {
	v := &CensusView{
		dcList:     widget.List{List: layout.List{Axis: layout.Vertical}},
		exportList: widget.List{List: layout.List{Axis: layout.Vertical}},
		dcRows:     make(map[string]*dcRowWidgets),
	}
	v.searchEd.SingleLine = true
	v.includeAdjacentCB.Value = true
	v.skipVerifiedCB.Value = true
	return v
}

// EnsureLoaded serves cached in-memory data when neither disk stamps nor config scope changed,
// and triggers an asynchronous refresh only when stale or not yet loaded.
func (v *CensusView) EnsureLoaded(host Host) {
	svc := host.Service()
	ver := svc.DataVersion()
	cfg := svc.GetConfig()

	v.mu.Lock()
	upToDate := v.loaded && v.lastDataVer == ver && v.lastIPType == cfg.Test.IPType && v.lastUseTLS == cfg.Test.UseTLS
	v.mu.Unlock()
	if upToDate && !v.loader.running {
		return
	}
	v.Refresh(host)
}

// Refresh reloads census summary, datacenter list, and active export preview from Service.
func (v *CensusView) Refresh(host Host) {
	scope := currentScope(host)
	seq := v.refreshSeq
	v.loader.request(censusLoadKey{scope, seq}, host.PostUI, func() bool {
		return currentScope(host) == scope && v.refreshSeq == seq
	}, func() func() {
		svc := host.Service()
		sum, sumErr := svc.GetPrefixCensus(scope.ipType, &scope.useTLS)
		opts, mode, _, err := svc.GetDataCentersForScope(scope.ipType, &scope.useTLS)
		return func() {
			v.mu.Lock()
			v.summary = sum
			v.options = opts
			v.filterMode = mode
			v.lastDataVer = scope.version
			v.lastIPType = scope.ipType
			v.lastUseTLS = scope.useTLS
			if v.selectedCode == "" && len(opts) > 0 {
				for _, o := range opts {
					if o.CensusCount > 0 || o.ManualCount > 0 {
						v.selectedCode = o.Code
						break
					}
				}
				if v.selectedCode == "" {
					v.selectedCode = opts[0].Code
				}
			}
			code := v.selectedCode
			v.loaded = true
			v.mu.Unlock()
			if err != nil {
				host.ShowToast(err.Error(), true)
			} else if sumErr != nil {
				host.ShowToast(sumErr.Error(), true)
			}

			v.refreshDeepEstimate(host)
			if code != "" {
				v.loadColoExport(host, code)
			}
		}
	})
}

func (v *CensusView) loadColoExport(host Host, code string) {
	scope := currentScope(host)
	v.exportData = nil
	v.exportLoader.request(exportLoadKey{scope, code}, host.PostUI, func() bool {
		return currentScope(host) == scope && v.selectedCode == code
	}, func() func() {
		data, err := host.Service().GetColoExportData(code, scope.ipType, &scope.useTLS)
		return func() {
			v.exportData = data
			if err != nil {
				host.ShowToast(err.Error(), true)
			}
		}
	})
}

func (v *CensusView) deepSamples() int {
	if v.deepRoundIdx == 1 {
		return 5
	}
	return 3
}

func (v *CensusView) deepTargetsLocked() ([]string, bool) {
	selected := make([]string, 0)
	for _, opt := range v.options {
		if opt.Selected {
			selected = append(selected, opt.Code)
		}
	}
	if len(selected) > 0 {
		return selected, true
	}
	if v.selectedCode != "" {
		return []string{v.selectedCode}, false
	}
	return nil, false
}

func (v *CensusView) refreshDeepEstimate(host Host) {
	v.mu.Lock()
	targets, _ := v.deepTargetsLocked()
	v.mu.Unlock()

	if len(targets) == 0 {
		v.mu.Lock()
		v.deepEstimateText = "请先勾选或选中机房后定向深挖"
		v.mu.Unlock()
		return
	}

	opts := app.DeepCensusOptions{
		TargetColos:      targets,
		Samples:          v.deepSamples(),
		IncludeAdjacent:  v.includeAdjacentCB.Value,
		SkipWellVerified: v.skipVerifiedCB.Value,
	}
	scope := currentScope(host)
	key := estimateLoadKey{scope, strings.Join(targets, ","), opts.Samples, opts.IncludeAdjacent, opts.SkipWellVerified}
	v.estimateLoader.request(key, host.PostUI, func() bool {
		now, _ := v.deepTargetsLocked()
		return currentScope(host) == scope && strings.Join(now, ",") == key.targets && v.deepSamples() == key.samples && v.includeAdjacentCB.Value == key.adjacent && v.skipVerifiedCB.Value == key.skip
	}, func() func() {
		plan, err := host.Service().EstimateDeepCensus(opts)
		var text string
		if err != nil {
			text = err.Error()
		} else {
			adjNote := ""
			if plan.AdjacentCount > 0 {
				adjNote = fmt.Sprintf("+%d邻段", plan.AdjacentCount)
			}
			skipNote := ""
			if plan.SkippedCount > 0 {
				skipNote = fmt.Sprintf("，跳过%d已确认", plan.SkippedCount)
			}
			text = fmt.Sprintf("预计深挖 %d%s 段 × %d轮 = %d 次探测%s",
				plan.MatchedCount, adjNote, plan.Samples, plan.EstimatedProbes, skipNote)
		}

		return func() { v.deepEstimateText = text }
	})
}

// Layout renders the census top controls and Master-Detail datacenter/export split.
func (v *CensusView) Layout(gtx layout.Context, th *theme.AppTheme, host Host) layout.Dimensions {
	v.EnsureLoaded(host)

	snap := host.Snapshot()
	svc := host.Service()
	cfg := svc.GetConfig()

	for i, nextType := range []string{"ipv4", "ipv6"} {
		if v.ipTypeBtns[i].Clicked(gtx) && !snap.Testing && !v.profile.pending && cfg.Test.IPType != nextType {
			v.profile.apply(host, nextType, cfg.Test.PingMethod, cfg.Test.UseTLS, func() {
				host.ShowToast("已切换普查与测速协议: "+strings.ToUpper(nextType), false)
				v.Refresh(host)
			})
		}
	}

	if v.modeBtns[0].Clicked(gtx) && !snap.Testing {
		v.mu.Lock()
		v.refreshSeq++
		v.filterMode = "all"
		v.mu.Unlock()
		if err := svc.SetDataCenterFilter("all", nil); err != nil {
			host.ShowToast(err.Error(), true)
		} else {
			host.ShowToast("已切换为：全部数据中心", false)
		}
	}
	if v.modeBtns[1].Clicked(gtx) && !snap.Testing {
		v.applySelectedDCs(host, "selected")
	}
	if v.censusAllBtn.Clicked(gtx) && !snap.Testing {
		v.startCensus(host, "all", 1)
	}
	if v.censusMissBtn.Clicked(gtx) && !snap.Testing {
		v.startCensus(host, "missing", 1)
	}
	for i := range v.deepRoundBtns {
		if v.deepRoundBtns[i].Clicked(gtx) && !snap.Testing && v.deepRoundIdx != i {
			v.deepRoundIdx = i
			v.refreshDeepEstimate(host)
		}
	}
	if v.includeAdjacentCB.Update(gtx) {
		v.refreshDeepEstimate(host)
	}
	if v.skipVerifiedCB.Update(gtx) {
		v.refreshDeepEstimate(host)
	}
	if v.censusDeepBtn.Clicked(gtx) && !snap.Testing {
		v.mu.Lock()
		targets, _ := v.deepTargetsLocked()
		v.mu.Unlock()
		v.startTargetedDeepScan(host, targets)
	}
	if v.censusClrBtn.Clicked(gtx) && !snap.Testing {
		go func() {
			if err := svc.ClearPrefixCensus(); err != nil {
				host.ShowToast(err.Error(), true)
			} else {
				host.ShowToast("已清空当前粗检缓存", false)
				host.PostUI(func() { v.Refresh(host) })
			}
		}()
	}
	if v.refreshBtn.Clicked(gtx) {
		v.Refresh(host)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if v.profile.pending {
				gtx = gtx.Disabled()
			}
			return v.layoutTopBar(gtx, th, snap, cfg.Test.IPType)
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
				layout.Flexed(0.55, func(gtx layout.Context) layout.Dimensions {
					return v.layoutDCListCard(gtx, th, host, snap)
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
				layout.Flexed(0.45, func(gtx layout.Context) layout.Dimensions {
					return v.layoutDetailPanel(gtx, th, host)
				}),
			)
		}),
	)
}

func (v *CensusView) startCensus(host Host, mode string, samples int) {
	go func() {
		if err := host.Service().StartPrefixCensus(mode, samples); err != nil {
			host.ShowToast(err.Error(), true)
		} else {
			host.ShowToast("网段机房普查已启动", false)
		}
	}()
}

func (v *CensusView) startTargetedDeepScan(host Host, colos []string) {
	opts := app.DeepCensusOptions{
		TargetColos:      colos,
		Samples:          v.deepSamples(),
		IncludeAdjacent:  v.includeAdjacentCB.Value,
		SkipWellVerified: v.skipVerifiedCB.Value,
	}
	go func() {
		plan, err := host.Service().StartDeepCensus(opts)
		if err != nil {
			host.ShowToast(err.Error(), true)
			return
		}
		host.ShowToast(fmt.Sprintf("已启动定向深挖：%d 个网段（预计 %d 次探测）", len(plan.TargetPrefixes), plan.EstimatedProbes), false)
	}()
}

func (v *CensusView) applySelectedDCs(host Host, targetMode string) {
	v.mu.Lock()
	selected := make([]string, 0)
	for _, opt := range v.options {
		if opt.Selected {
			selected = append(selected, opt.Code)
		}
	}
	if targetMode == "selected" && len(selected) == 0 {
		v.mu.Unlock()
		host.ShowToast("请先勾选至少一个数据中心", true)
		return
	}
	v.refreshSeq++
	v.filterMode = targetMode
	v.mu.Unlock()

	if err := host.Service().SetDataCenterFilter(targetMode, selected); err != nil {
		host.ShowToast(err.Error(), true)
	}
}

func (v *CensusView) layoutTopBar(gtx layout.Context, th *theme.AppTheme, snap app.StateSnapshot, ipType string) layout.Dimensions {
	v.mu.Lock()
	sum := v.summary
	mode := v.filterMode
	targets, hasChecked := v.deepTargetsLocked()
	estText := v.deepEstimateText
	v.mu.Unlock()

	ipTypeIdx := 1
	if ipType == "ipv4" {
		ipTypeIdx = 0
	}
	modeIdx := 0
	if mode == "selected" || snap.FilterMode == "selected" {
		modeIdx = 1
	}

	summaryText := "正在加载网段普查状态..."
	missingLabel := "补扫未分类"
	if sum != nil {
		missing := max(0, sum.SourceTotal-sum.CachedTotal)
		if missing > 0 {
			missingLabel = fmt.Sprintf("补扫未分类 (%d)", missing)
		}
		summaryText = fmt.Sprintf("%s · %s · 源网段 %d · 已分类 %d · 嵌套 %d · 手动参考 %d",
			strings.ToUpper(sum.IPType),
			map[bool]string{true: "TLS", false: "HTTP"}[sum.UseTLS],
			sum.SourceTotal, sum.CachedTotal, sum.NestedTotal, sum.ManualTotal,
		)
	}

	deepBtnLabel := "深挖已选机房"
	if hasChecked {
		deepBtnLabel = fmt.Sprintf("深挖已选 (%d 机房)", len(targets))
	} else if len(targets) == 1 {
		deepBtnLabel = fmt.Sprintf("深挖当前 (%s)", targets[0])
	}

	return widgets.Card(gtx, th, unit.Dp(12), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(12.5), "协议:")
						lbl.Color = th.Colors.TextSecondary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.SegmentedControl(gtx, th, ipTypeIdx, []widgets.SegmentedOption{
							{Label: "IPv4", Btn: &v.ipTypeBtns[0]},
							{Label: "IPv6", Btn: &v.ipTypeBtns[1]},
						}, snap.Testing)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(12.5), "测速目标:")
						lbl.Color = th.Colors.TextSecondary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.SegmentedControl(gtx, th, modeIdx, []widgets.SegmentedOption{
							{Label: "全部机房", Btn: &v.modeBtns[0]},
							{Label: fmt.Sprintf("指定 (%d)", len(snap.SelectedDCs)), Btn: &v.modeBtns[1]},
						}, snap.Testing)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(14)}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(12), summaryText)
						lbl.Font = theme.MonoFont()
						lbl.Color = th.Colors.TextSecondary
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.ActionButton(gtx, th, &v.censusAllBtn, "机房粗检分类", widgets.ButtonPrimary, snap.Testing)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.ActionButton(gtx, th, &v.censusMissBtn, missingLabel, widgets.ButtonSoft, snap.Testing)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.VLine(gtx, th.Colors.Border, unit.Dp(22))
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(12)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.SegmentedControl(gtx, th, v.deepRoundIdx, []widgets.SegmentedOption{
							{Label: "×3轮", Btn: &v.deepRoundBtns[0]},
							{Label: "×5轮", Btn: &v.deepRoundBtns[1]},
						}, snap.Testing)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CheckBox(gtx, th, &v.includeAdjacentCB, "含相邻段")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CheckBox(gtx, th, &v.skipVerifiedCB, "跳过已确认")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.ActionButton(gtx, th, &v.censusDeepBtn, deepBtnLabel, widgets.ButtonSuccess, snap.Testing || len(targets) == 0)
					}),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Dimensions{}
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.ActionButton(gtx, th, &v.censusClrBtn, "清空缓存", widgets.ButtonDanger, snap.Testing)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.ActionButton(gtx, th, &v.refreshBtn, "刷新", widgets.ButtonGhost, false)
					}),
				)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if estText == "" {
					return layout.Dimensions{}
				}
				return layout.Inset{Top: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					lbl := material.Label(th.Material, unit.Sp(11.5), "定向深挖范围: "+estText)
					lbl.Color = th.Colors.TextMuted
					lbl.MaxLines = 1
					return lbl.Layout(gtx)
				})
			}),
		)
	})
}

func (v *CensusView) layoutDCListCard(gtx layout.Context, th *theme.AppTheme, host Host, snap app.StateSnapshot) layout.Dimensions {
	v.mu.Lock()
	opts := append([]app.DataCenterOption(nil), v.options...)
	selCode := v.selectedCode
	v.mu.Unlock()

	for {
		if _, ok := v.searchEd.Update(gtx); !ok {
			break
		}
	}
	query := strings.ToLower(strings.TrimSpace(v.searchEd.Text()))
	var visible []app.DataCenterOption
	for _, o := range opts {
		if query == "" || strings.Contains(strings.ToLower(o.Code), query) ||
			strings.Contains(strings.ToLower(o.FriendlyName), query) ||
			strings.Contains(strings.ToLower(o.Region), query) {
			visible = append(visible, o)
		}
	}

	if v.selectAllBtn.Clicked(gtx) && !snap.Testing && len(visible) > 0 {
		v.mu.Lock()
		visSet := make(map[string]bool, len(visible))
		for _, o := range visible {
			visSet[o.Code] = true
		}
		for i := range v.options {
			if visSet[v.options[i].Code] {
				v.options[i].Selected = true
			}
		}
		v.mu.Unlock()
		v.applySelectedDCs(host, "selected")
		v.refreshDeepEstimate(host)
	}
	if v.clearSelBtn.Clicked(gtx) && !snap.Testing {
		v.mu.Lock()
		v.refreshSeq++
		v.filterMode = "all"
		for i := range v.options {
			v.options[i].Selected = false
		}
		for _, rw := range v.dcRows {
			rw.check.Value = false
		}
		v.mu.Unlock()
		if err := host.Service().SetDataCenterFilter("all", []string{}); err != nil {
			host.ShowToast(err.Error(), true)
		} else {
			host.ShowToast("已清空机房勾选", false)
		}
		v.refreshDeepEstimate(host)
	}

	return widgets.Card(gtx, th, unit.Dp(12), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return widgets.TextInput(gtx, th, &v.searchEd, "搜索机房代码或城市（如 HKG, NRT, SIN）...", false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CompactButton(gtx, th, &v.selectAllBtn, "全选可见", widgets.ButtonGhost, snap.Testing || len(visible) == 0)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CompactButton(gtx, th, &v.clearSelBtn, "清空勾选", widgets.ButtonGhost, snap.Testing)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.HLine(gtx, th.Colors.Border)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if len(visible) == 0 {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(13), "无匹配机房")
						lbl.Color = th.Colors.TextMuted
						return lbl.Layout(gtx)
					})
				}
				return material.List(th.Material, &v.dcList).Layout(gtx, len(visible), func(gtx layout.Context, idx int) layout.Dimensions {
					opt := visible[idx]
					rw, ok := v.dcRows[opt.Code]
					if !ok {
						rw = &dcRowWidgets{}
						v.dcRows[opt.Code] = rw
					}
					rw.check.Value = opt.Selected
					if !snap.Testing && rw.check.Update(gtx) {
						checked := rw.check.Value
						v.mu.Lock()
						v.refreshSeq++
						for i := range v.options {
							if v.options[i].Code == opt.Code {
								v.options[i].Selected = checked
								break
							}
						}
						selected := make([]string, 0)
						for _, o := range v.options {
							if o.Selected {
								selected = append(selected, o.Code)
							}
						}
						targetMode := v.filterMode
						if targetMode != "all" && targetMode != "selected" {
							targetMode = snap.FilterMode
						}
						if checked {
							targetMode = "selected"
						} else if len(selected) == 0 {
							targetMode = "all"
						}
						v.filterMode = targetMode
						v.mu.Unlock()

						if err := host.Service().SetDataCenterFilter(targetMode, selected); err != nil {
							host.ShowToast(err.Error(), true)
						}
						v.refreshDeepEstimate(host)
					}
					if rw.rowClick.Clicked(gtx) {
						v.mu.Lock()
						v.selectedCode = opt.Code
						v.mu.Unlock()
						gtx.Execute(op.InvalidateCmd{})
						v.loadColoExport(host, opt.Code)
						v.refreshDeepEstimate(host)
					}

					bg := color.NRGBA{}
					if opt.Code == selCode {
						bg = th.Colors.SelectedRow
					} else if rw.rowClick.Hovered() {
						bg = th.Colors.SurfaceHover
					}

					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.Box(gtx, bg, color.NRGBA{}, unit.Dp(4), func(gtx layout.Context) layout.Dimensions {
								return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
										layout.Rigid(func(gtx layout.Context) layout.Dimensions {
											cbGtx := gtx
											if snap.Testing {
												cbGtx = gtx.Disabled()
											}
											return layout.UniformInset(unit.Dp(4)).Layout(cbGtx, func(gtx layout.Context) layout.Dimensions {
												return widgets.CheckBox(gtx, th, &rw.check, "")
											})
										}),
										layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
											return rw.rowClick.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
												return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4), Left: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
													return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
														layout.Rigid(func(gtx layout.Context) layout.Dimensions {
															lbl := material.Label(th.Material, unit.Sp(12.5), opt.Code)
															lbl.Font = font.Font{Typeface: "monospace", Weight: font.SemiBold}
															lbl.Color = th.Colors.AccentText
															return lbl.Layout(gtx)
														}),
														layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
														layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
															lbl := material.Label(th.Material, unit.Sp(12), opt.FriendlyName)
															lbl.Color = th.Colors.TextPrimary
															lbl.MaxLines = 1
															return lbl.Layout(gtx)
														}),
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
									)
								})
							})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.HLine(gtx, th.Colors.Border)
						}),
					)
				})
			}),
		)
	})
}
