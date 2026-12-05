package views

import (
	"context"
	"fmt"
	"image"
	"image/color"
	"maps"
	"os"
	"strings"
	"sync"

	"cloudflare-speedtest/internal/app"
	"cloudflare-speedtest/internal/ui/platform"
	"cloudflare-speedtest/internal/ui/theme"
	"cloudflare-speedtest/internal/ui/widgets"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

type manualResultRowWidgets struct {
	speedBtn widget.Clickable
}

type manualRecordRowWidgets struct {
	copyBtn   widget.Clickable
	speedBtn  widget.Clickable
	reverify  widget.Clickable
	deleteBtn widget.Clickable
}

type customPrefixWidgets struct {
	removeBtn widget.Clickable
}

// ManualVerifyView implements the left-right split for verifying known-colo IPs
// and managing saved reference records & custom scan prefixes.
type ManualVerifyView struct {
	mu            sync.Mutex
	verifying     bool
	progressText  string
	lastVerify    *app.ManualIPVerifyResponse
	savedList     *app.ManualIPListResponse
	loaded        bool
	lastDataVer   uint64
	lastFilter    bool
	lastIPType    string
	lastUseTLS    bool
	loader        asyncLoad[manualLoadKey]
	importing     bool
	inputRevision uint64

	ipInput        widget.Editor
	verifyBtn      widget.Clickable
	importBtn      widget.Clickable
	clearInBtn     widget.Clickable
	filterByIPType widget.Bool
	refreshBtn     widget.Clickable
	clearRecsBtn   widget.Clickable

	verifyList  widget.List
	recordsList widget.List
	resultRows  map[string]*manualResultRowWidgets
	recordRows  map[string]*manualRecordRowWidgets
	prefixChips map[string]*customPrefixWidgets
}

// NewManualVerifyView creates an initialized ManualVerifyView.
func NewManualVerifyView() *ManualVerifyView {
	v := &ManualVerifyView{
		verifyList:  widget.List{List: layout.List{Axis: layout.Vertical}},
		recordsList: widget.List{List: layout.List{Axis: layout.Vertical}},
		resultRows:  make(map[string]*manualResultRowWidgets),
		recordRows:  make(map[string]*manualRecordRowWidgets),
		prefixChips: make(map[string]*customPrefixWidgets),
	}
	v.ipInput.SingleLine = false
	v.filterByIPType.Value = true
	return v
}

// SetInputIPs populates the multi-line IP editor (e.g., from Colo Export).
func (v *ManualVerifyView) SetInputIPs(ips []string) {
	v.inputRevision++
	v.ipInput.SetText(strings.Join(ips, "\n"))
}

type manualLoadKey struct {
	scope  dataScope
	filter bool
}

// EnsureLoaded serves cached in-memory records unless DataVersion or filter scope changed.
func (v *ManualVerifyView) EnsureLoaded(host Host) {
	svc := host.Service()
	ver := svc.DataVersion()
	cfg := svc.GetConfig()
	filterCurrent := v.filterByIPType.Value

	v.mu.Lock()
	upToDate := v.loaded &&
		v.lastDataVer == ver &&
		v.lastFilter == filterCurrent &&
		v.lastIPType == cfg.Test.IPType &&
		v.lastUseTLS == cfg.Test.UseTLS
	v.mu.Unlock()
	if upToDate && !v.loader.running {
		return
	}
	v.Refresh(host)
}

// Refresh reloads saved manual reference records and custom prefixes asynchronously.
func (v *ManualVerifyView) Refresh(host Host) {
	filterCurrent := v.filterByIPType.Value
	scope := currentScope(host)
	svc := host.Service()
	v.loader.request(manualLoadKey{scope, filterCurrent}, host.PostUI, func() bool {
		return currentScope(host) == scope && v.filterByIPType.Value == filterCurrent
	}, func() func() {
		ipType := "all"
		if filterCurrent {
			ipType = scope.ipType
		}
		res, err := svc.GetManualIPs(ipType, &scope.useTLS)
		return func() {
			v.mu.Lock()
			v.savedList = res
			v.lastDataVer = scope.version
			v.lastFilter = filterCurrent
			v.lastIPType = scope.ipType
			v.lastUseTLS = scope.useTLS
			v.loaded = true
			v.mu.Unlock()
			if err != nil {
				host.ShowToast(err.Error(), true)
			}
		}
	})
}

// Layout renders the two-column Known-Colo IP Verify & Reference Library workspace.
func (v *ManualVerifyView) Layout(gtx layout.Context, th *theme.AppTheme, host Host) layout.Dimensions {
	v.EnsureLoaded(host)
	v.mu.Lock()
	verifying := v.verifying
	v.mu.Unlock()

	snap := host.Snapshot()
	if v.filterByIPType.Update(gtx) {
		v.Refresh(host)
	}
	if v.clearInBtn.Clicked(gtx) {
		v.inputRevision++
		v.ipInput.SetText("")
		gtx.Execute(op.InvalidateCmd{})
	}
	if v.refreshBtn.Clicked(gtx) {
		v.Refresh(host)
	}
	if v.importBtn.Clicked(gtx) && !verifying && !v.importing {
		v.importing = true
		text, revision := v.ipInput.Text(), v.inputRevision
		go v.importFromFile(host, text, revision)
	}
	if v.verifyBtn.Clicked(gtx) && !verifying && !snap.Testing {
		text := strings.TrimSpace(v.ipInput.Text())
		if text == "" {
			host.ShowToast("请先输入或导入要验证的 IP 地址", true)
		} else {
			v.runVerify(host, text)
		}
	}
	if v.clearRecsBtn.Clicked(gtx) && !verifying && !snap.Testing {
		filterCurrent := v.filterByIPType.Value
		scope := currentScope(host)
		go func() {
			ipType := "all"
			if filterCurrent {
				ipType = scope.ipType
			}
			removed, err := host.Service().ClearManualIPs(ipType, &scope.useTLS)
			if err != nil {
				host.ShowToast(err.Error(), true)
			} else {
				host.ShowToast(fmt.Sprintf("已清理 %d 条参考记录", removed), false)
				host.PostUI(func() { v.Refresh(host) })
			}
		}()
	}

	return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
		layout.Flexed(0.48, func(gtx layout.Context) layout.Dimensions {
			return v.layoutVerifyPane(gtx, th, host, snap)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(10)}.Layout),
		layout.Flexed(0.52, func(gtx layout.Context) layout.Dimensions {
			return v.layoutRecordsPane(gtx, th, host, snap)
		}),
	)
}

func (v *ManualVerifyView) importFromFile(host Host, original string, revision uint64) {
	defer func() { host.PostUI(func() { v.importing = false }) }()
	path, err := platform.OpenFileDialog("导入已知机房 IP 文件", []platform.FileFilter{
		{Label: "IP 列表文件 (*.txt;*.json;*.csv)", Pattern: "*.txt;*.json;*.csv"},
		{Label: "所有文件 (*.*)", Pattern: "*.*"},
	})
	if err != nil {
		host.ShowToast(err.Error(), true)
		return
	}
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		host.ShowToast("读取文件失败: "+err.Error(), true)
		return
	}
	ips := app.ExtractIPsFromFileContent(path, string(data))
	if len(ips) == 0 {
		host.ShowToast("文件中未找到可验证的 IP 地址", true)
		return
	}
	host.PostUI(func() {
		if v.inputRevision != revision || v.ipInput.Text() != original {
			host.ShowToast("输入内容已变更，已保留当前输入；可重新导入文件", false)
			return
		}
		v.SetInputIPs(ips)
		host.ShowToast(fmt.Sprintf("已导入 %d 个 IP，请点击“开始验证”", len(ips)), false)
	})
}

func (v *ManualVerifyView) runVerify(host Host, addresses string) {
	v.mu.Lock()
	if v.verifying {
		v.mu.Unlock()
		return
	}
	v.verifying = true
	v.progressText = "验证中..."
	v.mu.Unlock()
	host.Invalidate()

	go func() {
		defer func() {
			host.PostUI(func() {
				v.mu.Lock()
				v.verifying = false
				v.progressText = ""
				v.mu.Unlock()
				v.Refresh(host)
			})
		}()

		resp, err := host.Service().VerifyManualIPsAutoBatch(context.Background(), addresses, nil, func(done, total int, partial *app.ManualIPVerifyResponse) {
			// AutoBatch keeps appending to its merged response after this callback.
			// Publish an independent snapshot before handing it to the UI thread.
			snapshot := *partial
			snapshot.Results = append([]app.ManualIPVerifyResult(nil), partial.Results...)
			snapshot.Summary = maps.Clone(partial.Summary)
			host.PostUI(func() {
				v.mu.Lock()
				v.progressText = fmt.Sprintf("验证中 %d/%d...", done, total)
				v.lastVerify = &snapshot
				v.mu.Unlock()
			})
		})
		if err != nil {
			host.ShowToast("IP 验证失败: "+err.Error(), true)
			return
		}
		host.PostUI(func() {
			v.mu.Lock()
			v.lastVerify = resp
			v.mu.Unlock()
		})

		s := resp.Summary
		if s["added"]+s["updated"] > 0 {
			host.ShowToast(fmt.Sprintf("已收录 %d 条新机房参考记录", s["added"]+s["updated"]), false)
		} else {
			host.ShowToast("验证完成", false)
		}
	}()
}

func (v *ManualVerifyView) layoutVerifyPane(gtx layout.Context, th *theme.AppTheme, host Host, snap app.StateSnapshot) layout.Dimensions {
	v.mu.Lock()
	verifying := v.verifying
	progressText := v.progressText
	resp := v.lastVerify
	v.mu.Unlock()

	verifyLabel := "开始验证"
	if verifying && progressText != "" {
		verifyLabel = progressText
	}

	return widgets.Card(gtx, th, unit.Dp(12), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th.Material, unit.Sp(14), "已知机房 IP 批量验证")
				lbl.Font = theme.BoldFont()
				lbl.Color = th.Colors.TextPrimary
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th.Material, unit.Sp(11.5), "支持换行/逗号分隔 IPv4/IPv6 或导入 TXT/JSON/CSV；新机房自动收录为参考并扩展网段")
				lbl.Color = th.Colors.TextSecondary
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.Y = gtx.Dp(unit.Dp(96))
				gtx.Constraints.Max.Y = gtx.Dp(unit.Dp(130))
				return widgets.TextInput(gtx, th, &v.ipInput, "例如：104.18.32.99 或 2606:4700:1::1234", true)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.ActionButton(gtx, th, &v.verifyBtn, verifyLabel, widgets.ButtonPrimary, verifying || snap.Testing)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.ActionButton(gtx, th, &v.importBtn, "导入文件...", widgets.ButtonGhost, verifying)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.ActionButton(gtx, th, &v.clearInBtn, "清空输入", widgets.ButtonGhost, verifying)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.HLine(gtx, th.Colors.Border)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if resp == nil || len(resp.Results) == 0 {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(12.5), "验证结果将实时显示在这里")
						lbl.Color = th.Colors.TextMuted
						return lbl.Layout(gtx)
					})
				}
				return material.List(th.Material, &v.verifyList).Layout(gtx, len(resp.Results), func(gtx layout.Context, idx int) layout.Dimensions {
					return v.layoutVerifyResultRow(gtx, th, host, resp.Results[idx], snap.Testing)
				})
			}),
		)
	})
}

func (v *ManualVerifyView) layoutVerifyResultRow(gtx layout.Context, th *theme.AppTheme, host Host, item app.ManualIPVerifyResult, testing bool) layout.Dimensions {
	key := fmt.Sprintf("%s|%s", item.Input, item.IP)
	rw, ok := v.resultRows[key]
	if !ok {
		rw = &manualResultRowWidgets{}
		v.resultRows[key] = rw
	}
	canSpeed := item.IP != "" && item.Colo != "" && item.Action != "failed" && item.Action != "invalid"
	if canSpeed && rw.speedBtn.Clicked(gtx) && !testing {
		ip := item.IP
		go func() {
			if _, err := host.Service().StartDownloadTest([]string{ip}); err != nil {
				host.ShowToast(err.Error(), true)
			} else {
				host.PostUI(func() { host.NavigateTo(TabWorkbench) })
				host.ShowToast("已开始对 "+ip+" 下载测速", false)
			}
		}()
	}

	fg, bg, badgeLbl := manualActionBadge(th, item.Action)
	title := item.IP
	if title == "" {
		title = item.Input
	}
	coloText := item.FriendlyColo
	if coloText == "" {
		coloText = item.Colo
	}
	if coloText == "" {
		coloText = "-"
	}
	latText := "-"
	if item.LatencyMs > 0 {
		latText = fmt.Sprintf("%.1f ms", item.LatencyMs)
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(th.Material, unit.Sp(12.5), title)
								lbl.Font = theme.MonoFont()
								lbl.Color = th.Colors.TextPrimary
								return lbl.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.Badge(gtx, th, coloText, th.Colors.AccentText, th.Colors.AccentSoft)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								lbl := material.Label(th.Material, unit.Sp(11.5), latText)
								lbl.Font = theme.MonoFont()
								lbl.Color = th.Colors.TextSecondary
								return lbl.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.Badge(gtx, th, badgeLbl, fg, bg)
							}),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.Dimensions{Size: image.Point{X: gtx.Constraints.Max.X}}
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if !canSpeed {
									return layout.Dimensions{}
								}
								return widgets.CompactButton(gtx, th, &rw.speedBtn, "测速", widgets.ButtonSoft, testing)
							}),
						)
					}),
					layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(11.5), item.Message)
						lbl.Color = th.Colors.TextSecondary
						return lbl.Layout(gtx)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.HLine(gtx, th.Colors.Border)
		}),
	)
}

func (v *ManualVerifyView) layoutRecordsPane(gtx layout.Context, th *theme.AppTheme, host Host, snap app.StateSnapshot) layout.Dimensions {
	v.mu.Lock()
	saved := v.savedList
	verifying := v.verifying
	v.mu.Unlock()

	recCount := 0
	if saved != nil {
		recCount = len(saved.Records)
	}

	return widgets.Card(gtx, th, unit.Dp(12), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(14), fmt.Sprintf("参考记录库 (%d)", recCount))
						lbl.Font = theme.BoldFont()
						lbl.Color = th.Colors.TextPrimary
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CheckBox(gtx, th, &v.filterByIPType, "仅看当前 IP 类型")
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CompactButton(gtx, th, &v.refreshBtn, "刷新", widgets.ButtonGhost, false)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CompactButton(gtx, th, &v.clearRecsBtn, "清空参考", widgets.ButtonDanger, verifying || snap.Testing || recCount == 0)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if saved == nil || len(saved.CustomPrefixes) == 0 {
					return layout.Dimensions{}
				}
				return v.layoutCustomPrefixes(gtx, th, host, saved.CustomPrefixes, snap.Testing || verifying)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.HLine(gtx, th.Colors.Border)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if saved == nil || len(saved.Records) == 0 {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(12.5), "当前配置下暂无已保存的新机房参考 IP")
						lbl.Color = th.Colors.TextMuted
						return lbl.Layout(gtx)
					})
				}
				return material.List(th.Material, &v.recordsList).Layout(gtx, len(saved.Records), func(gtx layout.Context, idx int) layout.Dimensions {
					return v.layoutSavedRecordRow(gtx, th, host, saved.Records[idx], snap.Testing || verifying)
				})
			}),
		)
	})
}

func (v *ManualVerifyView) layoutCustomPrefixes(gtx layout.Context, th *theme.AppTheme, host Host, prefixes []app.CustomPrefixView, disabled bool) layout.Dimensions {
	return layout.Inset{Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th.Material, unit.Sp(11.5), fmt.Sprintf("扩展扫描网段 (%d)：", len(prefixes)))
				lbl.Color = th.Colors.TextSecondary
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				children := make([]layout.FlexChild, 0, len(prefixes))
				for _, cp := range prefixes {
					pw, ok := v.prefixChips[cp.Prefix]
					if !ok {
						pw = &customPrefixWidgets{}
						v.prefixChips[cp.Prefix] = pw
					}
					if pw.removeBtn.Clicked(gtx) && !disabled {
						prefix := cp.Prefix
						go func() {
							if err := host.Service().DeleteCustomPrefix(prefix); err != nil {
								host.ShowToast(err.Error(), true)
							} else {
								host.ShowToast("已移除扩展网段: "+prefix, false)
								host.PostUI(func() { v.Refresh(host) })
							}
						}()
					}
					label := cp.Prefix
					if cp.Colo != "" {
						label += " (" + cp.Colo + ") ×"
					} else {
						label += " ×"
					}
					btn := &pw.removeBtn
					children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Right: unit.Dp(6), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return widgets.CompactButton(gtx, th, btn, label, widgets.ButtonSoft, disabled)
						})
					}))
				}
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx, children...)
			}),
		)
	})
}

func (v *ManualVerifyView) layoutSavedRecordRow(gtx layout.Context, th *theme.AppTheme, host Host, rec app.ManualIPView, disabled bool) layout.Dimensions {
	rw, ok := v.recordRows[rec.IP]
	if !ok {
		rw = &manualRecordRowWidgets{}
		v.recordRows[rec.IP] = rw
	}
	if rw.copyBtn.Clicked(gtx) {
		host.CopyToClipboard(gtx, rec.IP, "已复制 IP: "+rec.IP)
	}
	if rw.speedBtn.Clicked(gtx) && !disabled {
		ip := rec.IP
		go func() {
			if _, err := host.Service().StartDownloadTest([]string{ip}); err != nil {
				host.ShowToast(err.Error(), true)
			} else {
				host.PostUI(func() { host.NavigateTo(TabWorkbench) })
				host.ShowToast("已开始对 "+ip+" 下载测速", false)
			}
		}()
	}
	if rw.reverify.Clicked(gtx) && !disabled {
		v.runVerify(host, rec.IP)
	}
	if rw.deleteBtn.Clicked(gtx) && !disabled {
		ip := rec.IP
		useTLS := rec.UseTLS
		go func() {
			if err := host.Service().DeleteManualIP(ip, &useTLS); err != nil {
				host.ShowToast(err.Error(), true)
			} else {
				host.ShowToast("已删除参考记录: "+ip, false)
				host.PostUI(func() { v.Refresh(host) })
			}
		}()
	}

	coloText := rec.FriendlyColo
	if coloText == "" {
		coloText = rec.Colo
	}
	latText := "-"
	if rec.MinLatencyMs > 0 {
		latText = fmt.Sprintf("%.1f ms", rec.MinLatencyMs)
	}
	scopeText := rec.LocalPrefix
	if scopeText == "" {
		scopeText = rec.SourcePrefix
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(0.32, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(12), rec.IP)
						lbl.Font = theme.MonoFont()
						lbl.Color = th.Colors.TextPrimary
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}),
					layout.Flexed(0.24, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(12), coloText)
						lbl.Font = font.Font{Weight: font.Medium}
						lbl.Color = th.Colors.AccentText
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}),
					layout.Flexed(0.14, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(11.5), latText)
						lbl.Font = theme.MonoFont()
						lbl.Color = th.Colors.TextSecondary
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}),
					layout.Flexed(0.30, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(11), scopeText)
						lbl.Font = theme.MonoFont()
						lbl.Color = th.Colors.TextMuted
						lbl.MaxLines = 1
						return lbl.Layout(gtx)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.CompactButton(gtx, th, &rw.copyBtn, "复制", widgets.ButtonGhost, false)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.CompactButton(gtx, th, &rw.speedBtn, "测速", widgets.ButtonSoft, disabled)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.CompactButton(gtx, th, &rw.reverify, "重验", widgets.ButtonGhost, disabled)
							}),
							layout.Rigid(layout.Spacer{Width: unit.Dp(4)}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return widgets.CompactButton(gtx, th, &rw.deleteBtn, "删除", widgets.ButtonDanger, disabled)
							}),
						)
					}),
				)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return widgets.HLine(gtx, th.Colors.Border)
		}),
	)
}

func manualActionBadge(th *theme.AppTheme, action string) (color.NRGBA, color.NRGBA, string) {
	switch action {
	case "added":
		return th.Colors.Success, th.Colors.SuccessSoft, "新机房 · 已收录"
	case "updated":
		return th.Colors.Info, th.Colors.InfoSoft, "已更新参考"
	case "unchanged":
		return th.Colors.TextSecondary, th.Colors.SurfaceElevated, "一致 · 未改动"
	case "reverted":
		return th.Colors.Warning, th.Colors.WarningSoft, "回归主网段"
	case "invalid":
		return th.Colors.Danger, th.Colors.DangerSoft, "格式无效"
	default:
		return th.Colors.Danger, th.Colors.DangerSoft, "验证失败"
	}
}
