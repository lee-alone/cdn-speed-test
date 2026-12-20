package views

import (
	"fmt"
	"image"
	"sort"
	"strconv"
	"strings"

	"cloudflare-speedtest/internal/app"
	"cloudflare-speedtest/internal/ui/theme"
	"cloudflare-speedtest/internal/ui/widgets"
	"cloudflare-speedtest/internal/yamlconfig"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// SettingsView renders grouped configuration forms, download sources, and theme preference.
type SettingsView struct {
	initialized bool
	list        widget.List

	pingMethodIdx  int
	pingMethodBtns [2]widget.Clickable
	ipTypeIdx      int
	ipTypeBtns     [2]widget.Clickable
	useTLS         widget.Bool

	initialCountEd    widget.Editor
	concurrentEd      widget.Editor
	initialProbesEd   widget.Editor
	longCandidatesEd  widget.Editor
	longCountEd       widget.Editor
	timeoutEd         widget.Editor
	downloadTimeEd    widget.Editor
	bandwidthEd       widget.Editor
	expectedServersEd widget.Editor

	urlModeIdx  int
	urlModeBtns [2]widget.Clickable
	presetURLEd widget.Editor

	urlEditors map[string]*widget.Editor
	urlKeys    []string

	themeIdx  int
	themeBtns [2]widget.Clickable

	saveBtn       widget.Clickable
	resetBtn      widget.Clickable
	updateDataBtn widget.Clickable
	updatingData  bool
	saving        bool
}

// NewSettingsView creates an initialized SettingsView.
func NewSettingsView() *SettingsView {
	v := &SettingsView{
		list:       widget.List{List: layout.List{Axis: layout.Vertical}},
		urlEditors: make(map[string]*widget.Editor),
	}
	for _, ed := range []*widget.Editor{
		&v.initialCountEd, &v.concurrentEd, &v.initialProbesEd,
		&v.longCandidatesEd, &v.longCountEd, &v.timeoutEd,
		&v.downloadTimeEd, &v.bandwidthEd, &v.expectedServersEd,
		&v.presetURLEd,
	} {
		ed.SingleLine = true
	}
	return v
}

// Initialized reports whether SettingsView has been populated from configuration.
func (v *SettingsView) Initialized() bool {
	return v.initialized
}

// SyncTheme updates the theme segmented control index without touching other form inputs.
func (v *SettingsView) SyncTheme(mode string) {
	if mode == "light" {
		v.themeIdx = 1
	} else {
		v.themeIdx = 0
	}
}

// SyncProfile updates protocol/probe/TLS controls from config without touching other form inputs.
func (v *SettingsView) SyncProfile(cfg yamlconfig.Config) {
	if cfg.Test.PingMethod == "tcp" {
		v.pingMethodIdx = 1
	} else {
		v.pingMethodIdx = 0
	}
	if cfg.Test.IPType == "ipv4" {
		v.ipTypeIdx = 0
	} else {
		v.ipTypeIdx = 1
	}
	v.useTLS.Value = cfg.Test.UseTLS
}

// LoadFromConfig syncs UI editors from the current Service config.
func (v *SettingsView) LoadFromConfig(cfg yamlconfig.Config) {
	if cfg.Test.PingMethod == "tcp" {
		v.pingMethodIdx = 1
	} else {
		v.pingMethodIdx = 0
	}
	if cfg.Test.IPType == "ipv4" {
		v.ipTypeIdx = 0
	} else {
		v.ipTypeIdx = 1
	}
	v.useTLS.Value = cfg.Test.UseTLS

	v.initialCountEd.SetText(strconv.Itoa(cfg.Test.InitialPingCount))
	v.concurrentEd.SetText(strconv.Itoa(cfg.Test.ConcurrentWorkers))
	v.initialProbesEd.SetText(strconv.Itoa(cfg.Test.InitialPingProbes))
	v.longCandidatesEd.SetText(strconv.Itoa(cfg.Test.LongPingCandidates))
	v.longCountEd.SetText(strconv.Itoa(cfg.Test.LongPingCount))
	v.timeoutEd.SetText(strconv.Itoa(cfg.Test.Timeout))
	v.downloadTimeEd.SetText(strconv.Itoa(cfg.Test.DownloadTime))
	v.bandwidthEd.SetText(strconv.FormatFloat(cfg.Test.Bandwidth, 'f', -1, 64))
	v.expectedServersEd.SetText(strconv.Itoa(cfg.Test.ExpectedServers))

	if cfg.UI.Theme == "light" {
		v.themeIdx = 1
	} else {
		v.themeIdx = 0
	}

	if cfg.Download.SpeedTestURLMode == yamlconfig.SpeedTestURLModeUpstream {
		v.urlModeIdx = 1
	} else {
		v.urlModeIdx = 0
	}
	presetURL := strings.TrimSpace(cfg.Download.PresetTestURL)
	if presetURL == "" {
		presetURL = yamlconfig.PresetSpeedTestURL
	}
	v.presetURLEd.SetText(presetURL)

	v.urlKeys = v.urlKeys[:0]
	for k := range cfg.Download.URLs {
		v.urlKeys = append(v.urlKeys, k)
	}
	sort.Strings(v.urlKeys)
	for _, k := range v.urlKeys {
		ed, ok := v.urlEditors[k]
		if !ok {
			ed = &widget.Editor{SingleLine: true}
			v.urlEditors[k] = ed
		}
		ed.SetText(cfg.Download.URLs[k])
	}
	v.initialized = true
}

func (v *SettingsView) buildConfigFromInputs(base yamlconfig.Config) (yamlconfig.Config, error) {
	cfg := base
	if v.pingMethodIdx == 1 {
		cfg.Test.PingMethod = "tcp"
	} else {
		cfg.Test.PingMethod = "icmp"
	}
	if v.ipTypeIdx == 0 {
		cfg.Test.IPType = "ipv4"
	} else {
		cfg.Test.IPType = "ipv6"
	}
	cfg.Test.UseTLS = v.useTLS.Value

	parseIntField := func(name string, ed *widget.Editor) (int, error) {
		val, err := strconv.Atoi(strings.TrimSpace(ed.Text()))
		if err != nil {
			return 0, fmt.Errorf("%s 必须是整数", name)
		}
		return val, nil
	}
	var err error
	if cfg.Test.InitialPingCount, err = parseIntField("初筛 IP 数量", &v.initialCountEd); err != nil {
		return cfg, err
	}
	if cfg.Test.ConcurrentWorkers, err = parseIntField("并发数", &v.concurrentEd); err != nil {
		return cfg, err
	}
	cfg.Advanced.ConcurrentWorkers = cfg.Test.ConcurrentWorkers
	if cfg.Test.InitialPingProbes, err = parseIntField("初筛每 IP 探针数", &v.initialProbesEd); err != nil {
		return cfg, err
	}
	if cfg.Test.LongPingCandidates, err = parseIntField("长 Ping 候选数", &v.longCandidatesEd); err != nil {
		return cfg, err
	}
	if cfg.Test.LongPingCount, err = parseIntField("每 IP 长 Ping 次数", &v.longCountEd); err != nil {
		return cfg, err
	}
	if cfg.Test.Timeout, err = parseIntField("单次超时", &v.timeoutEd); err != nil {
		return cfg, err
	}
	if cfg.Test.DownloadTime, err = parseIntField("下载时长", &v.downloadTimeEd); err != nil {
		return cfg, err
	}
	if cfg.Test.ExpectedServers, err = parseIntField("指定机房目标 IP 数", &v.expectedServersEd); err != nil {
		return cfg, err
	}
	bw, err := strconv.ParseFloat(strings.TrimSpace(v.bandwidthEd.Text()), 64)
	if err != nil {
		return cfg, fmt.Errorf("期望下载带宽必须是数字")
	}
	cfg.Test.Bandwidth = bw

	if v.themeIdx == 1 {
		cfg.UI.Theme = "light"
	} else {
		cfg.UI.Theme = "dark"
	}

	if v.urlModeIdx == 1 {
		cfg.Download.SpeedTestURLMode = yamlconfig.SpeedTestURLModeUpstream
	} else {
		cfg.Download.SpeedTestURLMode = yamlconfig.SpeedTestURLModePreset
	}
	cfg.Download.PresetTestURL = strings.TrimSpace(v.presetURLEd.Text())

	if cfg.Download.URLs == nil {
		cfg.Download.URLs = make(map[string]string)
	}
	for _, k := range v.urlKeys {
		if ed, ok := v.urlEditors[k]; ok {
			cfg.Download.URLs[k] = strings.TrimSpace(ed.Text())
		}
	}
	return cfg, nil
}

// Layout renders the grouped settings cards and data-source controls.
func (v *SettingsView) Layout(gtx layout.Context, th *theme.AppTheme, host Host) layout.Dimensions {
	if !v.initialized {
		v.LoadFromConfig(host.Service().GetConfig())
	}

	snap := host.Snapshot()
	svc := host.Service()

	for i := range v.pingMethodBtns {
		if v.pingMethodBtns[i].Clicked(gtx) && !snap.Testing {
			v.pingMethodIdx = i
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	for i := range v.ipTypeBtns {
		if v.ipTypeBtns[i].Clicked(gtx) && !snap.Testing {
			v.ipTypeIdx = i
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	for i := range v.urlModeBtns {
		if v.urlModeBtns[i].Clicked(gtx) && !snap.Testing {
			v.urlModeIdx = i
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	for i := range v.themeBtns {
		if v.themeBtns[i].Clicked(gtx) {
			v.themeIdx = i
			if i == 1 {
				host.SetThemeMode("light")
			} else {
				host.SetThemeMode("dark")
			}
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if v.resetBtn.Clicked(gtx) && !snap.Testing {
		v.LoadFromConfig(*yamlconfig.DefaultConfig())
		host.ShowToast("已载入默认参数，点击“保存配置”生效", false)
		gtx.Execute(op.InvalidateCmd{})
	}
	if v.saveBtn.Clicked(gtx) && !snap.Testing && !v.saving {
		cfg, err := v.buildConfigFromInputs(svc.GetConfig())
		if err != nil {
			host.ShowToast(err.Error(), true)
		} else {
			v.saving = true
			host.RunAsync(func() error {
				return svc.UpdateAndSaveConfig(cfg)
			}, func(err error) {
				v.saving = false
				if err != nil {
					host.ShowToast(err.Error(), true)
					return
				}
				host.SetThemeMode(cfg.UI.Theme)
				host.ShowToast("配置已校验并保存到 config.yaml", false)
			})
		}
	}
	if v.updateDataBtn.Clicked(gtx) && !v.updatingData && !snap.Testing {
		v.updatingData = true
		go func() {
			defer func() {
				host.PostUI(func() { v.updatingData = false })
			}()
			res, err := svc.UpdateData()
			if err != nil {
				host.ShowToast(err.Error(), true)
				return
			}
			host.ShowToast(res.Message, !res.Success)
		}()
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return material.List(th.Material, &v.list).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Flexed(0.5, func(gtx layout.Context) layout.Dimensions {
								return v.layoutBasicCard(gtx, th, snap.Testing)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
							layout.Flexed(0.5, func(gtx layout.Context) layout.Dimensions {
								return v.layoutAdvancedCard(gtx, th, snap.Testing)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return v.layoutSourcesCard(gtx, th, snap)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return v.layoutFooterCard(gtx, th, snap.Testing || v.saving)
					}),
				)
			})
		}),
	)
}

func (v *SettingsView) layoutBasicCard(gtx layout.Context, th *theme.AppTheme, disabled bool) layout.Dimensions {
	return widgets.Card(gtx, th, unit.Dp(14), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(sectionHeading(th, "基础测试策略")),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return fieldRow(gtx, th, "Ping 方式", func(gtx layout.Context) layout.Dimensions {
					return widgets.SegmentedControl(gtx, th, v.pingMethodIdx, []widgets.SegmentedOption{
						{Label: "ICMP Ping", Btn: &v.pingMethodBtns[0]},
						{Label: "TCP Ping", Btn: &v.pingMethodBtns[1]},
					}, disabled)
				})
			}),
			layout.Rigid(fieldRowWidget(th, "IP 协议栈", func(gtx layout.Context) layout.Dimensions {
				return widgets.SegmentedControl(gtx, th, v.ipTypeIdx, []widgets.SegmentedOption{
					{Label: "IPv4", Btn: &v.ipTypeBtns[0]},
					{Label: "IPv6", Btn: &v.ipTypeBtns[1]},
				}, disabled)
			})),
			layout.Rigid(fieldRowWidget(th, "TLS 模式 (443)", func(gtx layout.Context) layout.Dimensions {
				return widgets.CheckBox(gtx, th, &v.useTLS, "TCP / 机房探测启用 TLS")
			})),
			layout.Rigid(fieldRowWidget(th, "初筛 IP 数量", func(gtx layout.Context) layout.Dimensions {
				return widgets.TextInput(gtx, th, &v.initialCountEd, "100", true)
			})),
			layout.Rigid(fieldRowWidget(th, "并发工作协程数", func(gtx layout.Context) layout.Dimensions {
				return widgets.TextInput(gtx, th, &v.concurrentEd, "10", true)
			})),
		)
	})
}

func (v *SettingsView) layoutAdvancedCard(gtx layout.Context, th *theme.AppTheme, disabled bool) layout.Dimensions {
	_ = disabled
	return widgets.Card(gtx, th, unit.Dp(14), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(sectionHeading(th, "长 Ping 与下载测速")),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Rigid(fieldRowWidget(th, "初筛每 IP 探针数", func(gtx layout.Context) layout.Dimensions {
				return widgets.TextInput(gtx, th, &v.initialProbesEd, "3", true)
			})),
			layout.Rigid(fieldRowWidget(th, "长 Ping 候选数", func(gtx layout.Context) layout.Dimensions {
				return widgets.TextInput(gtx, th, &v.longCandidatesEd, "6", true)
			})),
			layout.Rigid(fieldRowWidget(th, "每 IP 长 Ping 次数", func(gtx layout.Context) layout.Dimensions {
				return widgets.TextInput(gtx, th, &v.longCountEd, "20", true)
			})),
			layout.Rigid(fieldRowWidget(th, "单次超时 (秒)", func(gtx layout.Context) layout.Dimensions {
				return widgets.TextInput(gtx, th, &v.timeoutEd, "5", true)
			})),
			layout.Rigid(fieldRowWidget(th, "下载测速时长 (秒)", func(gtx layout.Context) layout.Dimensions {
				return widgets.TextInput(gtx, th, &v.downloadTimeEd, "10", true)
			})),
			layout.Rigid(fieldRowWidget(th, "期望下载带宽 (Mbps)", func(gtx layout.Context) layout.Dimensions {
				return widgets.TextInput(gtx, th, &v.bandwidthEd, "100", true)
			})),
			layout.Rigid(fieldRowWidget(th, "指定机房目标 IP 数", func(gtx layout.Context) layout.Dimensions {
				return widgets.TextInput(gtx, th, &v.expectedServersEd, "3", true)
			})),
		)
	})
}

func (v *SettingsView) layoutSourcesCard(gtx layout.Context, th *theme.AppTheme, snap app.StateSnapshot) layout.Dimensions {
	statusMap := make(map[string]app.FileStatusItem, len(snap.FileStatuses))
	for _, item := range snap.FileStatuses {
		statusMap[item.Name] = item
	}

	return widgets.Card(gtx, th, unit.Dp(14), func(gtx layout.Context) layout.Dimensions {
		children := []layout.FlexChild{
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, sectionHeading(th, "数据源地址与本地文件状态")),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := "更新全部数据文件"
						if v.updatingData {
							lbl = "正在更新..."
						}
						return widgets.ActionButton(gtx, th, &v.updateDataBtn, lbl, widgets.ButtonSoft, v.updatingData || snap.Testing)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return fieldRow(gtx, th, "测速地址来源", func(gtx layout.Context) layout.Dimensions {
					return widgets.SegmentedControl(gtx, th, v.urlModeIdx, []widgets.SegmentedOption{
						{Label: "预制地址 (推荐)", Btn: &v.urlModeBtns[0]},
						{Label: "上游 url.txt", Btn: &v.urlModeBtns[1]},
					}, snap.Testing)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if v.urlModeIdx == 1 {
					return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(11.5), "将从下方 url.txt 上游地址更新并使用下载的测速 URL。")
						lbl.Color = th.Colors.TextMuted
						return lbl.Layout(gtx)
					})
				}
				return fieldRow(gtx, th, "预制测速地址", func(gtx layout.Context) layout.Dimensions {
					return widgets.TextInput(gtx, th, &v.presetURLEd, yamlconfig.PresetSpeedTestURL, true)
				})
			}),
		}

		for _, key := range v.urlKeys {
			k := key
			ed := v.urlEditors[k]
			st, ok := statusMap[k]
			badgeText := "缺失"
			badgeFg := th.Colors.Danger
			badgeBg := th.Colors.DangerSoft
			if ok && st.Exists {
				badgeText = fmt.Sprintf("就绪 · %d KB", max(1, st.Size/1024))
				badgeFg = th.Colors.Success
				badgeBg = th.Colors.SuccessSoft
			}
			children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Dp(unit.Dp(90))
							lbl := material.Label(th.Material, unit.Sp(12), k)
							lbl.Font = theme.MonoFont()
							lbl.Color = th.Colors.TextPrimary
							return lbl.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return widgets.Badge(gtx, th, badgeText, badgeFg, badgeBg)
						}),
						layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return widgets.TextInput(gtx, th, ed, "https://...", true)
						}),
					)
				})
			}))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
}

func (v *SettingsView) layoutFooterCard(gtx layout.Context, th *theme.AppTheme, testing bool) layout.Dimensions {
	return widgets.Card(gtx, th, unit.Dp(14), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th.Material, unit.Sp(12.5), "界面主题:")
				lbl.Color = th.Colors.TextSecondary
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.SegmentedControl(gtx, th, v.themeIdx, []widgets.SegmentedOption{
					{Label: "深色工作台", Btn: &v.themeBtns[0]},
					{Label: "浅色高对比", Btn: &v.themeBtns[1]},
				}, false)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X}}
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.ActionButton(gtx, th, &v.resetBtn, "恢复默认", widgets.ButtonGhost, testing)
			}),
			layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.ActionButton(gtx, th, &v.saveBtn, "保存配置到 config.yaml", widgets.ButtonPrimary, testing)
			}),
		)
	})
}

func sectionHeading(th *theme.AppTheme, text string) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		lbl := material.Label(th.Material, unit.Sp(13.5), text)
		lbl.Font = theme.BoldFont()
		lbl.Color = th.Colors.TextPrimary
		return lbl.Layout(gtx)
	}
}

func fieldRowWidget(th *theme.AppTheme, label string, ctrl layout.Widget) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		return fieldRow(gtx, th, label, ctrl)
	}
}

func fieldRow(gtx layout.Context, th *theme.AppTheme, label string, ctrl layout.Widget) layout.Dimensions {
	return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(0.45, func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th.Material, unit.Sp(12), label)
				lbl.Color = th.Colors.TextSecondary
				return lbl.Layout(gtx)
			}),
			layout.Flexed(0.55, ctrl),
		)
	})
}
