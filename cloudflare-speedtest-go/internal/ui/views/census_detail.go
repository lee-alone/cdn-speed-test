package views

import (
	"fmt"
	"strings"

	"cloudflare-speedtest/internal/app"
	"cloudflare-speedtest/internal/ui/platform"
	"cloudflare-speedtest/internal/ui/theme"
	"cloudflare-speedtest/internal/ui/widgets"

	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"
)

func (v *CensusView) layoutDetailPanel(gtx layout.Context, th *theme.AppTheme, host Host) layout.Dimensions {
	v.mu.Lock()
	code := v.selectedCode
	data := v.exportData
	v.mu.Unlock()

	snap := host.Snapshot()
	if code != "" && v.useForTestBtn.Clicked(gtx) && !snap.Testing {
		if err := host.Service().SetDataCenterFilter("selected", []string{code}); err != nil {
			host.ShowToast(err.Error(), true)
		} else {
			host.NavigateTo(TabWorkbench)
			host.ShowToast("已选定 "+code+" 作为目标机房，可直接开始 Ping 优选", false)
		}
	}
	if code != "" && v.deepThisBtn.Clicked(gtx) && !snap.Testing {
		v.startTargetedDeepScan(host, []string{code})
	}

	if data != nil {
		if v.copyIPsBtn.Clicked(gtx) {
			if len(data.IPs) == 0 {
				host.ShowToast("当前机房暂无可复制的缓存 IP", true)
			} else {
				host.CopyToClipboard(gtx, strings.Join(data.IPs, "\n"), fmt.Sprintf("已复制 %s 的 %d 个 IP", data.Colo, len(data.IPs)))
			}
		}
		if v.fillVerBtn.Clicked(gtx) {
			if len(data.IPs) == 0 {
				host.ShowToast("当前机房暂无 IP 可填入验证", true)
			} else {
				host.FillManualVerify(data.IPs)
				host.NavigateTo(TabManualVerify)
				host.ShowToast(fmt.Sprintf("已填入 %d 个 %s IP 到验证框", len(data.IPs), data.Colo), false)
			}
		}
		if v.saveTxtBtn.Clicked(gtx) {
			snapshot := data
			go saveColoExportFile(host, snapshot, "txt")
		}
		if v.saveJsonBtn.Clicked(gtx) {
			snapshot := data
			go saveColoExportFile(host, snapshot, "json")
		}
	}

	return widgets.Card(gtx, th, unit.Dp(12), func(gtx layout.Context) layout.Dimensions {
		title := "机房详情与导出"
		if code != "" {
			title = fmt.Sprintf("机房详情 · %s", code)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				lbl := material.Label(th.Material, unit.Sp(14), title)
				lbl.Font = theme.BoldFont()
				lbl.Color = th.Colors.TextPrimary
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				meta := "选择左侧任意机房，可查看本地命中的 IP/网段并导出分享"
				if data != nil {
					meta = fmt.Sprintf("%s · %s (%s) · 共 %d 个 IP / %d 个网段",
						data.FriendlyColo, strings.ToUpper(data.IPType), map[bool]string{true: "TLS", false: "HTTP"}[data.UseTLS], data.IPCount, data.PrefixCount)
				}
				lbl := material.Label(th.Material, unit.Sp(12), meta)
				lbl.Color = th.Colors.TextSecondary
				return lbl.Layout(gtx)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				hasIPs := data != nil && len(data.IPs) > 0
				return layout.Flex{Axis: layout.Horizontal}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CompactButton(gtx, th, &v.copyIPsBtn, "复制 IP", widgets.ButtonPrimary, !hasIPs)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CompactButton(gtx, th, &v.saveTxtBtn, "TXT", widgets.ButtonGhost, !hasIPs)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CompactButton(gtx, th, &v.saveJsonBtn, "JSON", widgets.ButtonGhost, !hasIPs)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CompactButton(gtx, th, &v.fillVerBtn, "填入验证", widgets.ButtonSoft, !hasIPs)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CompactButton(gtx, th, &v.deepThisBtn, "深挖此机房", widgets.ButtonSoft, code == "" || snap.Testing)
					}),
					layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return widgets.CompactButton(gtx, th, &v.useForTestBtn, "用此机房测速", widgets.ButtonPrimary, code == "" || snap.Testing)
					}),
				)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return widgets.HLine(gtx, th.Colors.Border)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				if data == nil || len(data.Records) == 0 {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						lbl := material.Label(th.Material, unit.Sp(12.5), "该机房尚无本地探测记录（可先执行粗检或手动验证录入）")
						lbl.Color = th.Colors.TextMuted
						return lbl.Layout(gtx)
					})
				}
				return material.List(th.Material, &v.exportList).Layout(gtx, len(data.Records), func(gtx layout.Context, idx int) layout.Dimensions {
					rec := data.Records[idx]
					lat := "-"
					if rec.MinLatencyMs > 0 {
						lat = fmt.Sprintf("%.1f ms", rec.MinLatencyMs)
					}
					src := strings.Join(rec.Sources, "+")
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Horizontal, Alignment: layout.Middle}.Layout(gtx,
									layout.Flexed(0.45, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(th.Material, unit.Sp(12), rec.IP)
										lbl.Font = theme.MonoFont()
										lbl.Color = th.Colors.TextPrimary
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									layout.Flexed(0.35, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(th.Material, unit.Sp(11.5), rec.LocalPrefix)
										lbl.Font = theme.MonoFont()
										lbl.Color = th.Colors.TextSecondary
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
									layout.Flexed(0.20, func(gtx layout.Context) layout.Dimensions {
										lbl := material.Label(th.Material, unit.Sp(11.5), fmt.Sprintf("%s · %s", lat, src))
										lbl.Color = th.Colors.TextMuted
										lbl.MaxLines = 1
										return lbl.Layout(gtx)
									}),
								)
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

func saveColoExportFile(host Host, data *app.ColoExportData, format string) {
	if data == nil {
		return
	}
	tag := app.SanitizeExportFilenamePart(data.Colo)
	defName := fmt.Sprintf("cf-colo-%s-%s.%s", tag, data.IPType, format)
	path, err := platform.SaveFileDialog("导出机房 IP", defName, format, []platform.FileFilter{
		{Label: strings.ToUpper(format) + " 文件 (*." + format + ")", Pattern: "*." + format},
	})
	if err != nil {
		host.ShowToast(err.Error(), true)
		return
	}
	if path == "" {
		return
	}
	var payload []byte
	if format == "txt" {
		payload = []byte(app.FormatColoExportTXT(data))
	} else {
		payload, err = app.FormatColoExportJSON(data)
		if err != nil {
			host.ShowToast("序列化 JSON 失败: "+err.Error(), true)
			return
		}
	}
	if err := writeFileAtomic(path, payload); err != nil {
		host.ShowToast("保存文件失败: "+err.Error(), true)
		return
	}
	host.ShowToast("已导出机房文件: "+path, false)
}
